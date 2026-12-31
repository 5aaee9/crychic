// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"

	"crychic/internal/theme"
)

var commonPowerLevelEventTypes = []string{
	event.EventMessage.Type,
	event.EventEncrypted.Type,
	event.EventReaction.Type,
	event.EventSticker.Type,
	event.StateRoomName.Type,
	event.StateTopic.Type,
	event.StateRoomAvatar.Type,
	event.StateJoinRules.Type,
	event.StateCanonicalAlias.Type,
	event.StateHistoryVisibility.Type,
	event.StatePowerLevels.Type,
	event.StatePinnedEvents.Type,
	event.StateTombstone.Type,
	event.StateServerACL.Type,
	event.StateEncryption.Type,
}

func (a *App) roomPowerLevelsSnapshot(roomID id.RoomID) matrix.RoomPowerLevelsSnapshot {
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.getPowerLevels != nil {
		return a.roomSettingsHooks.getPowerLevels(roomID)
	}
	if a.matrix == nil || roomID == "" {
		return matrix.RoomPowerLevelsSnapshot{}
	}
	return a.matrix.GetRoomPowerLevels(context.Background(), roomID)
}

func (a *App) updateRoomPowerLevels(ctx context.Context, svc *matrix.Service, roomID id.RoomID, patch matrix.RoomPowerLevelsPatch) error {
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.updatePowerLevels != nil {
		return a.roomSettingsHooks.updatePowerLevels(ctx, roomID, patch)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.UpdateRoomPowerLevels(ctx, roomID, patch)
}

func formatEventOverrideLabel(msgs locales.Messages, evType string) (title, subtitle string) {
	switch evType {
	case event.EventMessage.Type:
		return msgs.PermEventMessage(), evType
	case event.EventEncrypted.Type:
		return msgs.PermEventEncrypted(), evType
	case event.EventReaction.Type:
		return msgs.PermEventReaction(), evType
	case event.EventSticker.Type:
		return msgs.PermEventSticker(), evType
	}
	label := formatPowerLevelRule(msgs, state.PowerLevelRuleChange{Key: "events", EventType: evType})
	if label != "" && label != evType {
		return label, evType
	}
	return evType, ""
}

// Retained editors keep their signal even when Discard or Save leaves the keys unchanged.
func resetOverrideInputs[K comparable](cx *core.Scope, inputs map[K]*core.Signal[string], levels map[K]int) {
	for key := range inputs {
		if _, ok := levels[key]; !ok {
			delete(inputs, key)
		}
	}
	for key, level := range levels {
		value := strconv.Itoa(level)
		if sig := inputs[key]; sig != nil {
			sig.Set(value)
		} else {
			inputs[key] = core.NewSignal(cx, value)
		}
	}
}

func (a *App) roomPermissionsSubpage(cx *core.Scope, roomID id.RoomID, isSpace bool) core.Node {
	snap := a.roomPowerLevelsSnapshot(roomID)
	saving := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	// Per-field input signals keep focus stable across keystrokes.
	inviteSig := core.NewSignal(cx, strconv.Itoa(snap.Invite))
	kickSig := core.NewSignal(cx, strconv.Itoa(snap.Kick))
	banSig := core.NewSignal(cx, strconv.Itoa(snap.Ban))
	redactSig := core.NewSignal(cx, strconv.Itoa(snap.Redact))
	notifySig := core.NewSignal(cx, strconv.Itoa(snap.NotifyRoom))
	usersDefSig := core.NewSignal(cx, strconv.Itoa(snap.UsersDefault))
	eventsDefSig := core.NewSignal(cx, strconv.Itoa(snap.EventsDefault))
	stateDefSig := core.NewSignal(cx, strconv.Itoa(snap.StateDefault))

	eventSigs := map[string]*core.Signal[string]{}
	eventKeys := core.NewSignalFunc(cx, sortedEventKeys(snap.Events), slices.Equal)
	resetOverrideInputs(cx, eventSigs, snap.Events)

	userSigs := map[id.UserID]*core.Signal[string]{}
	userKeys := core.NewSignalFunc(cx, sortedUserKeys(snap.Users), slices.Equal)
	resetOverrideInputs(cx, userSigs, snap.Users)

	newEventInput := core.NewSignal(cx, "")
	newUserInput := core.NewSignal(cx, "")
	draftRev := core.NewSignal(cx, 0)
	bumpDraft := func() {
		errMsg.Set("")
		draftRev.Set(draftRev.GetUntracked() + 1)
	}

	resetFromSnap := func(s matrix.RoomPowerLevelsSnapshot) {
		snap = s
		inviteSig.Set(strconv.Itoa(s.Invite))
		kickSig.Set(strconv.Itoa(s.Kick))
		banSig.Set(strconv.Itoa(s.Ban))
		redactSig.Set(strconv.Itoa(s.Redact))
		notifySig.Set(strconv.Itoa(s.NotifyRoom))
		usersDefSig.Set(strconv.Itoa(s.UsersDefault))
		eventsDefSig.Set(strconv.Itoa(s.EventsDefault))
		stateDefSig.Set(strconv.Itoa(s.StateDefault))

		resetOverrideInputs(cx, eventSigs, s.Events)
		eventKeys.Set(sortedEventKeys(s.Events))

		resetOverrideInputs(cx, userSigs, s.Users)
		userKeys.Set(sortedUserKeys(s.Users))
		newEventInput.Set("")
		newUserInput.Set("")
		errMsg.Set("")
		draftRev.Set(draftRev.GetUntracked() + 1)
	}

	isDirty := func() bool {
		_ = draftRev.Get()
		if !snap.CanEdit {
			return false
		}
		if strings.TrimSpace(inviteSig.Get()) != strconv.Itoa(snap.Invite) ||
			strings.TrimSpace(kickSig.Get()) != strconv.Itoa(snap.Kick) ||
			strings.TrimSpace(banSig.Get()) != strconv.Itoa(snap.Ban) ||
			strings.TrimSpace(redactSig.Get()) != strconv.Itoa(snap.Redact) ||
			strings.TrimSpace(notifySig.Get()) != strconv.Itoa(snap.NotifyRoom) ||
			strings.TrimSpace(usersDefSig.Get()) != strconv.Itoa(snap.UsersDefault) ||
			strings.TrimSpace(eventsDefSig.Get()) != strconv.Itoa(snap.EventsDefault) ||
			strings.TrimSpace(stateDefSig.Get()) != strconv.Itoa(snap.StateDefault) {
			return true
		}
		ek := eventKeys.Get()
		if len(ek) != len(snap.Events) {
			return true
		}
		for _, k := range ek {
			orig, ok := snap.Events[k]
			sig := eventSigs[k]
			if !ok || sig == nil || strings.TrimSpace(sig.Get()) != strconv.Itoa(orig) {
				return true
			}
		}
		uk := userKeys.Get()
		if len(uk) != len(snap.Users) {
			return true
		}
		for _, uid := range uk {
			orig, ok := snap.Users[uid]
			sig := userSigs[uid]
			if !ok || sig == nil || strings.TrimSpace(sig.Get()) != strconv.Itoa(orig) {
				return true
			}
		}
		return false
	}

	effectiveSendThreshold := func() int {
		evDef := snap.EventsDefault
		if v, err := strconv.Atoi(strings.TrimSpace(eventsDefSig.Get())); err == nil {
			evDef = v
		}
		msgLvl := evDef
		if sig := eventSigs[event.EventMessage.Type]; sig != nil {
			if v, err := strconv.Atoi(strings.TrimSpace(sig.Get())); err == nil {
				msgLvl = v
			}
		}
		if !snap.IsEncrypted {
			return msgLvl
		}
		encLvl := evDef
		if sig := eventSigs[event.EventEncrypted.Type]; sig != nil {
			if v, err := strconv.Atoi(strings.TrimSpace(sig.Get())); err == nil {
				encLvl = v
			}
		}
		return max(msgLvl, encLvl)
	}

	draftHasSelfDemote := func() bool {
		_ = draftRev.Get()
		if !snap.CanEdit || snap.OwnIsCreator || snap.OwnUserID == "" {
			return false
		}
		newOwn := snap.UsersDefault
		if v, err := strconv.Atoi(strings.TrimSpace(usersDefSig.Get())); err == nil {
			newOwn = v
		}
		if sig := userSigs[snap.OwnUserID]; sig != nil {
			if v, err := strconv.Atoi(strings.TrimSpace(sig.Get())); err == nil {
				newOwn = v
			}
		}
		return newOwn < snap.OwnPowerLevel
	}

	buildPatch := func() (matrix.RoomPowerLevelsPatch, string) {
		msgs := locales.For(cx)
		parseInt := func(raw, fieldName string) (int, string) {
			v, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil {
				return 0, msgs.PermInvalidNumber(fieldName)
			}
			return v, ""
		}

		var patch matrix.RoomPowerLevelsPatch
		var errStr string
		if patch.Invite, errStr = parseInt(inviteSig.GetUntracked(), msgs.PlInvite()); errStr != "" {
			return patch, errStr
		}
		if patch.Kick, errStr = parseInt(kickSig.GetUntracked(), msgs.PlKick()); errStr != "" {
			return patch, errStr
		}
		if patch.Ban, errStr = parseInt(banSig.GetUntracked(), msgs.PlBan()); errStr != "" {
			return patch, errStr
		}
		if patch.Redact, errStr = parseInt(redactSig.GetUntracked(), msgs.PlRedact()); errStr != "" {
			return patch, errStr
		}
		if patch.NotifyRoom, errStr = parseInt(notifySig.GetUntracked(), msgs.PlNotificationsRoom()); errStr != "" {
			return patch, errStr
		}
		if patch.UsersDefault, errStr = parseInt(usersDefSig.GetUntracked(), msgs.PlUsersDefault()); errStr != "" {
			return patch, errStr
		}
		if patch.EventsDefault, errStr = parseInt(eventsDefSig.GetUntracked(), msgs.PlEventsDefault()); errStr != "" {
			return patch, errStr
		}
		if patch.StateDefault, errStr = parseInt(stateDefSig.GetUntracked(), msgs.PlStateDefault()); errStr != "" {
			return patch, errStr
		}

		patch.Events = make(map[string]int, len(eventKeys.GetUntracked()))
		for _, evType := range eventKeys.GetUntracked() {
			if sig := eventSigs[evType]; sig != nil {
				label, _ := formatEventOverrideLabel(msgs, evType)
				v, e := parseInt(sig.GetUntracked(), label)
				if e != "" {
					return patch, e
				}
				patch.Events[evType] = v
			}
		}

		patch.Users = make(map[id.UserID]int, len(userKeys.GetUntracked()))
		for _, uid := range userKeys.GetUntracked() {
			if sig := userSigs[uid]; sig != nil {
				v, e := parseInt(sig.GetUntracked(), string(uid))
				if e != "" {
					return patch, e
				}
				patch.Users[uid] = v
			}
		}
		return patch, ""
	}

	saveDraft := func() {
		if saving.Get() || !isDirty() {
			return
		}
		patch, validationErr := buildPatch()
		if validationErr != "" {
			errMsg.Set(validationErr)
			return
		}
		saving.Set(true)
		errMsg.Set("")
		svc := a.matrix
		go func() {
			err := a.updateRoomPowerLevels(context.Background(), svc, roomID, patch)
			cx.Post(func() {
				saving.Set(false)
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				resetFromSnap(a.roomPowerLevelsSnapshot(roomID))
				a.showToast(locales.PermSaved(cx))
			})
		}()
	}

	levelEditor := func(
		cx *core.Scope,
		sig *core.Signal[string],
		testID string,
		editable bool,
		readOnlyLevel int,
		allowMutePresets bool,
		onRemove func(),
	) core.Node {
		if !editable {
			return core.Text{
				ContentFunc: func() string { return formatPowerLevelRole(locales.For(cx), readOnlyLevel) },
				Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
			}
		}
		setLevel := func(v string) {
			sig.Set(v)
			bumpDraft()
		}
		presetItems := make([]dropdownItem, 0, 4)
		if allowMutePresets {
			presetItems = append(presetItems, dropdownItem{
				icon:     lucide.MessageSquareOff,
				label:    func() string { return locales.RoleMuted(cx) },
				onSelect: func() { setLevel(strconv.Itoa(effectiveSendThreshold() - 1)) },
			})
		}
		for _, p := range []struct {
			label func(*core.Scope) string
			level int
		}{
			{locales.DetailsRoleMember, 0},
			{locales.DetailsRoleModerator, 50},
			{locales.DetailsRoleAdmin, 100},
		} {
			if !snap.OwnIsCreator && p.level > snap.OwnPowerLevel {
				continue
			}
			value := strconv.Itoa(p.level)
			presetItems = append(presetItems, radioChoice(
				func() string { return p.label(cx) + " (" + value + ")" },
				func() bool {
					level, err := strconv.Atoi(strings.TrimSpace(sig.Get()))
					return err == nil && level == p.level
				},
				func() { setLevel(value) },
			))
		}

		// Unified neutral container: compact numeric input + preset dropdown chevron.
		pill := core.View{
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Height:       core.Pt(uiPt(30)),
				CornerRadius: uiPt(7),
				Background:   theme.ColorHover,
				Padding:      core.Edges{Left: uiPt(8), Right: uiPt(2)},
				FlexShrink:   core.NoShrink,
			},
			Children: []core.Node{
				func() core.Node {
					inputRef := new(core.Ref)
					return a.adwTextInputMenu(cx, textInputMenuOptions{
						Ref: inputRef,
					}, core.Input{
						Ref:      inputRef,
						TestID:   testID,
						Value:    sig.Get,
						OnChange: setLevel,
						OnSubmit: func(string) { saveDraft() },
						Style: core.Style{
							Width:    core.Pt(uiPt(46)),
							Height:   core.Pt(uiPt(22)),
							FontSize: uiPt(13),
							Color:    theme.ColorText,
						},
					})
				}(),
				a.dropdown(cx, dropdownMenu{
					testID: "presets-" + testID,
					style:  core.Style{FlexShrink: core.NoShrink},
					align:  core.AlignEnd,
					label:  func() string { return locales.PermPresets(cx) },
					trigger: core.View{
						Style: core.Style{
							Width:          core.Pt(uiPt(24)),
							Height:         core.Pt(uiPt(26)),
							CornerRadius:   uiPt(5),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Hover:          &core.Style{Background: theme.ColorActive},
						},
						Children: []core.Node{
							core.Icon{
								SVG:   lucide.ChevronDown(),
								Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
							},
						},
					},
					items: presetItems,
				}),
			},
		}

		if onRemove == nil {
			return pill
		}
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
			Children: []core.Node{
				pill,
				a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.PermRemove(cx) }, nil, onRemove),
			},
		}
	}

	scalarRow := func(title func() string, sig *core.Signal[string], testID string, oldVal int) core.Node {
		editable := snap.CanEdit && (snap.OwnIsCreator || oldVal <= snap.OwnPowerLevel)
		return a.adwActionRowFunc(cx, title, nil, levelEditor(cx, sig, testID, editable, oldVal, false, nil), nil)
	}

	addEventType := func(evType string) {
		evType = strings.TrimSpace(evType)
		if evType == "" {
			return
		}
		if _, exists := eventSigs[evType]; exists {
			errMsg.Set(locales.PermDuplicateEvent(cx))
			return
		}
		defLevel := snap.StateDefault
		if !strings.HasPrefix(evType, "m.room.") || evType == event.EventMessage.Type || evType == event.EventEncrypted.Type || evType == event.EventReaction.Type || evType == event.EventSticker.Type {
			defLevel = snap.EventsDefault
		}
		if !snap.OwnIsCreator && defLevel > snap.OwnPowerLevel {
			defLevel = snap.OwnPowerLevel
		}
		eventSigs[evType] = core.NewSignal(cx, strconv.Itoa(defLevel))
		keys := append(slices.Clone(eventKeys.GetUntracked()), evType)
		slices.Sort(keys)
		eventKeys.Set(keys)
		newEventInput.Set("")
		bumpDraft()
	}

	addUserOverride := func(rawUID id.UserID, initialLevel int) {
		uid := id.UserID(strings.TrimSpace(string(rawUID)))
		if !strings.HasPrefix(string(uid), "@") || !strings.Contains(string(uid), ":") {
			errMsg.Set(locales.ErrInvalidUserID(cx))
			return
		}
		if snap.IsCreator(uid) {
			errMsg.Set(locales.PermCannotAddCreator(cx))
			return
		}
		if _, exists := userSigs[uid]; exists {
			errMsg.Set(locales.PermDuplicateUser(cx))
			return
		}
		if !snap.OwnIsCreator && initialLevel > snap.OwnPowerLevel {
			initialLevel = snap.OwnPowerLevel
		}
		userSigs[uid] = core.NewSignal(cx, strconv.Itoa(initialLevel))
		keys := append(slices.Clone(userKeys.GetUntracked()), uid)
		slices.Sort(keys)
		userKeys.Set(keys)
		newUserInput.Set("")
		bumpDraft()
	}

	// userOverrideRow renders a clickable member identity on the left (avatar + name + MXID)
	// and an independent trailing control on the right so clicking the input never opens the profile.
	userOverrideRow := func(cx *core.Scope, uid id.UserID, subtitle func() string, trailing core.Node) core.Node {
		member := core.NewMemo(cx, func() state.Member {
			m := state.Member{ColorIndex: state.ColorIndexFor(string(uid))}
			withMembersStore(a, func(st *state.Store) {
				for _, candidate := range st.Members[roomID] {
					if candidate.UserID == uid {
						m = candidate
						break
					}
				}
			})
			if m.DisplayName == "" {
				m.DisplayName = string(uid)
			}
			if m.Abbr == "" {
				m.Abbr = state.AbbrFor(m.DisplayName)
			}
			return m
		})
		return core.View{
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(uiPt(52)),
				Padding:        edgesXY(uiPt(10), uiPt(6)),
				Gap:            uiPt(8),
			},
			Children: []core.Node{
				core.View{
					OnPress: func(core.PressEvent) { a.openUserDetails(cx, uid, roomID) },
					Style: core.Style{
						FlexGrow:     1,
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(0),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          uiPt(10),
						Padding:      edgesXY(uiPt(4), uiPt(4)),
						CornerRadius: uiPt(8),
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: theme.ColorHover},
						Active:       &core.Style{Background: theme.ColorActive},
					},
					Children: []core.Node{
						a.adwAvatar(
							cx,
							func() id.ContentURIString { return member.Get().AvatarMXC },
							func() string { return member.Get().Abbr },
							func() int { return member.Get().ColorIndex },
							uiPt(30), uiPt(15), uiPt(12),
						),
						core.View{
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
							Children: []core.Node{
								core.Text{
									ContentFunc:   func() string { return member.Get().DisplayName },
									MaxLines:      1,
									EllipsizeMode: core.EllipsizeTail,
									Style:         core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: theme.ColorText},
								},
								core.Text{
									ContentFunc:   subtitle,
									MaxLines:      1,
									EllipsizeMode: core.EllipsizeTail,
									Style:         core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted},
								},
							},
						},
					},
				},
				trailing,
			},
		}
	}

	userRows := core.Group{}
	for i, uid := range snap.Creators {
		if i > 0 {
			userRows = append(userRows, a.adwHairline())
		}
		userRows = append(userRows, userOverrideRow(cx, uid, func() string { return string(uid) }, core.Text{
			ContentFunc: func() string { return locales.RoleCreator(cx) },
			Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted, FlexShrink: core.NoShrink},
		}))
	}
	overrideRow := func(cx *core.Scope, item func() id.UserID, index func() int) core.Node {
		uid := core.Untracked(cx, item)
		sig := userSigs[uid]
		if sig == nil {
			return nil
		}
		origVal, existed := snap.Users[uid]
		if !existed {
			origVal = snap.UsersDefault
		}
		editable := snap.CanEdit && !snap.IsCreator(uid) && (snap.OwnIsCreator || uid == snap.OwnUserID || origVal < snap.OwnPowerLevel)
		var onRemove func()
		if editable {
			onRemove = func() {
				delete(userSigs, uid)
				userKeys.Set(slices.DeleteFunc(slices.Clone(userKeys.GetUntracked()), func(x id.UserID) bool { return x == uid }))
				bumpDraft()
			}
		}
		subtitle := func() string {
			_ = draftRev.Get()
			v, err := strconv.Atoi(strings.TrimSpace(sig.Get()))
			if err == nil && v < effectiveSendThreshold() {
				return string(uid) + " · " + locales.RoleMuted(cx)
			}
			return string(uid)
		}
		editor := levelEditor(cx, sig, "perm-user-"+string(uid), editable, origVal, uid != snap.OwnUserID, onRemove)
		return core.Group{
			core.Show{
				When: func() bool { return index() > 0 || len(snap.Creators) > 0 },
				Then: func(*core.Scope) core.Node { return a.adwHairline() },
			},
			userOverrideRow(cx, uid, subtitle, editor),
		}
	}
	userRows = append(userRows, core.Each(userKeys.Get, func(uid id.UserID) id.UserID { return uid }, overrideRow))
	if snap.CanEdit {
		memberPicker := core.Dynamic(func(cx *core.Scope) core.Node {
			_ = userKeys.Get()
			var candidates []state.Member
			withMembersStore(a, func(st *state.Store) {
				for _, m := range st.Members[roomID] {
					if snap.IsCreator(m.UserID) {
						continue
					}
					if _, exists := userSigs[m.UserID]; exists {
						continue
					}
					if !snap.OwnIsCreator && m.UserID != snap.OwnUserID && m.PowerLevel >= snap.OwnPowerLevel {
						continue
					}
					candidates = append(candidates, m)
				}
			})
			memberItems := make([]core.Node, 0, len(candidates))
			for _, m := range candidates {
				memberItems = append(memberItems, a.adwContextMenuItemFunc(nil, func() string {
					if name := state.NameBesideUserID(m.DisplayName, m.UserID); name != "" && name != string(m.UserID) {
						return name + " (" + string(m.UserID) + ")"
					}
					return string(m.UserID)
				}, func() { addUserOverride(m.UserID, m.PowerLevel) }))
			}
			if len(memberItems) == 0 {
				return nil
			}
			return a.adwDropdownMenu(
				core.Style{FlexShrink: core.NoShrink},
				core.AlignEnd,
				func() string { return locales.PermPickMember(cx) },
				"perm-pick-member",
				a.adwIconButtonFunc(cx, lucide.UserPlus, func() string { return locales.PermPickMember(cx) }, nil, nil),
				memberItems...,
			)
		})
		add := func() { addUserOverride(id.UserID(newUserInput.GetUntracked()), snap.UsersDefault) }
		userRows = append(userRows,
			core.Show{
				When: func() bool { return len(snap.Creators) > 0 || len(userKeys.Get()) > 0 },
				Then: func(*core.Scope) core.Node { return a.adwHairline() },
			},
			a.adwEntryRowWithSuffixFunc(
				cx,
				func() string { return locales.PermAddUser(cx) },
				func() string { return locales.PermUserIDPlaceholder(cx) },
				newUserInput, false, add,
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
					Children: []core.Node{
						memberPicker,
						withTestID(a.adwCompactButton(cx, func() string { return locales.PermAdd(cx) }, adwButtonRegular, add), "perm-add-user-btn"),
					},
				},
			),
		)
	} else if len(snap.Creators) == 0 && len(snap.Users) == 0 {
		userRows = append(userRows, a.adwActionRowFunc(cx, func() string { return locales.PermNoUserOverrides(cx) }, nil, nil, nil))
	}

	sections := []core.Node{
		a.adwPreferencesGroupFunc(
			cx,
			func() string { return locales.PermGroupActions(cx) },
			nil,
			scalarRow(func() string { return locales.PlInvite(cx) }, inviteSig, "perm-invite", snap.Invite),
			scalarRow(func() string { return locales.PlKick(cx) }, kickSig, "perm-kick", snap.Kick),
			scalarRow(func() string { return locales.PlBan(cx) }, banSig, "perm-ban", snap.Ban),
			scalarRow(func() string { return locales.PlRedact(cx) }, redactSig, "perm-redact", snap.Redact),
			scalarRow(func() string { return locales.PlNotificationsRoom(cx) }, notifySig, "perm-notify-room", snap.NotifyRoom),
		),
		a.adwPreferencesGroupFunc(
			cx,
			func() string { return locales.PermGroupDefaults(cx) },
			nil,
			scalarRow(func() string { return locales.PlUsersDefault(cx) }, usersDefSig, "perm-users-default", snap.UsersDefault),
			scalarRow(func() string { return locales.PlEventsDefault(cx) }, eventsDefSig, "perm-events-default", snap.EventsDefault),
			scalarRow(func() string { return locales.PlStateDefault(cx) }, stateDefSig, "perm-state-default", snap.StateDefault),
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			keys := eventKeys.Get()
			var rows []core.Node
			for _, k := range keys {
				evType := k
				sig := eventSigs[evType]
				if sig == nil {
					continue
				}
				origVal, existed := snap.Events[evType]
				editable := snap.CanEdit && (!existed || snap.OwnIsCreator || origVal <= snap.OwnPowerLevel)
				var onRemove func()
				if editable {
					onRemove = func() {
						delete(eventSigs, evType)
						eventKeys.Set(slices.DeleteFunc(slices.Clone(eventKeys.GetUntracked()), func(x string) bool { return x == evType }))
						bumpDraft()
					}
				}
				rows = append(rows, a.adwActionRowFunc(
					cx,
					func() string {
						title, _ := formatEventOverrideLabel(locales.For(cx), evType)
						return title
					},
					func() string {
						_, sub := formatEventOverrideLabel(locales.For(cx), evType)
						return sub
					},
					levelEditor(cx, sig, "perm-event-"+evType, editable, origVal, false, onRemove),
					nil,
				))
			}
			if len(rows) == 0 && !snap.CanEdit {
				rows = append(rows, a.adwActionRowFunc(cx, func() string { return locales.PermNoEventOverrides(cx) }, nil, nil, nil))
			}
			if snap.CanEdit {
				var commonItems []dropdownItem
				for _, evType := range commonPowerLevelEventTypes {
					if _, exists := eventSigs[evType]; exists {
						continue
					}
					commonItems = append(commonItems, dropdownItem{
						label: func() string {
							title, _ := formatEventOverrideLabel(locales.For(cx), evType)
							return title
						},
						onSelect: func() { addEventType(evType) },
					})
				}
				var suffixChildren []core.Node
				if len(commonItems) > 0 {
					label := func() string { return locales.PermPickCommonEvent(cx) }
					suffixChildren = append(suffixChildren, a.dropdown(cx, dropdownMenu{
						testID: "perm-common-events", label: label, align: core.AlignEnd,
						style:   core.Style{FlexShrink: core.NoShrink},
						trigger: a.adwIconButtonFunc(cx, lucide.ListPlus, label, nil, nil),
						items:   commonItems,
					}))
				}
				suffixChildren = append(suffixChildren, withTestID(
					a.adwCompactButton(cx, func() string { return locales.PermAdd(cx) }, adwButtonRegular, func() {
						addEventType(newEventInput.GetUntracked())
					}),
					"perm-add-event-btn",
				))
				rows = append(rows, a.adwEntryRowWithSuffixFunc(
					cx,
					func() string { return locales.PermAddEvent(cx) },
					func() string { return locales.PermEventTypePlaceholder(cx) },
					newEventInput,
					false,
					func() { addEventType(newEventInput.GetUntracked()) },
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
						Children: suffixChildren,
					},
				))
			}
			return a.adwPreferencesGroupFunc(cx, func() string { return locales.PermGroupEvents(cx) }, nil, rows...)
		}),
		a.adwPreferencesGroupFunc(cx, func() string { return locales.PermGroupUsers(cx) }, nil, userRows),
	}

	var footer core.Node
	if snap.CanEdit {
		footer = core.View{
			Style: core.Style{
				FlexShrink:  core.NoShrink,
				Borders:     core.Edges{Top: 1},
				BorderColor: theme.ColorHairline,
				Padding:     core.Edges{Left: uiPt(16), Right: uiPt(16), Top: uiPt(10), Bottom: uiPt(12)},
				Gap:         uiPt(8),
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{MinHeight: core.Pt(uiPt(18)), JustifyContent: core.JustifyCenter},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								if msg := errMsg.Get(); msg != "" {
									return msg
								}
								if draftHasSelfDemote() {
									return locales.PermSelfDemoteWarn(cx)
								}
								return ""
							},
							MaxLines: 2,
							StyleFunc: func() core.Style {
								p := a.roles()
								c := p.Warning
								if errMsg.Get() != "" {
									c = p.Danger
								}
								return core.Style{FontSize: uiPt(12), LineHeight: uiPt(16), Color: c}
							},
						},
					},
				},
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyEnd,
						Gap:            uiPt(8),
					},
					Children: []core.Node{
						withTestID(
							a.adwCompactButtonDisabled(
								cx,
								func() string { return locales.PermDiscard(cx) },
								adwButtonRegular,
								func() bool { return saving.Get() || !isDirty() },
								func() { resetFromSnap(snap) },
							),
							"perm-discard-btn",
						),
						withTestID(
							a.adwCompactButtonBusy(
								cx,
								func() string { return locales.PermSave(cx) },
								adwButtonSuggested,
								func() bool { return saving.Get() || !isDirty() },
								saving.Get,
								saveDraft,
							),
							"perm-save-btn",
						),
					},
				},
			},
		}
	}

	return a.detailsSubpageWithFooter(cx, detailsPagePermissions, isSpace, sections, footer)
}

func sortedEventKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sortedUserKeys(m map[id.UserID]int) []id.UserID {
	keys := make([]id.UserID, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b id.UserID) int {
		if m[a] != m[b] {
			return cmp.Compare(m[b], m[a])
		}
		return cmp.Compare(a, b)
	})
	return keys
}
