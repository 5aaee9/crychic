// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"

	"crychic/internal/theme"
)

type moderationTarget struct {
	RoomID      id.RoomID
	UserID      id.UserID
	DisplayName string
	Action      string // "kick" or "ban"
}

type powerLevelEditTarget struct {
	RoomID       id.RoomID
	UserID       id.UserID
	DisplayName  string
	CurrentLevel int
	InitialLevel int
	IsSelf       bool
}

func (a *App) roomModerationCaps(roomID id.RoomID) matrix.RoomModerationCaps {
	a.observeRoomList()
	a.observeService()
	if a.matrix == nil || roomID == "" || a.isReadOnlyRoom(roomID) {
		return matrix.RoomModerationCaps{}
	}
	a.observeAccountState()
	return a.matrix.GetRoomModerationCaps(context.Background(), roomID)
}

func (a *App) memberPowerLevel(roomID id.RoomID, userID id.UserID) int {
	a.observeService()
	if a.matrix == nil || roomID == "" || userID == "" {
		return 0
	}
	return a.matrix.GetMemberPowerLevel(context.Background(), roomID, userID)
}

func (a *App) memberIsMuted(roomID id.RoomID, userID id.UserID) bool {
	a.observeService()
	if a.matrix == nil || roomID == "" || userID == "" {
		return false
	}
	a.observeRoomList()
	return a.matrix.IsMemberMuted(context.Background(), roomID, userID)
}

func (a *App) memberIsCreator(roomID id.RoomID, userID id.UserID) bool {
	a.observeService()
	if a.matrix == nil || roomID == "" || userID == "" {
		return false
	}
	return a.matrix.IsRoomCreator(context.Background(), roomID, userID)
}

func (a *App) memberRoomMembership(roomID id.RoomID, userID id.UserID) event.Membership {
	a.observeService()
	if a.matrix == nil || roomID == "" || userID == "" {
		return ""
	}
	a.observeMembers()
	return a.matrix.RoomMembership(roomID, userID)
}

