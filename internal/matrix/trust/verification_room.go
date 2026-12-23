// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

const (
	// roomRequestLifetime is how long after it was sent a request can be answered.
	roomRequestLifetime = 10 * time.Minute
	// roomRequestMaxSkew is how far in the future a request may be dated.
	roomRequestMaxSkew = 5 * time.Minute
	// roomPromptTimeout closes a prompt that the user does not answer.
	roomPromptTimeout = 2 * time.Minute
	// roomPromptMargin closes the prompt before the helper expires the
	// request, which would send a cancellation the user never asked for.
	roomPromptMargin = 5 * time.Second
)

// roomVerifications routes the in-room events that verify other users.
//
// Requests wait here, unknown to the helper, until the user is asked about
// them: the helper sends a cancellation to the room for every request it knows
// that expires.
type roomVerifications struct {
	mu      sync.Mutex
	queue   []*event.Event
	running bool
	// seen holds when an event was queued. Sync repeats events, for example
	// when somebody reacts to them, and the helper cancels on a repeat.
	seen     map[id.EventID]time.Time
	requests map[id.EventID]*event.Event
}

func newRoomVerifications() roomVerifications {
	return roomVerifications{
		seen:     make(map[id.EventID]time.Time),
		requests: make(map[id.EventID]*event.Event),
	}
}

// push queues evt and reports whether the caller must start draining.
func (r *roomVerifications) push(evt *event.Event) (start bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	maps.DeleteFunc(r.seen, func(_ id.EventID, at time.Time) bool {
		return now.Sub(at) > roomRequestLifetime+roomRequestMaxSkew
	})
	if _, ok := r.seen[evt.ID]; ok {
		return false
	}
	r.seen[evt.ID] = now
	r.queue = append(r.queue, evt)
	start = !r.running
	r.running = true
	return start
}

func (r *roomVerifications) pop() *event.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.queue) == 0 {
		r.running = false
		return nil
	}
	evt := r.queue[0]
	r.queue = r.queue[1:]
	return evt
}

func (r *roomVerifications) addRequest(evt *event.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.requests, func(_ id.EventID, req *event.Event) bool { return requestTimeLeft(req) <= 0 })
	r.requests[evt.ID] = evt
}

// request returns the request eventID if the user can still answer it.
func (r *roomVerifications) request(eventID id.EventID) *event.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	evt := r.requests[eventID]
	if evt == nil || requestTimeLeft(evt) <= 0 {
		return nil
	}
	return evt
}

// closeRequest drops a request that was answered or withdrawn, including one
// that only gets decrypted later.
func (r *roomVerifications) closeRequest(eventID id.EventID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.requests, eventID)
	r.seen[eventID] = time.Now()
}

func requestTimeLeft(evt *event.Event) time.Duration {
	return time.Until(time.UnixMilli(evt.Timestamp).Add(roomRequestLifetime - roomPromptMargin))
}

// roomVerificationEvent converts a synced event, or returns nil when it is not
// a recent verification event.
func roomVerificationEvent(e *database.Event) *event.Event {
	if e == nil || e.ID == "" || e.StateKey != nil || e.RedactedBy != "" || e.RelationType == event.RelReplace {
		return nil
	}
	evtType, content := e.GetType(), e.Content
	if e.Decrypted != nil {
		content = e.Decrypted
	}
	if !isVerificationEventType(evtType) && (evtType != event.EventMessage || !isVerificationRequest(content)) {
		return nil
	}
	if age := time.Since(e.Timestamp.Time); age > roomRequestLifetime || age < -roomRequestMaxSkew {
		return nil
	}
	evt := &event.Event{
		ID:        e.ID,
		RoomID:    e.RoomID,
		Sender:    e.Sender,
		Type:      evtType,
		Timestamp: e.Timestamp.UnixMilli(),
		Content:   event.Content{VeryRaw: content},
	}
	if err := evt.Content.ParseRaw(evtType); err != nil {
		return nil
	}
	return evt
}

func isVerificationRequest(content jsontext.Value) bool {
	return gjson.GetBytes(content, "msgtype").Str == string(event.MsgVerificationRequest)
}

