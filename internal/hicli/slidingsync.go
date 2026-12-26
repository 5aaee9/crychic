package hicli

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/connfail"
	"crychic/internal/hicli/slidingsync"
	"crychic/internal/msc"
)

// The list and subscription settings follow Element X (matrix-rust-sdk RoomListService).
// compat(element-x)
const (
	slidingConnID      = "hicli"
	slidingListName    = "all"
	slidingPollTimeout = 30 * time.Second
	// The all list keeps one event per room. The recent list gives the most
	// active rooms enough history for previews and unread counts, as suggested
	// in MSC4186 under "Changes to timeline_limit".
	slidingListTimelineLimit         = 1
	slidingRecentListName            = "recent"
	slidingRecentRooms               = 100
	slidingRecentTimelineLimit       = 20
	slidingSubscriptionTimelineLimit = 20
	slidingFirstBatch                = 20
	slidingBatch                     = 100
	// After this long without a response, catching up the whole window at once
	// would be slow, so the window starts over from the first batch.
	slidingRecoverAfter = 30 * time.Minute
)

// slidingLazyWildcardState lists the state hicli and its clients read, for servers
// that cannot combine all state with lazy-loaded members. Unlisted types are not
// synced there.
var slidingLazyWildcardState = func() []slidingsync.StateMatcher {
	anyKey := []event.Type{
		event.StateSpaceChild, event.StateSpaceParent, event.StateElementFunctionalMembers,
		event.StateMSC4391BotCommand, event.StateThirdPartyInvite,
		event.StateBridge, event.StateHalfShotBridge,
		event.StatePolicyUser, event.StatePolicyRoom, event.StatePolicyServer,
	}
	emptyKey := []event.Type{
		event.StateCreate, event.StateRoomName, event.StateRoomAvatar, event.StateTopic,
		event.StateCanonicalAlias, event.StatePowerLevels, event.StateJoinRules,
		event.StateHistoryVisibility, event.StateGuestAccess, event.StateEncryption,
		event.StateTombstone, event.StatePinnedEvents, event.StateServerACL,
	}
	var matchers []slidingsync.StateMatcher
	type tuple struct {
		typ    string
		hasKey bool
		key    string
	}
	seen := make(map[tuple]bool)
	add := func(t string, shape msc.RoomState) {
		m := slidingsync.StateMatcher{Type: &t}
		k := tuple{typ: t}
		if shape == msc.RoomStateEmptyKey {
			m.StateKey = ptr.Ptr("")
			k.hasKey = true
			k.key = *m.StateKey
		}
		if !seen[k] {
			seen[k] = true
			matchers = append(matchers, m)
		}
	}
	for _, t := range anyKey {
		add(t.Type, msc.RoomStateAnyKey)
	}
	for _, t := range emptyKey {
		add(t.Type, msc.RoomStateEmptyKey)
	}
	for _, n := range msc.RoomStates() {
		for _, form := range n.Reads() {
			add(form, n.RoomState)
		}
	}
	return matchers
}()

func (h *HiClient) useSlidingSync() bool {
	if h.IsGuest() {
		return false
	}
	return h.Client.SpecVersions.Supports(msc.SlidingSyncFeature)
}

func (h *HiClient) runSync(ctx context.Context) error {
	if h.useSlidingSync() {
		return h.runSlidingSync(ctx)
	}
	return h.Client.SyncWithContext(withStateAfter(ctx))
}

// The v3 shape has no membership field for a ban without a member event,
// and extensions alone do not imply a join.
type slidingSyncMeta struct {
	Cursors    slidingsync.Cursors
	Membership map[id.RoomID]event.Membership
}

