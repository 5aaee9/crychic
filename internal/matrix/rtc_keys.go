// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/matrix/rtcwire"

	"context"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
)

// CallKeyLength is the m.per_member key size; MSC4195 asks for at least 32 bytes.
const CallKeyLength = 32

// callKeyMaxAge drops received keys no member claimed, so the map stays bounded.
const (
	callKeyMaxAge        = time.Hour
	callKeyFetchTimeout  = 10 * time.Second
	callKeyFetchCooldown = 30 * time.Second
)

// CallKey is a media key a member shared, verified against its membership.
type CallKey struct {
	UserID   id.UserID
	DeviceID id.DeviceID
	MemberID string
	Index    int
	Key      []byte
}

type receivedCallKey struct {
	sender    id.UserID
	senderKey id.SenderKey
	roomID    id.RoomID
	memberID  string
	index     int
	key       []byte
	at        time.Time
}

// callKeyStore keeps received keys until used, before their membership event arrives.
type callKeyStore struct {
	mu          sync.Mutex
	keys        []receivedCallKey
	keyFetching map[id.UserID]chan struct{}
	keyFetched  map[id.UserID]time.Time
}

func (st *callKeyStore) add(k receivedCallKey) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.keys = slices.DeleteFunc(st.keys, func(o receivedCallKey) bool {
		return k.at.Sub(o.at) > callKeyMaxAge ||
			o.roomID == k.roomID && o.sender == k.sender && o.memberID == k.memberID && o.index == k.index
	})
	st.keys = append(st.keys, k)
}

func (st *callKeyStore) forRoom(roomID id.RoomID) []receivedCallKey {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []receivedCallKey
	for _, k := range st.keys {
		if k.roomID == roomID {
			out = append(out, k)
		}
	}
	return out
}

func (st *callKeyStore) clear() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.keys = nil
	st.keyFetched = nil
}

// CallObserver hears about changes to a room's call members or keys.
type CallObserver func(roomID id.RoomID)

// SetCallObserver sets who hears about call changes; it runs on sync and decryption.
func (s *Service) SetCallObserver(fn CallObserver) {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	s.callObserver = fn
}

func (s *Service) callChanged(roomID id.RoomID) {
	s.callMu.Lock()
	fn := s.callObserver
	s.callMu.Unlock()
	if fn != nil {
		fn(roomID)
	}
}

// handleCallKey stores an m.rtc.encryption_key; plain and uncross-signed keys are dropped.
func (s *Service) handleCallKey(ctx context.Context, td *jsoncmd.SyncToDevice) {
	if !td.Encrypted || td.SenderKey == "" {
		s.log.Warn().Stringer("sender", td.Sender).Stringer("type", td.Type).Str("reason", "unencrypted").Msg("Dropping call key")
		return
	}
	c, ok := rtcwire.ParseEncryptionKey(td.Sender, td.Content)
	if !ok {
		s.log.Warn().Stringer("sender", td.Sender).Stringer("type", td.Type).Str("reason", "parse_failed").Msg("Dropping call key")
		return
	}
	key, err := base64.RawStdEncoding.DecodeString(c.MediaKey.Key)
	if err != nil {
		key, err = base64.StdEncoding.DecodeString(c.MediaKey.Key)
	}
	if err != nil || len(key) < 16 {
		s.log.Warn().Err(err).Stringer("sender", td.Sender).Stringer("room_id", c.RoomID).Int("key_len", len(key)).Str("reason", "invalid_key_material").Msg("Dropping call key")
		return
	}
	reason := s.acceptCallKey(ctx, td.Sender, td.SenderKey, c, key)
	if reason == "" {
		return
	}
	if s.client == nil || s.client.Crypto == nil {
		s.log.Warn().Stringer("sender", td.Sender).Stringer("room_id", c.RoomID).Str("member_id", c.MemberID).Str("reason", reason).Msg("Dropping call key")
		return
	}
	// A peer's device keys may not be cached yet (common in room-state calls where
	// no Megolm session has been shared); fetch once off the sync goroutine.
	sender, senderKey := td.Sender, td.SenderKey
	go func() {
		fetchCtx := s.log.WithContext(context.Background())
		if s.refreshCallUserKeys(fetchCtx, sender) {
			reason = s.acceptCallKey(fetchCtx, sender, senderKey, c, key)
			if reason == "" {
				return
			}
		}
		s.log.Warn().Stringer("sender", sender).Stringer("room_id", c.RoomID).Str("member_id", c.MemberID).Str("reason", reason).Msg("Dropping call key")
	}()
}

