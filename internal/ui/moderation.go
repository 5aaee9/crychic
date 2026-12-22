// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/identity"
	"crychic/internal/matrix/mxerr"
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
	if a.matrix == nil || roomID == "" || a.isReadOnlyRoom(roomID) {
		return matrix.RoomModerationCaps{}
	}
	_ = a.rev.Get()
	return a.matrix.GetRoomModerationCaps(context.Background(), roomID)
}

func (a *App) memberPowerLevel(roomID id.RoomID, userID id.UserID) int {
	if a.matrix == nil || roomID == "" || userID == "" {
		return 0
	}
	_ = a.rev.Get()
	return a.matrix.GetMemberPowerLevel(context.Background(), roomID, userID)
}

func (a *App) memberIsMuted(roomID id.RoomID, userID id.UserID) bool {
	if a.matrix == nil || roomID == "" || userID == "" {
		return false
	}
	_ = a.rev.Get()
	return a.matrix.IsMemberMuted(context.Background(), roomID, userID)
}

func (a *App) memberIsCreator(roomID id.RoomID, userID id.UserID) bool {
	if a.matrix == nil || roomID == "" || userID == "" {
		return false
	}
	_ = a.rev.Get()
	return a.matrix.IsRoomCreator(context.Background(), roomID, userID)
}

func (a *App) memberRoomMembership(roomID id.RoomID, userID id.UserID) event.Membership {
	if a.matrix == nil || roomID == "" || userID == "" {
		return ""
	}
	_ = a.rev.Get()
	return a.matrix.RoomMembership(roomID, userID)
}

func (a *App) openPowerLevelDialog(roomID id.RoomID, userID id.UserID, displayName string, currentLevel, initialLevel int, isSelf bool) {
	if roomID == "" || userID == "" || a.powerLevelTarget == nil {
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	a.powerLevelTarget.Set(&powerLevelEditTarget{
		RoomID:       roomID,
		UserID:       userID,
		DisplayName:  displayName,
		CurrentLevel: currentLevel,
		InitialLevel: initialLevel,
		IsSelf:       isSelf,
	})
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
	if roomID == "" || a.inviteRoomTarget == nil {
		return
	}
	a.inviteRoomTarget.Set(roomID)
}

func (a *App) openModerationConfirm(roomID id.RoomID, userID id.UserID, displayName, action string) {
	if roomID == "" || userID == "" || a.modActionTarget == nil {
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	a.modActionTarget.Set(&moderationTarget{
		RoomID:      roomID,
		UserID:      userID,
		DisplayName: displayName,
		Action:      action,
	})
}

func (a *App) openBannedMembersDialog(roomID id.RoomID) {
	if roomID == "" || a.bannedRoomTarget == nil {
		return
	}
	a.bannedRoomTarget.Set(roomID)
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

func (a *App) inviteUserDialog(cx *core.Scope) core.Node {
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
		_ = a.inviteRoomTarget.Get()
		cx.Untrack(resetLookup)
	})

	closePopup := func() {
		userInput.Set("")
		busy.Set(false)
		errMsg.Set("")
		resetLookup()
		a.inviteRoomTarget.Set("")
	}

	var submit func()
	submit = func() {
		rid := a.inviteRoomTarget.Get()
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

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.inviteRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string { return locales.ModInviteTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModInviteDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
						},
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
					a.inviteHistoryHint(a.inviteRoomTarget.Get, func() string { return locales.ModInviteHistoryShared(cx) }),
					core.Dynamic(func(cx *core.Scope) core.Node {
						p := lookupPreview.Get()
						if p == nil {
							return core.View{}
						}
						if p.userID != "" {
							matchedID := p.userID
							rid := a.inviteRoomTarget.Get()
							return core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          uiPt(8),
										Padding:      edgesXY(uiPt(12), uiPt(8)),
										CornerRadius: uiPt(10),
										Background:   a.roles().Fill,
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModInviteLookupMatched(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
										},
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
							StyleFunc: func() core.Style {
								return core.Style{
									Padding:      edgesXY(uiPt(12), uiPt(8)),
									CornerRadius: uiPt(10),
									Background:   a.roles().Fill,
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return locales.ModInviteLookupNotFound(cx) },
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
									},
								},
							},
						}
					}),
					core.Show{
						When: needsIdentityServer,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          uiPt(10),
										Padding:      edgesXY(uiPt(12), uiPt(8)),
										CornerRadius: uiPt(10),
										Background:   a.roles().Fill,
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModInviteNeedsIdentityServer(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: a.roles().TextMuted}
										},
									},
									withTestID(
										a.adwCompactButton(cx, func() string { return locales.ModInviteOpenPrivacy(cx) }, adwButtonRegular, func() {
											a.openIdentityServerSettings(cx)
										}),
										"invite-open-privacy",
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
	})
}