func (a *App) openPowerLevelDialog(roomID id.RoomID, userID id.UserID, displayName string, currentLevel, initialLevel int, isSelf bool) {
	if roomID == "" || userID == "" {
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	presentActionPopup(a, "power-level", &powerLevelEditTarget{
		RoomID:       roomID,
		UserID:       userID,
		DisplayName:  displayName,
		CurrentLevel: currentLevel,
		InitialLevel: initialLevel,
		IsSelf:       isSelf,
	}, a.buildPowerLevelPopup)
}

func (a *App) muteOrUnmuteMember(cx *core.Scope, roomID id.RoomID, userID id.UserID, displayName string, mute bool, onDone func()) {
	if roomID == "" || userID == "" {
		if onDone != nil {
			onDone()
		}
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	errToast := locales.DetailsMuteFailed
	if !mute {
		errToast = locales.DetailsUnmuteFailed
	}
	started := a.runMatrixOp(cx, matrixOp{
		Finally: onDone,
		Work: func(ctx context.Context, svc *matrix.Service) error {
			if mute {
				return svc.MuteMember(ctx, roomID, userID)
			}
			return svc.UnmuteMember(ctx, roomID, userID)
		},
		ErrToast: errToast,
		OnOK: func() {
			if mute {
				a.showToast(locales.DetailsMutedToast(cx, displayName))
			} else {
				a.showToast(locales.DetailsUnmutedToast(cx, displayName))
			}
			a.refreshUserDetails(userID, roomID)
		},
	})
	if !started && onDone != nil {
		onDone()
	}
}

func (a *App) openInviteDialog(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	presentPopup(a, "invite-user", roomID, func(cx *core.Scope, currentRoom func() id.RoomID, dismiss func()) adwPopupSpec {
		return a.buildInviteUserPopup(cx, currentRoom, dismiss)
	})
}

func (a *App) openModerationConfirm(roomID id.RoomID, userID id.UserID, displayName, action string) {
	if roomID == "" || userID == "" {
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	presentActionPopup(a, "moderation-confirm", &moderationTarget{
		RoomID:      roomID,
		UserID:      userID,
		DisplayName: displayName,
		Action:      action,
	}, a.buildModerationConfirmPopup)
}

func (a *App) openBannedMembersDialog(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	presentPopup(a, "banned-members", roomID, func(cx *core.Scope, currentRoom func() id.RoomID, _ func()) adwPopupSpec {
		return a.buildBannedMembersPopup(cx, currentRoom)
	})
}

type inviteLookupPreview struct {
	userID id.UserID
	done   bool
}

func (a *App) buildInviteUserPopup(cx *core.Scope, currentRoom func() id.RoomID, dismiss func()) adwPopupSpec {
	userInput := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	lookupBusy := core.NewSignal(cx, false)
	lookupPreview := core.NewSignal(cx, inviteLookupPreview{})
	lookup := newScopedOp(cx)

	resetLookup := func() {
		lookup.Cancel()
		lookupBusy.Set(false)
		lookupPreview.Set(inviteLookupPreview{})
	}

	cx.Effect(func() {
		_ = userInput.Get()
		_ = a.identityServerConfig().BaseURL
		_ = currentRoom()
		cx.Untrack(resetLookup)
	})

	closePopup := func() {
		resetLookup()
		dismiss()
	}

	var submit func()
	submit = func() {
		rid := currentRoom()
		target := strings.TrimSpace(userInput.Get())
		svc, invite := a.matrix, a.inviteTargetFn
		if rid == "" || busy.GetUntracked() || (svc == nil && invite == nil) {
			return
		}
		if target == "" {
			errMsg.Set(locales.ModInviteEmptyErr(cx))
			return
		}
		locale := i18n.Language(cx)
		errMsg.Set("")
		runScopedOpResult(cx, scopedOpResultOptions[matrix.InviteHistoryNotice]{
			Busy:  busy,
			Guard: a.sameMatrix(svc),
			Work: func(ctx context.Context) (matrix.InviteHistoryNotice, error) {
				if invite != nil {
					return "", invite(ctx, rid, target, locale)
				}
				if svc == nil {
					return "", mxerr.ErrClientUnavailable
				}
				return svc.InviteTarget(ctx, rid, target, locale)
			},
			OnDone: func(notice matrix.InviteHistoryNotice, err error) {
				if err != nil {
					var termsErr *identity.IdentityTermsRequiredError
					if errors.As(err, &termsErr) {
						a.openIdentityTerms(termsErr, submit)
						return
					}
					if errors.Is(err, identity.ErrIdentityServerNotConfigured) {
						errMsg.Set(locales.ModInviteNeedsIdentityServer(cx))
						return
					}
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				closePopup()
				a.showToast(inviteFeedback(locales.For(cx), target, notice, locales.CmdFeedbackInvited(cx, target)))
			},
		})
	}

	var doLookup func()
	doLookup = func() {
		backend := a.identityDiscoveryBackend()
		addr, ok := identity.NormalizeEmailAddress(userInput.GetUntracked())
		if !ok || !a.hasIdentityServerConfigured() || backend == nil || lookupBusy.GetUntracked() {
			return
		}
		svc := a.matrix
		locale := i18n.Language(cx)
		lookupPreview.Set(inviteLookupPreview{})
		errMsg.Set("")
		startScopedOp(lookup, 0, func(ctx context.Context) (id.UserID, error) {
			return backend.LookupThreePID(ctx, identity.ThreePIDEmail, addr, locale)
		}, func(uid id.UserID, err error) {
			lookupBusy.Set(false)
			if a.matrix != svc {
				return
			}
			if err != nil {
				var termsErr *identity.IdentityTermsRequiredError
				if errors.As(err, &termsErr) {
					a.openIdentityTerms(termsErr, doLookup)
					return
				}
				errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
				return
			}
			lookupPreview.Set(inviteLookupPreview{userID: uid, done: true})
		})
		lookupBusy.Set(lookup.Active())
	}

	needsIdentityServer := func() bool {
		return identity.LooksLikeEmail(userInput.Get()) && !a.hasIdentityServerConfigured()
	}
	canLookupEmail := func() bool {
		return identity.LooksLikeEmail(userInput.Get()) && a.hasIdentityServerConfigured() && a.identityDiscoveryBackend() != nil
	}
	matchedID := func() id.UserID { return lookupPreview.Get().userID }

	return adwPopupSpec{
		TitleFunc: func() string { return locales.ModInviteTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModInviteDesc(cx) },
						Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted},
					},
					a.adwBoxedList(cx,
						withTestID(
							a.adwEntryRowWithSuffixFunc(
								cx,
								func() string { return locales.ModInviteTargetLabel(cx) },
								func() string { return "@alice:example.org" },
								userInput,
								false,
								submit,
								core.Show{
									When: canLookupEmail,
									Then: func(cx *core.Scope) core.Node {
										return withTestID(
											a.adwCompactButtonBusy(cx, func() string { return locales.ModInviteLookup(cx) }, adwButtonRegular, busy.Get, lookupBusy.Get, doLookup),
											"invite-lookup-btn",
										)
									},
								},
							),
							"invite-target-entry",
						),
					),
					a.inviteHistoryHint(currentRoom, func() string { return locales.ModInviteHistoryShared(cx) }),
					core.Show{
						When: func() bool { return matchedID() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(8),
									Padding:      edgesXY(uiPt(12), uiPt(8)),
									CornerRadius: uiPt(10),
									Background:   theme.ColorFill,
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModInviteLookupMatched(cx) },
										Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
									},
									a.adwUserPill(cx, adwUserPillOptions{
										UserID: matchedID,
										RoomID: currentRoom,
										TestID: "invite-lookup-pill",
									}),
								},
							}
						},
					},
					core.Show{
						When: func() bool {
							p := lookupPreview.Get()
							return p.done && p.userID == ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Padding:      edgesXY(uiPt(12), uiPt(8)),
									CornerRadius: uiPt(10),
									Background:   theme.ColorFill,
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModInviteLookupNotFound(cx) },
										Style:       core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
									},
								},
							}
						},
					},
					core.Show{
						When: needsIdentityServer,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(10),
									Padding:      edgesXY(uiPt(12), uiPt(8)),
									CornerRadius: uiPt(10),
									Background:   theme.ColorFill,
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModInviteNeedsIdentityServer(cx) },
										Style:       core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
									},
									withTestID(
										a.adwCompactButton(cx, func() string { return locales.ModInviteOpenAccount(cx) }, adwButtonRegular, func() {
											a.openIdentityServerSettings(cx)
										}),
										"invite-open-account",
									),
								},
							}
						},
					},
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			withTestID(
				a.adwCompactButtonBusy(cx, func() string { return locales.ModInviteButton(cx) }, adwButtonSuggested, nil, busy.Get, submit),
				"invite-submit",
			),
		},
	}
}

