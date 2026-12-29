// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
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
	if a.matrix == nil || roomID == "" || userID == "" {
		if onDone != nil {
			onDone()
		}
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	svc := a.matrix
	go func() {
		var err error
		if mute {
			err = svc.MuteMember(context.Background(), roomID, userID)
		} else {
			err = svc.UnmuteMember(context.Background(), roomID, userID)
		}
		cx.Post(func() {
			if onDone != nil {
				onDone()
			}
			if err != nil {
				formatted := formatMatrixError(locales.For(cx), err)
				if mute {
					a.showErrorToast(err, locales.DetailsMuteFailed(cx, formatted))
				} else {
					a.showErrorToast(err, locales.DetailsUnmuteFailed(cx, formatted))
				}
				return
			}
			if mute {
				a.showToast(locales.DetailsMutedToast(cx, displayName))
			} else {
				a.showToast(locales.DetailsUnmutedToast(cx, displayName))
			}
			if a.userDetailsID != nil && a.userDetailsID.Get() == userID && a.userDetailsData != nil {
				a.userDetailsData.Set(a.matrix.GetUserDetails(context.Background(), userID, roomID))
			}
		})
	}()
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

func (a *App) inviteTarget(ctx context.Context, svc *matrix.Service, roomID id.RoomID, target, locale string) (matrix.InviteHistoryNotice, error) {
	if a.inviteTargetFn != nil {
		return "", a.inviteTargetFn(ctx, roomID, target, locale)
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	return svc.InviteTarget(ctx, roomID, target, locale)
}

type inviteLookupPreview struct {
	email     string
	serverURL string
	userID    id.UserID
}

func (a *App) buildInviteUserPopup(cx *core.Scope, currentRoom func() id.RoomID, dismiss func()) adwPopupSpec {
	userInput := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	lookupBusy := core.NewSignal(cx, false)
	lookupPreview := core.NewSignal[*inviteLookupPreview](cx, nil)
	var lookupSeq uint64

	resetLookup := func() {
		lookupSeq++
		lookupBusy.Set(false)
		lookupPreview.Set(nil)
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
		if rid == "" || busy.Get() || (a.matrix == nil && a.inviteTargetFn == nil) {
			return
		}
		if target == "" {
			errMsg.Set(locales.ModInviteEmptyErr(cx))
			return
		}
		locale := i18n.Language(cx)
		busy.Set(true)
		errMsg.Set("")
		svc := a.matrix
		go func() {
			notice, err := a.inviteTarget(context.Background(), svc, rid, target, locale)
			cx.Post(func() {
				busy.Set(false)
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
			})
		}()
	}

	var doLookup func()
	doLookup = func() {
		backend := a.identityDiscoveryBackend()
		addr, ok := identity.NormalizeEmailAddress(userInput.GetUntracked())
		serverURL := a.identityServerConfig().BaseURL
		if !ok || !a.hasIdentityServerConfigured() || backend == nil || lookupBusy.GetUntracked() {
			return
		}
		lookupSeq++
		seq := lookupSeq
		locale := i18n.Language(cx)
		lookupBusy.Set(true)
		lookupPreview.Set(nil)
		errMsg.Set("")
		go func() {
			uid, err := backend.LookupThreePID(context.Background(), identity.ThreePIDEmail, addr, locale)
			cx.Post(func() {
				if seq != lookupSeq {
					return
				}
				lookupBusy.Set(false)
				if err != nil {
					var termsErr *identity.IdentityTermsRequiredError
					if errors.As(err, &termsErr) {
						a.openIdentityTerms(termsErr, doLookup)
						return
					}
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				lookupPreview.Set(&inviteLookupPreview{email: addr, serverURL: serverURL, userID: uid})
			})
		}()
	}

	needsIdentityServer := func() bool {
		return identity.LooksLikeEmail(userInput.Get()) && !a.hasIdentityServerConfigured()
	}
	canLookupEmail := func() bool {
		return identity.LooksLikeEmail(userInput.Get()) && a.hasIdentityServerConfigured() && a.identityDiscoveryBackend() != nil
	}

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
					core.Dynamic(func(cx *core.Scope) core.Node {
						p := lookupPreview.Get()
						if p == nil {
							return core.View{}
						}
						if p.userID != "" {
							matchedID := p.userID
							rid := currentRoom()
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
										UserID: func() id.UserID { return matchedID },
										RoomID: func() id.RoomID { return rid },
										TestID: "invite-lookup-pill",
									}),
								},
							}
						}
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
					}),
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
	reason := core.NewSignal(cx, "")
	redactEvents := core.NewSignal(cx, false)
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
	initTarget := core.Untracked(cx, ctl.Target)
	levelInput := core.NewSignal(cx, strconv.Itoa(initTarget.InitialLevel))
	parseLevel := func() (int, bool) {
		v, err := strconv.Atoi(strings.TrimSpace(levelInput.Get()))
		return v, err == nil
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
			core.Dynamic(func(cx *core.Scope) core.Node {
				t := ctl.Target()
				caps := a.roomModerationCaps(t.RoomID)
				type preset struct {
					label func(*core.Scope) string
					level int
				}
				var presets []preset
				if !t.IsSelf {
					presets = append(presets, preset{label: locales.RoleMuted, level: caps.SendThreshold - 1})
				}
				presets = append(presets,
					preset{label: locales.DetailsRoleMember, level: 0},
					preset{label: locales.DetailsRoleModerator, level: 50},
					preset{label: locales.DetailsRoleAdmin, level: 100},
				)
				opts := make([]adwToggleOption, 0, len(presets))
				for _, pr := range presets {
					p := pr
					if !caps.OwnIsCreator && p.level > caps.OwnPowerLevel {
						continue
					}
					opts = append(opts, adwToggleOption{
						LabelFunc: func() string { return p.label(cx) },
						Active: func() bool {
							v, ok := parseLevel()
							return ok && v == p.level
						},
						OnPress: func() {
							levelInput.Set(strconv.Itoa(p.level))
							ctl.ErrText.Set("")
						},
					})
				}
				if len(opts) == 0 {
					return nil
				}
				return a.adwToggleGroup(cx, opts...)
			}),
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
							caps := a.roomModerationCaps(t.RoomID)
							if caps.OwnIsCreator {
								return ""
							}
							if t.IsSelf && v < t.CurrentLevel {
								return locales.ModPowerLevelSelfWarn(cx)
							}
							if !t.IsSelf && v == caps.OwnPowerLevel {
								return locales.ModPowerLevelPeerWarn(cx, strconv.Itoa(caps.OwnPowerLevel))
							}
							return ""
						},
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.Warning
							if ctl.ErrText.Get() != "" {
								c = p.Danger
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
					if a.userDetailsID != nil && a.userDetailsID.Get() == t.UserID && a.userDetailsData != nil {
						a.userDetailsData.Set(a.matrix.GetUserDetails(context.Background(), t.UserID, t.RoomID))
					}
				}
		},
	}
}