func (a *App) moderationConfirmDialog(cx *core.Scope) core.Node {
	reason := core.NewSignal(cx, "")
	redactEvents := core.NewSignal(cx, false)
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	canRedact := func(t *moderationTarget) bool {
		return t != nil && (a.matrix == nil || a.roomModerationCaps(t.RoomID).CanRedactMembers)
	}
	var lastTarget *moderationTarget

	cx.Effect(func() {
		t := a.modActionTarget.Get()
		if t != lastTarget || !canRedact(t) {
			lastTarget = t
			redactEvents.Set(false)
		}
	})

	closePopup := func() {
		reason.Set("")
		redactEvents.Set(false)
		busy.Set(false)
		errMsg.Set("")
		a.modActionTarget.Set(nil)
	}

	confirm := func() {
		target := a.modActionTarget.Get()
		if target == nil || busy.Get() {
			return
		}
		remove := a.kickUserFn
		if target.Action == "ban" {
			remove = a.banUserFn
		}
		if remove == nil {
			if a.matrix == nil {
				return
			}
			remove = a.matrix.KickUserWithOptions
			if target.Action == "ban" {
				remove = a.matrix.BanUserWithOptions
			}
		}
		busy.Set(true)
		errMsg.Set("")
		r := reason.Get()
		hideMessages := redactEvents.Get() && canRedact(target)
		go func() {
			err := remove(context.Background(), target.RoomID, target.UserID, r, hideMessages)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				label := locales.CmdFeedbackKicked(cx, target.DisplayName)
				if target.Action == "ban" {
					label = locales.CmdFeedbackBanned(cx, target.DisplayName)
				}
				closePopup()
				if a.userDetailsID != nil && a.userDetailsID.Get() == target.UserID {
					a.userDetailsID.Set("")
				}
				a.showToast(label)
			})
		}()
	}

	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID: func() id.UserID {
			if t := a.modActionTarget.Get(); t != nil {
				return t.UserID
			}
			return ""
		},
		RoomID: func() id.RoomID {
			if t := a.modActionTarget.Get(); t != nil {
				return t.RoomID
			}
			return ""
		},
		FallbackName: func() string {
			if t := a.modActionTarget.Get(); t != nil {
				return t.DisplayName
			}
			return ""
		},
		TestID: "moderation-user-pill",
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.modActionTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string {
			if t := a.modActionTarget.Get(); t != nil && t.Action == "ban" {
				return locales.ModBanMemberTitle(cx)
			}
			return locales.ModKickMemberTitle(cx)
		},
		Width: uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							t := a.modActionTarget.Get()
							if t == nil {
								return nil
							}
							msgs := locales.For(cx)
							template := msgs.ModKickConfirmDesc
							if t.Action == "ban" {
								template = msgs.ModBanConfirmDesc
							}
							return userWithIDSpans(msgs, template, t.UserID, t.DisplayName, targetPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModReasonPlaceholder(cx) }, reason, false, confirm),
					),
					core.Show{
						When: func() bool {
							return canRedact(a.modActionTarget.Get())
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx,
								a.adwSwitchRowFunc(
									cx,
									func() string { return locales.ModHideMessages(cx) },
									func() string { return locales.ModHideMessagesDesc(cx) },
									redactEvents.Get,
									busy.Get,
									func(on bool) { redactEvents.Set(on) },
								),
							)
						},
					},
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			a.adwCompactButtonBusy(cx, func() string {
				if t := a.modActionTarget.Get(); t != nil && t.Action == "ban" {
					return locales.ModBan(cx)
				}
				return locales.ModKick(cx)
			}, adwButtonDestructive, nil, busy.Get, confirm),
		},
	})
}