func (s *Service) acceptCallKey(ctx context.Context, sender id.UserID, senderKey id.SenderKey, c rtcwire.EncryptionKey, key []byte) string {
	if s.client == nil || s.client.CryptoStore == nil || s.client.Crypto == nil {
		return "no_crypto"
	}
	d := s.deviceByIdentityKey(ctx, sender, senderKey)
	if d == nil {
		return "unknown_device"
	}
	if !s.crossSignedDevice(ctx, d) {
		return "not_cross_signed"
	}
	if c.Member != nil && c.Member.ClaimedDeviceID != "" && c.Member.ClaimedDeviceID != d.DeviceID {
		return "claimed_device_mismatch"
	}
	s.callKeys.add(receivedCallKey{
		sender: sender, senderKey: senderKey, roomID: c.RoomID,
		memberID: c.MemberID, index: c.MediaKey.Index, key: key, at: time.Now(),
	})
	s.log.Info().Stringer("sender", sender).Stringer("room_id", c.RoomID).Str("member_id", c.MemberID).Stringer("device_id", d.DeviceID).Int("key_index", c.MediaKey.Index).Msg("Accepted call media key")
	s.callChanged(c.RoomID)
	return ""
}

// refreshCallUserKeys queries a peer's device and cross-signing keys at most once per cooldown,
// coalescing concurrent lookups for the same user.
func (s *Service) refreshCallUserKeys(ctx context.Context, userID id.UserID) bool {
	client := s.client
	if client == nil || client.Crypto == nil || userID == "" {
		return false
	}
	s.callKeys.mu.Lock()
	if ch, ok := s.callKeys.keyFetching[userID]; ok {
		s.callKeys.mu.Unlock()
		select {
		case <-ch:
			return true
		case <-ctx.Done():
			return false
		}
	}
	if last := s.callKeys.keyFetched[userID]; !last.IsZero() && time.Since(last) < callKeyFetchCooldown {
		s.callKeys.mu.Unlock()
		return false
	}
	if s.callKeys.keyFetching == nil {
		s.callKeys.keyFetching = make(map[id.UserID]chan struct{})
	}
	ch := make(chan struct{})
	s.callKeys.keyFetching[userID] = ch
	s.callKeys.mu.Unlock()

	fetchCtx, cancel := context.WithTimeout(ctx, callKeyFetchTimeout)
	defer cancel()
	_, err := client.Crypto.FetchKeys(fetchCtx, []id.UserID{userID}, true)

	s.callKeys.mu.Lock()
	delete(s.callKeys.keyFetching, userID)
	if err == nil {
		if s.callKeys.keyFetched == nil {
			s.callKeys.keyFetched = make(map[id.UserID]time.Time)
		}
		s.callKeys.keyFetched[userID] = time.Now()
	}
	close(ch)
	s.callKeys.mu.Unlock()
	return err == nil
}

func (s *Service) deviceByIdentityKey(ctx context.Context, userID id.UserID, key id.SenderKey) *id.Device {
	devices, err := s.client.CryptoStore.GetDevices(ctx, userID)
	if err != nil {
		return nil
	}
	for _, d := range devices {
		if d.IdentityKey == key {
			return d
		}
	}
	return nil
}

func (s *Service) crossSignedDevice(ctx context.Context, d *id.Device) bool {
	if d.Deleted {
		return false
	}
	trust, err := s.client.Crypto.ResolveTrustContext(ctx, d)
	return err == nil && trust >= id.TrustStateCrossSignedUntrusted
}

// memberSenderKey binds a membership to the device that may send its media keys.
func (s *Service) memberSenderKey(ctx context.Context, roomID id.RoomID, m rtcMember) id.SenderKey {
	if m.Event.Type == rtcwire.RoomStateEvent {
		// Room state is not Megolm-encrypted. Bind the claim to the room sender's
		// cross-signed device; incoming media keys must independently pass Olm.
		d, err := s.client.CryptoStore.GetDevice(ctx, m.Event.Sender, m.Content.Member.DeviceID)
		if (err != nil || d == nil || !s.crossSignedDevice(ctx, d)) && s.refreshCallUserKeys(ctx, m.Event.Sender) {
			d, err = s.client.CryptoStore.GetDevice(ctx, m.Event.Sender, m.Content.Member.DeviceID)
		}
		if err != nil || d == nil || !s.crossSignedDevice(ctx, d) {
			return ""
		}
		return d.IdentityKey
	}
	if m.Event.MegolmSessionID == "" {
		return ""
	}
	sess, err := s.client.CryptoStore.GetGroupSession(ctx, roomID, m.Event.MegolmSessionID)
	if err != nil || sess == nil {
		return ""
	}
	return sess.SenderKey
}