func (a *App) buildModerationConfirmPopup(ctl *actionPopupCtl[*moderationTarget]) actionPopupSpec {
	cx := ctl.Cx
	reason := core.NewLinkedSignal(cx, func() string { _ = ctl.Target(); return "" })
	redactEvents := core.NewLinkedSignal(cx, func() bool { _ = ctl.Target(); return false })
	canRedact := func(t *moderationTarget) bool {
		return a.matrix == nil || a.roomModerationCaps(t.RoomID).CanRedactMembers
	}
	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID:       func() id.UserID { return ctl.Target().UserID },
		RoomID:       func() id.RoomID { return ctl.Target().RoomID },
		FallbackName: func() string { return ctl.Target().DisplayName },
		TestID:       "moderation-user-pill",
	})

	return actionPopupSpec{
		Title: func() string {
			if ctl.Target().Action == "ban" {
				return locales.ModBanMemberTitle(cx)
			}
			return locales.ModKickMemberTitle(cx)
		},
		Padding:        core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)},
		Gap:            uiPt(12),
		AllowCloseBusy: true,
		Body: []core.Node{
			core.Text{
				SpansFunc: func() []core.Span {
					t, msgs := ctl.Target(), locales.For(cx)
					template := msgs.ModKickConfirmDesc
					if t.Action == "ban" {
						template = msgs.ModBanConfirmDesc
					}
					return userWithIDSpans(msgs, template, t.UserID, t.DisplayName, targetPill)
				},
				Style: core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: theme.ColorTextSecondary},
			},
			a.adwBoxedList(cx,
				a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModReasonPlaceholder(cx) }, reason, false, ctl.Submit),
			),
			core.Show{
				When: func() bool { return canRedact(ctl.Target()) },
				Then: func(cx *core.Scope) core.Node {
					return a.adwBoxedList(cx,
						a.adwSwitchRowFunc(
							cx,
							func() string { return locales.ModHideMessages(cx) },
							func() string { return locales.ModHideMessagesDesc(cx) },
							redactEvents.Get,
							ctl.Busy.Get,
							redactEvents.Set,
						),
					)
				},
			},
		},
		ConfirmLabel: func() string {
			if ctl.Target().Action == "ban" {
				return locales.ModBan(cx)
			}
			return locales.ModKick(cx)
		},
		ConfirmStyle: adwButtonDestructive,
		Prepare: func() (func(context.Context) error, func()) {
			target := ctl.Target()
			remove := a.kickUserFn
			if target.Action == "ban" {
				remove = a.banUserFn
			}
			if remove == nil {
				if a.matrix == nil {
					return nil, nil
				}
				remove = a.matrix.KickUserWithOptions
				if target.Action == "ban" {
					remove = a.matrix.BanUserWithOptions
				}
			}
			r, hideMessages := reason.Get(), redactEvents.Get() && canRedact(target)
			return func(ctx context.Context) error {
					return remove(ctx, target.RoomID, target.UserID, r, hideMessages)
				}, func() {
					label := locales.CmdFeedbackKicked(cx, target.DisplayName)
					if target.Action == "ban" {
						label = locales.CmdFeedbackBanned(cx, target.DisplayName)
					}
					if a.userDetailsID != nil && a.userDetailsID.Get() == target.UserID {
						a.userDetailsID.Set("")
					}
					a.showToast(label)
				}
		},
	}
}