// verificationTxnID returns the transaction evt belongs to: the request event
// for in-room events, or an explicit ID for to-device ones.
func verificationTxnID(evt *event.Event) id.VerificationTransactionID {
	if evt.RoomID != "" {
		if rel, ok := evt.Content.Parsed.(event.Relatable); ok {
			return id.VerificationTransactionID(rel.OptionalGetRelatesTo().GetReferenceID())
		}
		return ""
	}
	if txn, ok := evt.Content.Parsed.(event.VerificationTransactionable); ok {
		return txn.GetTransactionID()
	}
	return ""
}

// RouteRoomEvents picks the events that verify another user out of synced room
// events. They are handled in order on their own goroutine, since answering
// them sends events and may share a room key first.
func (s *Trust) RouteRoomEvents(evts []*database.Event) {
	v := s.verifier
	if v == nil {
		return
	}
	for _, e := range evts {
		if evt := roomVerificationEvent(e); evt != nil && v.rooms.push(evt) {
			v.startRoomEvents()
		}
	}
}

func (v *verifier) startRoomEvents() {
	v.secretPushMu.Lock()
	defer v.secretPushMu.Unlock()
	if v.pushCtx.Err() != nil {
		return
	}
	v.pushes.Go(func() {
		for evt := v.rooms.pop(); evt != nil; evt = v.rooms.pop() {
			if v.pushCtx.Err() != nil {
				return
			}
			v.handleRoomEvent(v.pushCtx, evt)
		}
	})
}

func (v *verifier) handleRoomEvent(ctx context.Context, evt *event.Event) {
	s := v.trust
	if evt.Sender == s.client().Client.UserID {
		v.handleOwnRoomEvent(ctx, evt)
		return
	}
	if evt.Type == event.EventMessage {
		if evt.Content.AsMessage().To != s.client().Client.UserID || s.host.IsIgnored(evt.Sender) {
			return
		}
		v.rooms.addRequest(evt)
		s.host.Notify()
		// Anyone in a shared room can send a request, so only one from a
		// direct chat may interrupt the user.
		if s.isDirectChat(evt.RoomID, evt.Sender) {
			if err := s.promptRoomRequest(ctx, evt); err != nil {
				s.log.Debug().Err(err).Stringer("event_id", evt.ID).Msg("Not asking about verification request")
			}
		}
		return
	}
	txnID := verificationTxnID(evt)
	if req := v.rooms.request(id.EventID(txnID)); req != nil && evt.Type == event.InRoomVerificationCancel &&
		req.Sender == evt.Sender && req.RoomID == evt.RoomID {
		v.rooms.closeRequest(req.ID)
		s.host.Notify()
	}
	if _, err := v.store.GetVerificationTransaction(ctx, txnID); err == nil {
		s.dispatchVerificationEvent(ctx, evt)
	}
}

// handleOwnRoomEvent stops asking about a request that another of the user's
// devices answered. Unlike with to-device requests, nobody sends a cancellation
// for that.
func (v *verifier) handleOwnRoomEvent(ctx context.Context, evt *event.Event) {
	s := v.trust
	switch evt.Type {
	case event.InRoomVerificationReady:
		if evt.Content.AsVerificationReady().FromDevice == s.client().Client.DeviceID {
			return
		}
	case event.InRoomVerificationCancel:
	default:
		return
	}
	txnID := verificationTxnID(evt)
	if txnID == "" {
		return
	}
	v.rooms.closeRequest(id.EventID(txnID))
	v.closePrompt(ctx, txnID)
	s.host.Notify()
}

// closePrompt hides an unanswered request without answering it.
func (v *verifier) closePrompt(ctx context.Context, txnID id.VerificationTransactionID) {
	closed := false
	v.trust.updateVerification(txnID, func(cur *state.Verification) {
		if cur.Phase == state.VerificationIncoming {
			*cur = state.Verification{}
			closed = true
		}
	})
	if !closed {
		return
	}
	if err := v.helper.DismissVerification(ctx, txnID); err != nil && !errors.Is(err, verificationhelper.ErrUnknownVerificationTransaction) {
		v.trust.log.Warn().Err(err).Stringer("transaction_id", txnID).Msg("Failed to dismiss verification request")
	}
}

