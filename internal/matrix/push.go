// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
)

// Push messages tell this device at once that the account has news. The
// homeserver sends them to a push gateway, which passes them on to an
// endpoint: the address the app that receives them gave out for the account.

const (
	// pushGatewayPath is where a push gateway takes messages.
	pushGatewayPath = "/_matrix/push/v1/notify"
	// publicPushGateway serves the endpoints whose own server is no gateway.
	publicPushGateway = "https://matrix.gateway.unifiedpush.org" + pushGatewayPath
	crychicPushOrigin = "https://push.crychic.moe"
	crychicWebPush    = crychicPushOrigin + "/webpush/"
	pushReceiptKey    = "moe.crychic.push_receipt"
	// maxPushEndpoint is the longest key a pusher may have.
	maxPushEndpoint = 512
	// pushGatewayWait is how long an endpoint's server has to tell whether it
	// is a gateway.
	pushGatewayWait = 10 * time.Second
	// pushSyncedWithin is how recent a sync shows that the next one is under
	// way, as a homeserver answers each within half a minute.
	pushSyncedWithin = time.Minute
	// pushFastLaneWait bounds the single-event fast-lane fetch before falling
	// back to a full sync.
	pushFastLaneWait = 15 * time.Second
)

// PushTarget identifies the room and optional event named by a Matrix push payload.
type PushTarget struct {
	RoomID  id.RoomID  `json:"room_id"`
	EventID id.EventID `json:"event_id"`
}

// ParsePushMessage keeps optional gateway metadata separate from the sync target.
func ParsePushMessage(message []byte) (PushTarget, string, bool) {
	var push struct {
		Notification *PushTarget `json:"notification"`
		Receipt      any         `json:"moe.crychic.push_receipt"`
	}
	if json.Unmarshal(message, &push) != nil || push.Notification == nil {
		return PushTarget{}, "", false
	}
	receipt, _ := push.Receipt.(string)
	return *push.Notification, receipt, true
}

// CaughtUpWith reports whether the account needs no wait for a sync after the
// push message: it has the event the message tells of, or keeps syncing while
// the message only tells how much is unread. Waiting for nothing would use up
// the little time a day Android has for push messages of idle devices.
func (s *Service) CaughtUpWith(ctx context.Context, n PushTarget) bool {
	if n.EventID != "" {
		if s.client == nil || s.client.DB == nil {
			return false
		}
		ev, err := s.client.DB.Event.GetByID(ctx, n.RoomID, n.EventID)
		known := err == nil && ev != nil
		if known {
			s.log.Debug().Stringer("room_id", n.RoomID).Stringer("event_id", n.EventID).Msg("Skipping push catch-up: event already in local DB")
		}
		return known
	}
	at, _ := s.synced.last()
	recent := time.Since(at) < pushSyncedWithin
	if recent {
		s.log.Debug().Dur("since_sync", time.Since(at)).Msg("Skipping unread-only push catch-up: recently synced")
	}
	return recent
}

// TryNotifyPushEvent attempts to satisfy a push notification with a single
// GET /rooms/{roomId}/event/{eventId} request and local decryption, without
// starting a sync loop or writing to matrix.db. It returns true when the push
// was handled (notified or intentionally suppressed), and false when callers
// should fall back to a targeted sync (for example, missing Megolm keys,
// unjoined invites, or unread-only payloads).
func (s *Service) TryNotifyPushEvent(ctx context.Context, target PushTarget) bool {
	if target.RoomID == "" || target.EventID == "" {
		return false
	}
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || !s.willSync(ctx) {
		return false
	}
	if ev, err := s.client.DB.Event.GetByID(ctx, target.RoomID, target.EventID); err == nil && ev != nil {
		return true
	}
	// Only use fast lane for rooms already known locally; new rooms and invites
	// need sync to hydrate room metadata and invite state.
	if dbRoom, err := s.client.DB.Room.Get(ctx, target.RoomID); err != nil || dbRoom == nil {
		return false
	}
	if s.client.PushRules.Load() == nil {
		return false
	}
	fetchCtx, cancel := context.WithTimeout(ctx, pushFastLaneWait)
	defer cancel()
	ev, unread, err := s.client.FetchPushEvent(fetchCtx, target.RoomID, target.EventID)
	if err != nil || ev == nil {
		s.log.Debug().Err(err).Stringer("room_id", target.RoomID).Stringer("event_id", target.EventID).
			Msg("Push fast-lane fetch fell back to sync")
		return false
	}
	if ev.Sender == s.client.Account.UserID || s.ignored.has(ev.Sender) || ev.StickyDuration.Duration > 0 {
		return true
	}
	if !unread.Is(database.UnreadTypeNotify) {
		s.log.Debug().Stringer("room_id", target.RoomID).Stringer("event_id", target.EventID).
			Msg("Push fast-lane suppressed event by push rules")
		return true
	}
	highlight := unread.Is(database.UnreadTypeHighlight)
	if !s.prefs.AcceptsNotification(string(target.RoomID), highlight) {
		return true
	}
	root := threadRootOf(ev)
	if root != "" && !highlight && !s.followsThread(target.RoomID, root) {
		// Unattended startup skips hydrating FollowedThreads; let sync decide.
		return false
	}
	n := s.buildNotification(target.RoomID, &jsoncmd.SyncNotification{Event: ev, Highlight: highlight, Sound: unread.Is(database.UnreadTypeSound)})
	n.ThreadRoot = root
	if msg := n.Latest(); msg.Encrypted || !msg.Preview.HasContent() {
		return false
	}
	s.notifications.show(n)
	s.log.Debug().Stringer("room_id", target.RoomID).Stringer("event_id", target.EventID).
		Msg("Delivered push notification via fast lane")
	return true
}