func (h *HiClient) runSlidingSync(ctx context.Context) error {
	log := zerolog.Ctx(ctx)
	syncer := h.syncer
	cursors := slidingsync.Cursors{Pos: h.Account.SlidingPos, ToDeviceSince: h.Account.SlidingToDeviceSince}
	log.Info().Bool("resuming", cursors.Pos != "").Msg("Using sliding sync")
	if h.slidingConn == nil {
		h.slidingConn = &slidingsync.Conn{Client: h.Client, LazyWildcardState: slidingLazyWildcardState}
	}
	window := slidingsync.Window{First: slidingFirstBatch, Batch: slidingBatch}
	// Without stored rooms, the first request leaves out the recent list so the
	// first rooms appear quickly. Stored rooms keep it from the start: asked for
	// with a lower timeline_limit than before, a room comes back limited and
	// then expanded, and both replace its stored timeline.
	stored, err := h.DB.Room.GetBySortTS(ctx, time.UnixMilli(math.MaxInt64), 1)
	if err != nil {
		return &connfail.ApplyError{Err: err}
	}
	withRecent := len(stored) > 0 && !h.Unattended
	resetWindow := func() {
		window.Reset()
		if h.VerificationState.IsVerified {
			// Report loading before the first response, whose count is not known yet.
			h.slidingProgress.Store(&SlidingProgress{})
		}
	}
	resetWindow()
	h.slidingFailing.Store(false)
	stopPresenceKeepalive := h.startSlidingPresenceKeepalive(ctx)
	defer stopPresenceKeepalive()
	lastResponse := time.Now()
	// After a failure, return immediately so the sync status recovers without waiting for new events.
	failing := true
	for {
		if time.Since(lastResponse) > slidingRecoverAfter {
			resetWindow()
		}
		// Unverified devices send no list, and unattended runs stop after the first pass.
		growing := !h.Unattended && h.VerificationState.IsVerified && window.Growing()
		req := h.slidingRequest(cursors, failing || growing, window.Range(), withRecent)
		reqCtx, cancelReq := context.WithCancel(ctx)
		// Resubscribing cancels requests on purpose, which mautrix logs as a
		// warning with the whole body. Real failures still reach OnFailedSync.
		reqCtx = log.Level(zerolog.ErrorLevel).WithContext(reqCtx)
		h.setSlidingRequestCancel(cancelReq)
		resp, err := h.slidingConn.Sync(reqCtx, req)
		h.setSlidingRequestCancel(nil)
		resubscribed := reqCtx.Err() != nil
		cancelReq()
		if ctx.Err() != nil {
			return ctx.Err()
		} else if resubscribed {
			// Subscriptions changed mid-request; resend with the same pos and drop any response.
			continue
		} else if slidingsync.IsUnknownPos(err) {
			log.Warn().Msg("Sliding sync connection expired, starting a new one")
			if err := h.DB.Account.PutSlidingCursors(ctx, h.Account.UserID, "", cursors.ToDeviceSince); err != nil {
				return &connfail.ApplyError{Err: err}
			}
			h.Account.SlidingPos = ""
			cursors.Pos = ""
			resetWindow()
			continue
		} else if err != nil {
			failing = true
			h.slidingFailing.Store(true)
			delay, fatalErr := syncer.OnFailedSync(nil, err)
			if fatalErr != nil {
				return fatalErr
			} else if delay <= 0 {
				continue
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
			continue
		}
		failing = false
		h.slidingFailing.Store(false)
		lastResponse = time.Now()
		v3Resp, stubs := slidingsync.ToRespSync(resp, h.Account.NextBatch)
		if len(stubs) > 0 {
			log.Warn().Int("rooms", len(stubs)).Msg("Ignoring deleted state entries from sliding sync")
		}
		// Update progress first so the event handlers of this response already see it.
		if list, ok := resp.Lists[slidingListName]; ok {
			if !h.Unattended {
				withRecent = true
			}
			window.Update(list.Count)
			covered, count := window.Progress()
			h.slidingProgress.Store(&SlidingProgress{Covered: covered, Total: count, Done: h.Unattended || !window.Growing()})
		}
		membership := make(map[id.RoomID]event.Membership, len(resp.Rooms))
		for rid, room := range resp.Rooms {
			membership[rid] = room.Membership
		}
		since := cursors.Pos
		cursors.Pos = resp.Pos
		if resp.Extensions.ToDevice != nil {
			cursors.ToDeviceSince = resp.Extensions.ToDevice.NextBatch
		}
		meta := &slidingSyncMeta{Cursors: cursors, Membership: membership}
		if err = syncer.processResponse(ctx, v3Resp, since, meta); err != nil {
			return err
		}
	}
}

// SetSlidingSubscriptions sets the rooms that sync with a longer timeline, such
// as the room the user has open. A request in flight is resent right away.
func (h *HiClient) SetSlidingSubscriptions(roomIDs []id.RoomID) {
	h.slidingLock.Lock()
	defer h.slidingLock.Unlock()
	if slices.Equal(h.slidingSubscriptions, roomIDs) {
		return
	}
	h.slidingSubscriptions = slices.Clone(roomIDs)
	if h.slidingRequestCancel != nil {
		h.slidingRequestCancel()
	}
}

func (h *HiClient) setSlidingRequestCancel(cancel context.CancelFunc) {
	h.slidingLock.Lock()
	h.slidingRequestCancel = cancel
	h.slidingLock.Unlock()
}

// SlidingProgress reports how much of the room list sliding sync has loaded.
// Total is zero until the first response reports the room count.
type SlidingProgress struct {
	Covered int
	Total   int
	Done    bool
}

// SlidingProgress returns the room list loading progress, or nil when sliding
// sync is not loading a room list.
func (h *HiClient) SlidingProgress() *SlidingProgress {
	return h.slidingProgress.Load()
}

func (h *HiClient) slidingRequest(cursors slidingsync.Cursors, immediate bool, listRange *[2]int, withRecent bool) *slidingsync.Request {
	req := &slidingsync.Request{
		ConnID:      slidingConnID,
		Pos:         cursors.Pos,
		SetPresence: h.Client.SyncPresence,
		Extensions: &slidingsync.ExtensionsRequest{
			ToDevice:    &slidingsync.ToDeviceRequest{Enabled: true, Since: cursors.ToDeviceSince},
			E2EE:        &slidingsync.ExtensionToggle{Enabled: true},
			AccountData: &slidingsync.ExtensionToggle{Enabled: true},
			Receipts:    &slidingsync.ExtensionToggle{Enabled: true},
		},
	}
	if !h.Unattended {
		req.Extensions.Typing = &slidingsync.ExtensionToggle{Enabled: true}
	}
	if h.Client.SpecVersions.Supports(msc.StickyEventsFeature) {
		req.Extensions.StickyEvents = &slidingsync.ExtensionToggle{Enabled: true}
	}
	if !immediate {
		req.Timeout = int(slidingPollTimeout.Milliseconds())
	}
	// Unverified devices only sync encryption data, like the /v3 filter.
	if !h.VerificationState.IsVerified {
		return req
	}
	allState := slidingsync.RequiredState{Include: []slidingsync.StateMatcher{{}}, LazyMembers: true}
	req.Lists = map[string]slidingsync.ListConfig{
		slidingListName: {
			RoomConfig: slidingsync.RoomConfig{TimelineLimit: slidingListTimelineLimit, RequiredState: allState},
			Range:      listRange,
		},
	}
	if withRecent {
		recentEnd := slidingRecentRooms - 1
		if listRange != nil && listRange[1] < recentEnd {
			recentEnd = listRange[1]
		}
		req.Lists[slidingRecentListName] = slidingsync.ListConfig{
			RoomConfig: slidingsync.RoomConfig{TimelineLimit: slidingRecentTimelineLimit, RequiredState: allState},
			Range:      &[2]int{0, recentEnd},
		}
	}
	h.slidingLock.Lock()
	defer h.slidingLock.Unlock()
	if len(h.slidingSubscriptions) > 0 {
		req.RoomSubscriptions = make(map[id.RoomID]slidingsync.RoomConfig, len(h.slidingSubscriptions))
		for _, roomID := range h.slidingSubscriptions {
			req.RoomSubscriptions[roomID] = slidingsync.RoomConfig{
				TimelineLimit: slidingSubscriptionTimelineLimit,
				RequiredState: allState,
			}
		}
	}
	return req
}