func (a *App) buildPowerLevelPopup(ctl *actionPopupCtl[*powerLevelEditTarget]) actionPopupSpec {
	cx := ctl.Cx
	levelInput := core.NewLinkedSignal(cx, func() string { return strconv.Itoa(ctl.Target().InitialLevel) })
	parseLevel := func() (int, bool) {
		v, err := strconv.Atoi(strings.TrimSpace(levelInput.Get()))
		return v, err == nil
	}
	caps := core.NewMemo(cx, func() matrix.RoomModerationCaps {
		return a.roomModerationCaps(ctl.Target().RoomID)
	})
	presets := [...]struct {
		label      func(*core.Scope) string
		level      func() int
		othersOnly bool
	}{
		{locales.RoleMuted, func() int { return caps.Get().SendThreshold - 1 }, true},
		{locales.DetailsRoleMember, func() int { return 0 }, false},
		{locales.DetailsRoleModerator, func() int { return 50 }, false},
		{locales.DetailsRoleAdmin, func() int { return 100 }, false},
	}
	// The toggle group takes a fixed set of options. Only changes to their visibility need a new group.
	type presetSet [len(presets)]bool
	visiblePresets := func() []presetSet {
		c, self := caps.Get(), ctl.Target().IsSelf
		var visible presetSet
		for i, p := range presets {
			visible[i] = !(self && p.othersOnly) && (c.OwnIsCreator || p.level() <= c.OwnPowerLevel)
		}
		if visible == (presetSet{}) {
			return nil
		}
		return []presetSet{visible}
	}
	presetGroup := func(cx *core.Scope, item func() presetSet, _ func() int) core.Node {
		visible := core.Untracked(cx, item)
		opts := make([]adwToggleOption, 0, len(presets))
		for i, p := range presets {
			if !visible[i] {
				continue
			}
			opts = append(opts, adwToggleOption{
				LabelFunc: func() string { return p.label(cx) },
				Active: func() bool {
					v, ok := parseLevel()
					return ok && v == p.level()
				},
				OnPress: func() {
					levelInput.Set(strconv.Itoa(p.level()))
					ctl.ErrText.Set("")
				},
			})
		}
		return a.adwToggleGroup(cx, opts...)
	}
	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID:       func() id.UserID { return ctl.Target().UserID },
		RoomID:       func() id.RoomID { return ctl.Target().RoomID },
		FallbackName: func() string { return ctl.Target().DisplayName },
		TestID:       "powerlevel-user-pill",
	})

	return actionPopupSpec{
		Title:          func() string { return locales.ModPowerLevelTitle(cx) },
		Width:          uiPt(420),
		Padding:        core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)},
		Gap:            uiPt(12),
		OwnError:       true,
		AllowCloseBusy: true,
		Body: []core.Node{
			core.Text{
				SpansFunc: func() []core.Span {
					t, msgs := ctl.Target(), locales.For(cx)
					return userWithIDSpans(msgs, msgs.ModPowerLevelDesc, t.UserID, t.DisplayName, targetPill)
				},
				Style: core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: theme.ColorTextSecondary},
			},
			core.Each(visiblePresets, func(set presetSet) presetSet { return set }, presetGroup),
			a.adwBoxedList(cx,
				a.adwEntryRowFunc(cx, func() string { return locales.DetailsPowerLevelLabel(cx) }, func() string { return locales.DetailsPowerLevelPlaceholder(cx) }, levelInput, false, ctl.Submit),
			),
			core.View{
				Style: core.Style{MinHeight: core.Pt(uiPt(36)), JustifyContent: core.JustifyCenter},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							if msg := ctl.ErrText.Get(); msg != "" {
								return msg
							}
							v, ok := parseLevel()
							if !ok {
								return ""
							}
							t := ctl.Target()
							c := caps.Get()
							if c.OwnIsCreator {
								return ""
							}
							if t.IsSelf && v < t.CurrentLevel {
								return locales.ModPowerLevelSelfWarn(cx)
							}
							if !t.IsSelf && v == c.OwnPowerLevel {
								return locales.ModPowerLevelPeerWarn(cx, strconv.Itoa(c.OwnPowerLevel))
							}
							return ""
						},
						StyleFunc: func() core.Style {
							c := theme.ColorWarning
							if ctl.ErrText.Get() != "" {
								c = theme.ColorDanger
							}
							return core.Style{FontSize: uiPt(12.5), LineHeight: uiPt(18), Color: c}
						},
					},
				},
			},
		},
		ConfirmLabel: func() string { return locales.ModPowerLevelApply(cx) },
		ConfirmStyle: adwButtonSuggested,
		Prepare: func() (func(context.Context) error, func()) {
			t, svc := ctl.Target(), a.matrix
			if svc == nil {
				return nil, nil
			}
			lvl, ok := parseLevel()
			if !ok {
				ctl.ErrText.Set(locales.ModPowerLevelInvalidInt(cx))
				return nil, nil
			}
			return func(ctx context.Context) error {
					return svc.SetMemberPowerLevel(ctx, t.RoomID, t.UserID, lvl)
				}, func() {
					a.showToast(locales.DetailsPowerLevelUpdated(cx, t.DisplayName, strconv.Itoa(lvl)))
					a.refreshUserDetails(t.UserID, t.RoomID)
				}
		},
	}
}