func (a *App) powerLevelDialog(cx *core.Scope) core.Node {
	levelInput := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	var lastTarget *powerLevelEditTarget

	cx.Effect(func() {
		t := a.powerLevelTarget.Get()
		if t != nil && t != lastTarget {
			lastTarget = t
			levelInput.Set(strconv.Itoa(t.InitialLevel))
			busy.Set(false)
			errMsg.Set("")
		} else if t == nil {
			lastTarget = nil
		}
	})

	closePopup := func() {
		levelInput.Set("")
		busy.Set(false)
		errMsg.Set("")
		a.powerLevelTarget.Set(nil)
	}

	parseLevel := func() (int, bool) {
		v, err := strconv.Atoi(strings.TrimSpace(levelInput.Get()))
		return v, err == nil
	}

	submit := func() {
		t := a.powerLevelTarget.Get()
		if t == nil || busy.Get() || a.matrix == nil {
			return
		}
		lvl, ok := parseLevel()
		if !ok {
			errMsg.Set(locales.ModPowerLevelInvalidInt(cx))
			return
		}
		busy.Set(true)
		errMsg.Set("")
		svc := a.matrix
		go func() {
			err := svc.SetMemberPowerLevel(context.Background(), t.RoomID, t.UserID, lvl)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				closePopup()
				a.showToast(locales.DetailsPowerLevelUpdated(cx, t.DisplayName, strconv.Itoa(lvl)))
				if a.userDetailsID != nil && a.userDetailsID.Get() == t.UserID && a.userDetailsData != nil {
					a.userDetailsData.Set(a.matrix.GetUserDetails(context.Background(), t.UserID, t.RoomID))
				}
			})
		}()
	}

	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID: func() id.UserID {
			if t := a.powerLevelTarget.Get(); t != nil {
				return t.UserID
			}
			return ""
		},
		RoomID: func() id.RoomID {
			if t := a.powerLevelTarget.Get(); t != nil {
				return t.RoomID
			}
			return ""
		},
		FallbackName: func() string {
			if t := a.powerLevelTarget.Get(); t != nil {
				return t.DisplayName
			}
			return ""
		},
		TestID: "powerlevel-user-pill",
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.powerLevelTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string { return locales.ModPowerLevelTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							t := a.powerLevelTarget.Get()
							if t == nil {
								return nil
							}
							msgs := locales.For(cx)
							return userWithIDSpans(msgs, msgs.ModPowerLevelDesc, t.UserID, t.DisplayName, targetPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
						},
					},
					core.Dynamic(func(cx *core.Scope) core.Node {
						t := a.powerLevelTarget.Get()
						if t == nil {
							return nil
						}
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
									errMsg.Set("")
								},
							})
						}
						if len(opts) == 0 {
							return nil
						}
						return a.adwToggleGroup(cx, opts...)
					}),
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.DetailsPowerLevelLabel(cx) }, func() string { return locales.DetailsPowerLevelPlaceholder(cx) }, levelInput, false, submit),
					),
					core.View{
						Style: core.Style{MinHeight: core.Pt(uiPt(36)), JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if msg := errMsg.Get(); msg != "" {
										return msg
									}
									t := a.powerLevelTarget.Get()
									if t == nil {
										return ""
									}
									v, ok := parseLevel()
									if !ok {
										return ""
									}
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
									if errMsg.Get() != "" {
										c = p.Danger
									}
									return core.Style{FontSize: uiPt(12.5), LineHeight: uiPt(18), Color: c}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			a.adwCompactButtonBusy(cx, func() string { return locales.ModPowerLevelApply(cx) }, adwButtonSuggested, nil, busy.Get, submit),
		},
	})
}

func (a *App) bannedMembersDialog(cx *core.Scope) core.Node {
	unbanning := core.NewSignal[id.UserID](cx, "")

	closePopup := func() {
		unbanning.Set("")
		a.bannedRoomTarget.Set("")
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.bannedRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc:        func() string { return locales.ModBannedUsersTitle(cx) },
		Width:            uiPt(420),
		Height:           uiPt(460),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = a.rev.Get()
						rid := a.bannedRoomTarget.Get()
						if rid == "" || a.matrix == nil {
							return core.View{}
						}
						banned := a.matrix.GetBannedMembers(context.Background(), rid)
						if len(banned) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter, Gap: uiPt(8)},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.ShieldCheck(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(28), Color: a.roles().TextSubtle}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ModNoBannedUsers(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextMuted}
										},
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
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
												},
											},
											core.Text{
												Content:  sub,
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
												},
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
	})
}