// SetPushEndpoint has the homeserver send the account's push messages to
// endpoint, and no longer to the last one. They name the room and the message
// but do not hold its content.
func (s *Service) SetPushEndpoint(ctx context.Context, endpoint string) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	err := setPushEndpoint(ctx, s.client.Client, s.prefs, endpoint)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to register push endpoint on homeserver")
		return err
	}
	s.log.Info().Msg("Registered push endpoint on homeserver")
	return nil
}

// DropPushEndpoint has the homeserver send the account's push messages
// nowhere. After an error the endpoint stays on record, for the next call.
func (s *Service) DropPushEndpoint(ctx context.Context) error {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	last := s.prefs.Get().PushEndpoint
	if last == "" {
		return nil
	}
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	err := dropPushEndpoint(ctx, s.client.Client, s.prefs, last)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to remove push endpoint from homeserver")
		return err
	}
	s.log.Info().Msg("Removed push endpoint from homeserver")
	return nil
}

func setPushEndpoint(ctx context.Context, cli *mautrix.Client, prefs *config.AccountPrefsStore, endpoint string) error {
	u := parseWebURL(endpoint)
	if u == nil || len(endpoint) > maxPushEndpoint {
		return errors.New("unusable push endpoint")
	}
	gateway, err := pushGateway(ctx, cli.Client, u)
	if err != nil {
		return err
	}
	if last := prefs.Get().PushEndpoint; last != "" && last != endpoint {
		if err := dropPushEndpoint(ctx, cli, prefs, last); err != nil {
			return err
		}
	}
	// On record first, so that what the homeserver takes can be taken back.
	p := prefs.Save(func(p *config.AccountPreferences) { p.PushEndpoint = endpoint })
	return registerPusher(ctx, cli, endpoint, gateway, p.PushReceipt)
}

func registerPusher(ctx context.Context, cli *mautrix.Client, endpoint, gateway, receipt string) error {
	data := mautrix.PusherData{"url": gateway, "format": "event_id_only"}
	if receipt != "" && gateway == crychicPushOrigin+pushGatewayPath && matchesPushReceipt(endpoint, receipt) {
		data[pushReceiptKey] = receipt
	}
	kind := mautrix.PusherKindHTTP
	return cli.SetPusher(ctx, &mautrix.Pusher{
		AppID:             pushAppID,
		AppDisplayName:    "Crychic",
		DeviceDisplayName: initialDeviceDisplayName,
		Kind:              &kind,
		Language:          "en",
		PushKey:           endpoint,
		Data:              data,
	})
}

// Only the gateway can authenticate the MAC. Check the fingerprint locally to
// discard delayed messages for the previous subscription before updating the HS.
func matchesPushReceipt(endpoint, receipt string) bool {
	encoded, ok := strings.CutPrefix(endpoint, crychicWebPush)
	if !ok || encoded == "" || strings.ContainsAny(encoded, "/?#") {
		return false
	}
	token, err := url.PathUnescape(encoded)
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(token))
	mac, ok := strings.CutPrefix(receipt, "v1."+base64.RawURLEncoding.EncodeToString(digest[:])+".")
	if !ok || len(mac) != base64.RawURLEncoding.EncodedLen(sha256.Size) {
		return false
	}
	_, err = base64.RawURLEncoding.Strict().DecodeString(mac)
	return err == nil
}

// AcceptPushReceipt updates the existing pusher once. On failure the gateway
// will include the receipt again with the next ordinary notification.
func (s *Service) AcceptPushReceipt(ctx context.Context, receipt string) error {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	p := s.prefs.Get()
	if receipt == p.PushReceipt || !matchesPushReceipt(p.PushEndpoint, receipt) {
		return nil
	}
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, pushGatewayWait)
	defer cancel()
	if err := registerPusher(ctx, s.client.Client, p.PushEndpoint, crychicPushOrigin+pushGatewayPath, receipt); err != nil {
		return err
	}
	s.prefs.Save(func(p *config.AccountPreferences) { p.PushReceipt = receipt })
	return nil
}

func dropPushEndpoint(ctx context.Context, cli *mautrix.Client, prefs *config.AccountPrefsStore, endpoint string) error {
	// A pusher without a kind is removed.
	if err := cli.SetPusher(ctx, &mautrix.Pusher{AppID: pushAppID, PushKey: endpoint}); err != nil {
		return err
	}
	prefs.Save(func(p *config.AccountPreferences) {
		p.PushEndpoint = ""
		p.PushReceipt = ""
	})
	return nil
}

// pushGateway is the gateway that passes messages on to endpoint: its own
// server if that is one, else the public one. It fails if that server does not
// answer, as the public gateway may then not reach it either.
func pushGateway(ctx context.Context, hc *http.Client, endpoint *url.URL) (string, error) {
	// Keep Crychic subscriptions on their issuing gateway even during a discovery outage.
	if strings.HasPrefix(endpoint.String(), crychicWebPush) {
		return crychicPushOrigin + pushGatewayPath, nil
	}
	ctx, cancel := context.WithTimeout(ctx, pushGatewayWait)
	defer cancel()
	own := endpoint.Scheme + "://" + endpoint.Host + pushGatewayPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, own, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("ask the push server: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var answer struct {
		UnifiedPush struct {
			Gateway string `json:"gateway"`
		} `json:"unifiedpush"`
	}
	if resp.StatusCode == http.StatusOK && json.UnmarshalRead(io.LimitReader(resp.Body, 4<<10), &answer) == nil && answer.UnifiedPush.Gateway == "matrix" {
		return own, nil
	}
	return publicPushGateway, nil
}