func (a *App) buildBannedMembersPopup(cx *core.Scope, currentRoom func() id.RoomID) adwPopupSpec {
	unbanning := core.NewSignal[id.UserID](cx, "")
	unban := func(rid id.RoomID, member matrix.BannedMember) {
		if unbanning.GetUntracked() != "" {
			return
		}
		started := a.runMatrixOp(cx, matrixOp{
			Finally: func() { unbanning.Set("") },
			Work: func(ctx context.Context, svc *matrix.Service) error {
				return svc.UnbanUser(ctx, rid, member.UserID)
			},
			ErrToast: locales.ModUnbanFailed,
			OnOK: func() {
				a.showToast(locales.CmdFeedbackUnbanned(cx, member.DisplayName))
				a.NotifyStateChanged()
			},
		})
		if started {
			unbanning.Set(member.UserID)
		}
	}
	// GetBannedMembers reads all membership events. Ignore updates to other rooms.
	membersRev := core.NewMemo(cx, func() uint64 {
		rid := currentRoom()
		return readMembers(a, func(st *state.Store) uint64 { return st.MembersRev[rid] })
	})
	banned := core.NewMemoFunc(cx, func() []matrix.BannedMember {
		a.observeService()
		rid := currentRoom()
		if rid == "" || a.matrix == nil {
			return nil
		}
		_ = membersRev.Get()
		return a.matrix.GetBannedMembers(context.Background(), rid)
	}, slices.Equal)
	row := func(cx *core.Scope, member func() matrix.BannedMember, index func() int) core.Node {
		subtitle := func() string {
			m := member()
			if m.Reason == "" {
				return string(m.UserID)
			}
			return fmt.Sprintf("%s  |  %s", m.UserID, m.Reason)
		}
		return core.Group{
			core.Show{
				When: func() bool { return index() > 0 },
				Then: func(*core.Scope) core.Node { return a.adwHairline() },
			},
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(10),
					Padding:    edgesXY(uiPt(14), uiPt(10)),
				},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return member().AvatarMXC },
						func() string { return member().Abbr },
						func() int { return member().ColorIndex },
						uiPt(34), uiPt(999), uiPt(13),
					),
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return member().DisplayName },
								MaxLines:    1,
								Style:       core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: theme.ColorText},
							},
							core.Text{
								ContentFunc: subtitle,
								MaxLines:    1,
								Style:       core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted},
							},
						},
					},
					a.adwCompactButtonBusy(cx, func() string { return locales.ModUnban(cx) }, adwButtonRegular, nil, func() bool { return unbanning.Get() == member().UserID }, func() {
						unban(currentRoom(), member())
					}),
				},
			},
		}
	}

	return adwPopupSpec{
		TitleFunc:        func() string { return locales.ModBannedUsersTitle(cx) },
		Width:            uiPt(420),
		Height:           uiPt(460),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool {
							a.observeService()
							return currentRoom() != "" && a.matrix != nil && len(banned.Get()) == 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter, Gap: uiPt(8)},
								Children: []core.Node{
									core.Icon{
										SVG:   lucide.ShieldCheck(),
										Style: core.Style{FontSize: uiPt(28), Color: theme.ColorTextSubtle},
									},
									core.Text{
										ContentFunc: func() string { return locales.ModNoBannedUsers(cx) },
										Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorTextMuted},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return len(banned.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							rows := core.Each(banned.Get, func(m matrix.BannedMember) id.UserID { return m.UserID }, row)
							return core.View{
								Style:    core.Style{Padding: core.All(uiPt(16))},
								Children: []core.Node{a.adwBoxedList(cx, rows)},
							}
						},
					},
				},
			},
		},
	}
}