func (s *Trust) isDirectChat(roomID id.RoomID, userID id.UserID) bool {
	var direct bool
	s.store.WithRLock(func(st *state.Store) {
		r := st.Rooms[roomID]
		direct = r != nil && r.IsDirect() && r.DMUserID == userID
	})
	return direct
}

// CanAnswerRequest reports whether the verification request eventID is still
// waiting for this user.
func (s *Trust) CanAnswerRequest(eventID id.EventID) bool {
	return s.verifier != nil && s.verifier.rooms.request(eventID) != nil
}

// OpenRequest asks the user about the verification request eventID.
func (s *Trust) OpenRequest(ctx context.Context, eventID id.EventID) error {
	if s.verifier == nil {
		return mxerr.ErrNotLoggedIn
	}
	evt := s.verifier.rooms.request(eventID)
	if evt == nil {
		return ErrVerifyNoRequest
	}
	return s.promptRoomRequest(ctx, evt)
}

func (s *Trust) promptRoomRequest(ctx context.Context, evt *event.Event) error {
	if s.currentVerification().Active() {
		return ErrVerifyInProgress
	}
	v := s.verifier
	v.router.Dispatch(ctx, evt)
	txnID := id.VerificationTransactionID(evt.ID)
	if s.currentVerification().TxnID != txnID {
		return ErrVerifyUnsupported
	}
	time.AfterFunc(min(roomPromptTimeout, requestTimeLeft(evt)), func() {
		v.closePrompt(context.WithoutCancel(ctx), txnID)
	})
	return nil
}

// StartUserVerification asks userID to verify this user in roomID.
func (s *Trust) StartUserVerification(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	if s.verifier == nil {
		return mxerr.ErrNotLoggedIn
	}
	if !s.client().VerificationState.IsVerified || s.client().Crypto.GetCrossSigningKeys() == nil {
		return ErrVerifyOwnDeviceFirst
	}
	if s.currentVerification().Active() {
		return ErrVerifyInProgress
	}
	if err := s.fetchIdentity(ctx, userID); err != nil {
		return err
	}
	txnID, err := s.verifier.helper.StartInRoomVerification(ctx, roomID, userID)
	if err != nil {
		return err
	}
	s.setVerification(state.Verification{TxnID: txnID, Phase: state.VerificationWaiting, UserID: userID, RoomID: roomID})
	return nil
}

// fetchIdentity loads the current identity of userID. The helper compares
// against the stored keys, and only a stored identity can become trusted.
func (s *Trust) fetchIdentity(ctx context.Context, userID id.UserID) error {
	mach := s.client().Crypto
	if _, err := mach.FetchKeys(ctx, []id.UserID{userID}, true); err != nil {
		return err
	}
	keys, err := mach.CryptoStore.GetCrossSigningKeys(ctx, userID)
	if err != nil {
		return err
	}
	if keys[id.XSUsageMaster].Key == "" {
		return ErrVerifyNoIdentity
	}
	return nil
}

// finishUserVerification reports the outcome of verifying another user. The
// steps also complete when the other side only proved its device key, which
// leaves the user unverified.
func (s *Trust) finishUserVerification(ctx context.Context, v state.Verification) {
	trusted, err := s.client().Crypto.IsUserTrusted(ctx, v.UserID)
	if err == nil && trusted {
		err = s.client().AcceptUserIdentity(ctx, v.UserID)
	}
	if err != nil {
		s.log.Err(err).Stringer("user_id", v.UserID).Msg("Failed to finish verifying user")
	}
	s.updateVerification(v.TxnID, func(cur *state.Verification) {
		if trusted {
			*cur = state.Verification{TxnID: v.TxnID, Phase: state.VerificationVerified, UserID: v.UserID, RoomID: v.RoomID}
			return
		}
		cur.Phase = state.VerificationCancelled
		cur.CancelKind = state.VerifyCancelNoIdentity
	})
}