// CallKeys returns the received keys whose sender and device match a joined member.
func (s *Service) CallKeys(ctx context.Context, roomID id.RoomID) []CallKey {
	return verifiedCallKeys(s.callKeys.forRoom(roomID), s.rtc.get(roomID), func(m rtcMember) id.SenderKey {
		return s.memberSenderKey(ctx, roomID, m)
	})
}

func verifiedCallKeys(received []receivedCallKey, members []rtcMember, senderKeyOf func(rtcMember) id.SenderKey) []CallKey {
	var out []CallKey
	for _, k := range received {
		if k.senderKey == "" {
			continue
		}
		i := slices.IndexFunc(members, func(m rtcMember) bool { return m.Content.Member.ID == k.memberID })
		if i < 0 {
			// compat(element-call): pre-sticky Element Call may send a per-session UUID in member.id while
			// room state uses user:device; bind by authenticated Olm sender and device key.
			i = slices.IndexFunc(members, func(m rtcMember) bool {
				if m.Event.Type != rtcwire.RoomStateEvent || m.Event.Sender != k.sender {
					return false
				}
				sk := senderKeyOf(m)
				return sk != "" && sk == k.senderKey
			})
		}
		if i < 0 || members[i].Event.Sender != k.sender {
			continue
		}
		if sk := senderKeyOf(members[i]); sk == "" || sk != k.senderKey {
			continue
		}
		out = append(out, CallKey{UserID: k.sender, DeviceID: members[i].Content.Member.DeviceID, MemberID: members[i].Content.Member.ID, Index: k.index, Key: k.key})
	}
	return out
}

// ErrNoCallKeyRecipients means no other member's device could be found.
var ErrNoCallKeyRecipients = errors.New("no call member devices to share the key with")

// SendCallKey sends only to authenticated devices of this session's members.
func (s *Service) SendCallKey(ctx context.Context, c *CallSession, key []byte, index int) error {
	mediaKey := rtcwire.MediaKey{Key: base64.RawStdEncoding.EncodeToString(key), Index: index}
	batches := make(map[string]*mautrix.ReqSendToDevice)
	for _, m := range s.rtc.get(c.RoomID) {
		if m.Content.SlotID != c.slot.id || m.Content.Member.ID == c.MemberID {
			continue
		}
		senderKey := s.memberSenderKey(ctx, c.RoomID, m)
		if senderKey == "" {
			s.log.Warn().Stringer("room_id", c.RoomID).Stringer("user_id", m.Event.Sender).Str("member_id", m.Content.Member.ID).Str("reason", "no_sender_key").Msg("Skipping call key recipient")
			continue
		}
		d := s.deviceByIdentityKey(ctx, m.Event.Sender, senderKey)
		if d == nil && s.refreshCallUserKeys(ctx, m.Event.Sender) {
			d = s.deviceByIdentityKey(ctx, m.Event.Sender, senderKey)
		}
		if d == nil {
			s.log.Warn().Stringer("room_id", c.RoomID).Stringer("user_id", m.Event.Sender).Str("member_id", m.Content.Member.ID).Str("reason", "unknown_device").Msg("Skipping call key recipient")
			continue
		}
		if m.Content.Member.DeviceID != "" && m.Content.Member.DeviceID != d.DeviceID {
			s.log.Warn().Stringer("room_id", c.RoomID).Stringer("user_id", m.Event.Sender).Str("member_id", m.Content.Member.ID).Str("reason", "device_id_mismatch").Msg("Skipping call key recipient")
			continue
		}
		kind := rtcwire.KeyType(m.Event.Type, m.Content.SlotID)
		if batches[kind] == nil {
			batches[kind] = &mautrix.ReqSendToDevice{Messages: map[id.UserID]map[id.DeviceID]*event.Content{}}
		}
		messages := batches[kind].Messages
		if messages[d.UserID] == nil {
			messages[d.UserID] = map[id.DeviceID]*event.Content{}
		}
		content := rtcwire.NewEncryptionKey(kind, c.RoomID, c.MemberID, c.DeviceID, mediaKey)
		messages[d.UserID][d.DeviceID] = &event.Content{Parsed: &content}
	}
	if len(batches) == 0 {
		return ErrNoCallKeyRecipients
	}
	var result error
	for kind, batch := range batches {
		recipients := 0
		for _, devs := range batch.Messages {
			recipients += len(devs)
		}
		_, err := s.client.SendToDevice(ctx, event.Type{Type: kind, Class: event.ToDeviceEventType}, batch, true)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", c.RoomID).Str("event_type", kind).Int("key_index", index).Int("recipients", recipients).Msg("Failed to send call media key to-device")
		} else {
			s.log.Info().Stringer("room_id", c.RoomID).Str("event_type", kind).Int("key_index", index).Int("recipients", recipients).Msg("Sent call media key to-device")
		}
		result = errors.Join(result, err)
	}
	return result
}