func (a *App) buildBannedMembersPopup(cx *core.Scope, currentRoom func() id.RoomID) adwPopupSpec {
	unbanning := core.NewSignal[id.UserID](cx, "")

	return adwPopupSpec{
		TitleFunc:        func() string { return locales.ModBannedUsersTitle(cx) },
		Width:            uiPt(420),
		Height:           uiPt(460),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						a.observeService()
						rid := currentRoom()
						if rid == "" || a.matrix == nil {
							return core.View{}
						}
						banned := a.matrix.GetBannedMembers(context.Background(), rid)
						if len(banned) == 0 {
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
						}

						rows := make([]core.Node, 0, len(banned))
						for _, b := range banned {
							member := b
							sub := string(member.UserID)
							if member.Reason != "" {
								sub = fmt.Sprintf("%s  |  %s", member.UserID, member.Reason)
							}
							rows = append(rows, core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(10),
									Padding:    edgesXY(uiPt(14), uiPt(10)),
								},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return member.AvatarMXC },
										func() string { return member.Abbr },
										func() int { return member.ColorIndex },
										uiPt(34), uiPt(999), uiPt(13),
									),
									core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
										Children: []core.Node{
											core.Text{
												Content:  member.DisplayName,
												MaxLines: 1,
												Style:    core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: theme.ColorText},
											},
											core.Text{
												Content:  sub,
												MaxLines: 1,
												Style:    core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted},
											},
										},
									},
									a.adwCompactButtonBusy(cx, func() string { return locales.ModUnban(cx) }, adwButtonRegular, nil, func() bool { return unbanning.Get() == member.UserID }, func() {
										if unbanning.Get() != "" || a.matrix == nil {
											return
										}
										unbanning.Set(member.UserID)
										svc := a.matrix
										go func() {
											err := svc.UnbanUser(context.Background(), rid, member.UserID)
											cx.Post(func() {
												unbanning.Set("")
												if err != nil {
													a.showErrorToast(err, locales.ModUnbanFailed(cx, formatMatrixError(locales.For(cx), err)))
													return
												}
												a.showToast(locales.CmdFeedbackUnbanned(cx, member.DisplayName))
												a.NotifyStateChanged()
											})
										}()
									}),
								},
							})
						}

						return core.View{
							Style:    core.Style{Padding: core.All(uiPt(16))},
							Children: []core.Node{a.adwBoxedList(cx, rows...)},
						}
					}),
				},
			},
		},
	}
}
