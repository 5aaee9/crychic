// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// ownHomeserver returns the signed-in account's homeserver name, or "".
func (a *App) ownHomeserver() string {
	if a.store == nil {
		return ""
	}
	var server string
	a.store.WithRLock(func(st *state.Store) {
		server = st.Account.UserID.Homeserver()
	})
	return server
}

// buildRoomAlias resolves a localpart (or pasted alias) against ownServer.
func buildRoomAlias(raw, ownServer string) id.RoomAlias {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if ownServer == "" {
		return id.RoomAlias(s)
	}
	s = strings.TrimPrefix(s, "#")
	suffix := ":" + ownServer
	s = strings.TrimSuffix(s, suffix)
	if s == "" {
		return ""
	}
	if strings.Contains(s, ":") {
		return id.RoomAlias("#" + s)
	}
	return id.RoomAlias("#" + s + suffix)
}

// roomSettingsSections holds power-level gated interactive settings widgets
// placed on the Room/Space Details pages.
type roomSettingsSections struct {
	caps            matrix.RoomSettingsCaps
	editRows        []core.Node
	joinRuleRow     core.Node
	guestAccessRow  core.Node
	directoryRow    core.Node
	aliasAddRow     core.Node
	setPrimaryAlias func(id.RoomAlias)
	removeAlias     func(id.RoomAlias)
	upgradeButton   core.Node
}

type roomSettingsTestHooks struct {
	caps               func(id.RoomID) matrix.RoomSettingsCaps
	setRoomName        func(ctx context.Context, roomID id.RoomID, name string) error
	setRoomTopic       func(ctx context.Context, roomID id.RoomID, topic string) error
	getPowerLevels     func(id.RoomID) matrix.RoomPowerLevelsSnapshot
	updatePowerLevels  func(ctx context.Context, roomID id.RoomID, patch matrix.RoomPowerLevelsPatch) error
	setPolicyServer    func(ctx context.Context, roomID id.RoomID, server string) (matrix.RoomPolicyServer, error)
	unsetPolicyServer  func(ctx context.Context, roomID id.RoomID) error
	getGuestAccess     func(id.RoomID) event.GuestAccess
	setGuestAccess     func(ctx context.Context, roomID id.RoomID, access event.GuestAccess) error
	upgradeRoomVersion func(ctx context.Context, roomID id.RoomID, target id.RoomVersion) (id.RoomID, error)
}

type roomUpgradeRequest struct {
	roomID        id.RoomID
	isSpace       bool
	targetVersion id.RoomVersion
}

func (a *App) buildRoomSettingsSections(
	cx *core.Scope,
	d *matrix.RoomDetails,
	privateChat bool,
	refreshDetails func(),
) roomSettingsSections {
	if d == nil || (a.matrix == nil && a.roomSettingsHooks == nil) {
		return roomSettingsSections{}
	}
	rid := d.ID
	var caps matrix.RoomSettingsCaps
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.caps != nil {
		caps = a.roomSettingsHooks.caps(rid)
	} else if a.matrix != nil {
		caps = a.matrix.GetRoomSettingsCaps(context.Background(), rid)
	}
	if privateChat {
		// One-to-one DMs derive their identity from the peer's profile;
		// editing shared room identity would override it for both sides.
		caps.CanEditAvatar = false
		caps.CanEditName = false
		caps.CanEditTopic = false
	}
	if !caps.CanEditAny() {
		return roomSettingsSections{caps: caps}
	}
	res := roomSettingsSections{caps: caps}

	isSpace := d.IsSpace

	nameInput := core.NewSignal(cx, d.Name)
	savedName := core.NewSignal(cx, d.Name)
	savingName := core.NewSignal(cx, false)
	topicInput := core.NewSignal(cx, d.Topic)
	savedTopic := core.NewSignal(cx, d.Topic)
	savingTopic := core.NewSignal(cx, false)
	hasAvatar := core.NewSignal(cx, d.AvatarMXC != "")
	uploadingAvatar := core.NewSignal(cx, false)
	hasBanner := core.NewSignal(cx, d.BannerMXC != "")
	uploadingBanner := core.NewSignal(cx, false)

	initialJoinRule := event.JoinRuleInvite
	if a.matrix != nil {
		initialJoinRule = a.matrix.GetRoomJoinRuleRaw(context.Background(), rid)
	} else if d.JoinRule != "" {
		initialJoinRule = d.JoinRule
	}
	joinRule := core.NewSignal(cx, initialJoinRule)
	savingRule := core.NewSignal(cx, false)

	initialGuestAccess := event.GuestAccessForbidden
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.getGuestAccess != nil {
		if ga := a.roomSettingsHooks.getGuestAccess(rid); ga != "" {
			initialGuestAccess = ga
		}
	} else if a.matrix != nil {
		if ga := a.matrix.GetRoomGuestAccess(context.Background(), rid); ga != "" {
			initialGuestAccess = ga
		}
	} else if d.GuestAccess != "" {
		initialGuestAccess = d.GuestAccess
	}
	guestAccess := core.NewSignal(cx, initialGuestAccess)
	savingGuestAccess := core.NewSignal(cx, false)

	dirLoaded := core.NewSignal(cx, false)
	dirPublic := core.NewSignal(cx, false)
	savingDir := core.NewSignal(cx, false)

	aliasInput := core.NewSignal(cx, "")
	aliasBusy := core.NewSignal(cx, false)

	if caps.CanEditVisibility && a.matrix != nil {
		svc := a.matrix
		go func() {
			pub, err := svc.GetRoomDirectoryVisibility(context.Background(), rid)
			cx.Post(func() {
				dirLoaded.Set(true)
				if err == nil {
					dirPublic.Set(pub)
				}
			})
		}()
	}

	hasNameChanges := func() bool {
		newName := strings.TrimSpace(nameInput.Get())
		return caps.CanEditName && newName != "" && newName != savedName.Get()
	}

	saveName := func() {
		if savingName.Get() || !hasNameChanges() {
			return
		}
		var setNameFn func(context.Context, id.RoomID, string) error
		if a.roomSettingsHooks != nil && a.roomSettingsHooks.setRoomName != nil {
			setNameFn = a.roomSettingsHooks.setRoomName
		} else if a.matrix != nil {
			setNameFn = a.matrix.SetRoomName
		}
		if setNameFn == nil {
			return
		}
		newName := strings.TrimSpace(nameInput.Get())
		savingName.Set(true)
		go func() {
			err := setNameFn(context.Background(), rid, newName)
			cx.Post(func() {
				savingName.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomSettingsSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(newName)
				nameInput.Set(newName)
				d.Name = newName
				a.showToast(locales.RoomSettingsSaved(cx))
			})
		}()
	}

	hasTopicChanges := func() bool {
		return caps.CanEditTopic && strings.TrimSpace(topicInput.Get()) != strings.TrimSpace(savedTopic.Get())
	}

	saveTopicValue := func(raw string) {
		if savingTopic.Get() || !caps.CanEditTopic {
			return
		}
		newTopic := strings.TrimSpace(raw)
		if newTopic == strings.TrimSpace(savedTopic.Get()) {
			topicInput.Set(newTopic)
			return
		}
		var setTopicFn func(context.Context, id.RoomID, string) error
		if a.roomSettingsHooks != nil && a.roomSettingsHooks.setRoomTopic != nil {
			setTopicFn = a.roomSettingsHooks.setRoomTopic
		} else if a.matrix != nil {
			setTopicFn = a.matrix.SetRoomTopic
		}
		if setTopicFn == nil {
			return
		}
		savingTopic.Set(true)
		go func() {
			err := setTopicFn(context.Background(), rid, newTopic)
			cx.Post(func() {
				savingTopic.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomSettingsSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				preview := matrix.RoomTopicFromInput(newTopic)
				savedTopic.Set(newTopic)
				topicInput.Set(newTopic)
				d.Topic = preview.Plain
				d.TopicHTML = preview.HTML
				a.showToast(locales.RoomSettingsSaved(cx))
			})
		}()
	}

	saveTopic := func() { saveTopicValue(topicInput.Get()) }
	clearTopic := func() { saveTopicValue("") }

	pickAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		pickerTitle := locales.RoomSettingsChooseRoomAvatar(cx)
		if isSpace {
			pickerTitle = locales.RoomSettingsChooseSpaceAvatar(cx)
		}
		pickImageFiles(cx, pickerTitle, locales.RoomSettingsSelect(cx), func(files []core.File, err error) {
			if err != nil {
				a.showErrorToast(err, locales.RoomSettingsAvatarUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if len(files) == 0 || files[0].Path == "" {
				return
			}
			f := files[0]
			uploadingAvatar.Set(true)
			svc := a.matrix
			go func() {
				defer removePickedFile(f)
				uErr := svc.SetRoomAvatar(context.Background(), rid, f.Path, f.Name, f.MIME)
				cx.Post(func() {
					uploadingAvatar.Set(false)
					if uErr != nil {
						a.showErrorToast(uErr, locales.RoomSettingsAvatarUpdateFailed(cx, formatMatrixError(locales.For(cx), uErr)))
						return
					}
					hasAvatar.Set(true)
					a.showToast(locales.RoomSettingsAvatarUpdated(cx))
				})
			}()
		})
	}

	clearAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		uploadingAvatar.Set(true)
		svc := a.matrix
		go func() {
			err := svc.ClearRoomAvatar(context.Background(), rid)
			cx.Post(func() {
				uploadingAvatar.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomSettingsAvatarRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hasAvatar.Set(false)
				d.AvatarMXC = ""
				a.showToast(locales.RoomSettingsAvatarRemoved(cx))
			})
		}()
	}

	pickBanner := func() {
		if uploadingBanner.Get() || a.matrix == nil {
			return
		}
		pickerTitle := locales.RoomSettingsChooseRoomBanner(cx)
		if isSpace {
			pickerTitle = locales.RoomSettingsChooseSpaceBanner(cx)
		}
		pickImageFiles(cx, pickerTitle, locales.RoomSettingsSelect(cx), func(files []core.File, err error) {
			if err != nil {
				a.showErrorToast(err, locales.RoomSettingsBannerUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if len(files) == 0 || files[0].Path == "" {
				return
			}
			f := files[0]
			uploadingBanner.Set(true)
			svc := a.matrix
			go func() {
				defer removePickedFile(f)
				mxc, uErr := svc.SetRoomBanner(context.Background(), rid, f.Path, f.Name, f.MIME)
				cx.Post(func() {
					uploadingBanner.Set(false)
					if uErr != nil {
						a.showErrorToast(uErr, locales.RoomSettingsBannerUpdateFailed(cx, formatMatrixError(locales.For(cx), uErr)))
						return
					}
					hasBanner.Set(true)
					d.BannerMXC = mxc
					refreshDetails()
					a.showToast(locales.RoomSettingsBannerUpdated(cx))
				})
			}()
		})
	}

	clearBanner := func() {
		if uploadingBanner.Get() || a.matrix == nil {
			return
		}
		uploadingBanner.Set(true)
		svc := a.matrix
		go func() {
			err := svc.ClearRoomBanner(context.Background(), rid)
			cx.Post(func() {
				uploadingBanner.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomSettingsBannerRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hasBanner.Set(false)
				d.BannerMXC = ""
				refreshDetails()
				a.showToast(locales.RoomSettingsBannerRemoved(cx))
			})
		}()
	}

	// 1. Avatar, name, and topic; each row saves in place.
	if caps.CanEditAvatar {
		res.editRows = append(res.editRows, a.adwActionRowFunc(
			cx,
			func() string { return locales.SettingsAvatar(cx) },
			func() string { return locales.RoomSettingsAvatarSubtitle(cx) },
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: hasAvatar.Get,
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsRemoveAvatar(cx) }, nil, clearAvatar)
						},
					},
					core.Show{
						When: uploadingAvatar.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Width:          core.Pt(uiPt(32)),
									Height:         core.Pt(uiPt(32)),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								Children: []core.Node{
									nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Upload, func() string { return locales.SettingsChangeAvatar(cx) }, nil, pickAvatar)
						},
					},
				},
			},
			nil,
		))
	}
	if caps.CanEditBanner {
		res.editRows = append(res.editRows, a.adwActionRowFunc(
			cx,
			func() string { return locales.SettingsBanner(cx) },
			func() string { return locales.RoomSettingsBannerSubtitle(cx) },
			a.bannerRowControls(cx, hasBanner.Get, uploadingBanner.Get, pickBanner, clearBanner),
			nil,
		))
	}
	if caps.CanEditName {
		res.editRows = append(res.editRows, a.adwEntryRowWithSuffixFunc(
			cx,
			func() string { return locales.RoomSettingsNameLabel(cx) },
			func() string {
				if isSpace {
					return locales.RoomSettingsSpaceNamePlaceholder(cx)
				}
				return locales.RoomSettingsRoomNamePlaceholder(cx)
			},
			nameInput, false, saveName,
			a.adwEntrySaveSuffix("room-settings-save-name", hasNameChanges, savingName.Get, saveName),
		))
	}
	if caps.CanEditTopic {
		topicHandle := newRichEditorHandle()
		res.editRows = append(res.editRows, core.View{
			NoFocus: true,
			OnPress: func(core.PressEvent) { topicHandle.Focus() },
			StyleFunc: func() core.Style {
				return core.Style{
					Padding: core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(8), Bottom: uiPt(8)},
					Gap:     uiPt(4),
					Hover:   &core.Style{Background: a.roles().Hover},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.RoomSettingsTopicLabel(cx) },
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(11.5),
							FontWeight: core.FontWeightMedium,
							Color:      a.roles().TextMuted,
						}
					},
				},
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(8),
					},
					Children: []core.Node{
						a.compactRichEditor(cx, compactRichEditorOptions{
							TestID:   "room-settings-topic-input",
							Handle:   topicHandle,
							RoomID:   func() id.RoomID { return d.ID },
							Value:    topicInput.Get,
							OnChange: topicInput.Set,
							PlaceholderFunc: func() string {
								if isSpace {
									return locales.RoomSettingsSpaceTopicPlaceholder(cx)
								}
								return locales.RoomSettingsRoomTopicPlaceholder(cx)
							},
						}),
						core.Show{
							When: savingTopic.Get,
							Then: func(cx *core.Scope) core.Node {
								return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }})
							},
							Else: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
									Children: []core.Node{
										core.Show{
											When: hasTopicChanges,
											Then: func(cx *core.Scope) core.Node {
												return withTestID(
													a.adwIconButtonFunc(
														cx,
														lucide.Check,
														func() string { return locales.DetailsSaveChanges(cx) },
														nil,
														saveTopic,
													),
													"room-settings-save-topic",
												)
											},
										},
										core.Show{
											When: func() bool { return strings.TrimSpace(savedTopic.Get()) != "" },
											Then: func(cx *core.Scope) core.Node {
												return withTestID(
													a.adwIconButtonFunc(
														cx,
														lucide.X,
														func() string { return locales.CommonClear(cx) },
														nil,
														clearTopic,
													),
													"room-settings-clear-topic",
												)
											},
										},
									},
								}
							},
						},
					},
				},
			},
		})
	}
	// 2. Editable Who Can Join segmented exclusive toggle group (replaces read-only Who Can Join)
	if caps.CanEditJoinRule {
		type ruleChoice struct {
			label func(*core.Scope) string
			rule  event.JoinRule
		}
		choices := []ruleChoice{
			{label: locales.RoomSettingsJoinInvite, rule: event.JoinRuleInvite},
			{label: locales.RoomSettingsJoinKnock, rule: event.JoinRuleKnock},
			{label: locales.RoomSettingsJoinPublic, rule: event.JoinRulePublic},
			{label: locales.RoomSettingsJoinRestricted, rule: event.JoinRuleRestricted},
		}
		opts := make([]adwToggleOption, 0, len(choices))
		for _, ch := range choices {
			choice := ch
			opts = append(opts, adwToggleOption{
				LabelFunc: func() string { return choice.label(cx) },
				Active:    func() bool { return joinRule.Get() == choice.rule },
				OnPress: func() {
					if savingRule.Get() || joinRule.Get() == choice.rule {
						return
					}
					savingRule.Set(true)
					svc := a.matrix
					go func() {
						err := svc.SetRoomJoinRule(context.Background(), rid, choice.rule)
						cx.Post(func() {
							savingRule.Set(false)
							if err != nil {
								a.showErrorToast(err, locales.RoomSettingsJoinRuleFailed(cx, formatMatrixError(locales.For(cx), err)))
								return
							}
							joinRule.Set(choice.rule)
							d.JoinRule = choice.rule
							a.showToast(locales.RoomSettingsJoinRuleSet(cx, choice.label(cx)))
						})
					}()
				},
			})
		}
		res.joinRuleRow = core.View{
			Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(12)), Gap: uiPt(8)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.RoomSettingsWhoCanJoin(cx) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
							},
						},
						core.Show{
							When: savingRule.Get,
							Then: func(cx *core.Scope) core.Node {
								return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
							},
						},
					},
				},
				a.adwToggleGroup(cx, opts...),
			},
		}
	}

	if caps.CanEditGuestAccess && !privateChat {
		type guestChoice struct {
			label  func(*core.Scope) string
			access event.GuestAccess
		}
		choices := []guestChoice{
			{label: locales.GuestAccessAllowed, access: event.GuestAccessCanJoin},
			{label: locales.GuestAccessForbidden, access: event.GuestAccessForbidden},
		}
		opts := make([]adwToggleOption, 0, len(choices))
		for _, ch := range choices {
			choice := ch
			opts = append(opts, adwToggleOption{
				LabelFunc: func() string { return choice.label(cx) },
				Active:    func() bool { return guestAccess.Get() == choice.access },
				OnPress: func() {
					if savingGuestAccess.Get() || guestAccess.Get() == choice.access {
						return
					}
					var setFn func(context.Context, id.RoomID, event.GuestAccess) error
					if a.roomSettingsHooks != nil && a.roomSettingsHooks.setGuestAccess != nil {
						setFn = a.roomSettingsHooks.setGuestAccess
					} else if a.matrix != nil {
						setFn = a.matrix.SetRoomGuestAccess
					}
					if setFn == nil {
						return
					}
					savingGuestAccess.Set(true)
					go func() {
						err := setFn(context.Background(), rid, choice.access)
						cx.Post(func() {
							savingGuestAccess.Set(false)
							if err != nil {
								a.showErrorToast(err, locales.RoomSettingsGuestAccessFailed(cx, formatMatrixError(locales.For(cx), err)))
								return
							}
							guestAccess.Set(choice.access)
							d.GuestAccess = choice.access
							a.showToast(locales.RoomSettingsGuestAccessSet(cx, choice.label(cx)))
						})
					}()
				},
			})
		}
		res.guestAccessRow = core.View{
			TestID: "room-settings-guest-access",
			Style:  core.Style{Padding: edgesXY(uiPt(14), uiPt(12)), Gap: uiPt(8)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.DetailsGuestAccess(cx) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
							},
						},
						core.Show{
							When: savingGuestAccess.Get,
							Then: func(cx *core.Scope) core.Node {
								return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
							},
						},
					},
				},
				a.adwToggleGroup(cx, opts...),
			},
		}
	}

	// 3. Public directory visibility row (merged into Access & Privacy)
	if caps.CanEditVisibility {
		res.directoryRow = a.adwActionRowFunc(
			cx,
			func() string { return locales.RoomSettingsPublicDirectory(cx) },
			func() string {
				if !dirLoaded.Get() {
					return locales.RoomSettingsDirChecking(cx)
				}
				if dirPublic.Get() {
					return locales.RoomSettingsDirListed(cx)
				}
				return locales.RoomSettingsDirNotListed(cx)
			},
			a.adwCompactButtonBusy(cx, func() string {
				if dirPublic.Get() {
					return locales.RoomSettingsUnpublish(cx)
				}
				return locales.RoomSettingsPublish(cx)
			}, adwButtonRegular, nil, func() bool { return savingDir.Get() || !dirLoaded.Get() }, func() {
				if savingDir.Get() || !dirLoaded.Get() {
					return
				}
				next := !dirPublic.Get()
				savingDir.Set(true)
				svc := a.matrix
				go func() {
					err := svc.SetRoomDirectoryVisibility(context.Background(), rid, next)
					cx.Post(func() {
						savingDir.Set(false)
						if err != nil {
							a.showErrorToast(err, locales.RoomSettingsDirFailed(cx, formatMatrixError(locales.For(cx), err)))
							return
						}
						dirPublic.Set(next)
						if next {
							a.showToast(locales.RoomSettingsDirPublished(cx))
						} else {
							a.showToast(locales.RoomSettingsDirRemoved(cx))
						}
					})
				}()
			}),
			nil,
		)
	}

	// 4. Editable alias actions + Add row (merged into the unified Addresses block in details.go)
	if caps.CanEditAliases {
		res.setPrimaryAlias = func(al id.RoomAlias) {
			if aliasBusy.Get() {
				return
			}
			aliasBusy.Set(true)
			alStr := string(al)
			svc := a.matrix
			go func() {
				err := svc.SetRoomCanonicalAlias(context.Background(), rid, al)
				cx.Post(func() {
					aliasBusy.Set(false)
					if err != nil {
						a.showErrorToast(err, locales.RoomSettingsPrimaryAliasFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					a.showToast(locales.RoomSettingsPrimaryAliasSet(cx, alStr))
					refreshDetails()
				})
			}()
		}
		res.removeAlias = func(al id.RoomAlias) {
			if aliasBusy.Get() {
				return
			}
			aliasBusy.Set(true)
			alStr := string(al)
			svc := a.matrix
			go func() {
				err := svc.RemoveRoomAlias(context.Background(), rid, al)
				cx.Post(func() {
					aliasBusy.Set(false)
					if err != nil {
						a.showErrorToast(err, locales.RoomSettingsRemoveAliasFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					a.showToast(locales.RoomSettingsRemovedAlias(cx, alStr))
					refreshDetails()
				})
			}()
		}

		ownServer := a.ownHomeserver()
		addAlias := func() {
			alias := buildRoomAlias(aliasInput.Get(), ownServer)
			if alias == "" || aliasBusy.Get() {
				return
			}
			aliasStr := string(alias)
			aliasBusy.Set(true)
			svc := a.matrix
			go func() {
				err := svc.AddRoomAlias(context.Background(), rid, alias, d.CanonicalAlias == "")
				cx.Post(func() {
					aliasBusy.Set(false)
					if err != nil {
						a.showErrorToast(err, locales.RoomSettingsAddAliasFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					aliasInput.Set("")
					a.showToast(locales.RoomSettingsAddedAlias(cx, aliasStr))
					refreshDetails()
				})
			}()
		}

		aliasInputRef := new(core.Ref)
		var fieldChildren []core.Node
		if ownServer != "" {
			fieldChildren = append(fieldChildren, core.Text{
				Content:  "#",
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink: core.NoShrink,
						FontFamily: a.effectiveMonoFontFamily(),
						FontSize:   uiPt(13),
						Color:      a.roles().TextSubtle,
					}
				},
			})
		}
		placeholder := "#room:example.org"
		if ownServer != "" {
			if isSpace {
				placeholder = "space"
			} else {
				placeholder = "room"
			}
		}
		fieldChildren = append(fieldChildren, a.adwTextInputMenu(cx, textInputMenuOptions{
			Ref: aliasInputRef,
			Style: core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FlexBasis:  core.Pt(0),
				MinWidth:   core.Pt(uiPt(64)),
			},
		}, core.Input{
			Ref:         aliasInputRef,
			Value:       aliasInput.Get,
			Placeholder: placeholder,
			OnChange:    func(s string) { aliasInput.Set(s) },
			OnSubmit:    func(string) { addAlias() },
			StyleFunc: func() core.Style {
				return core.Style{
					MinWidth:   core.Pt(0),
					Height:     core.Pt(uiPt(28)),
					FontFamily: a.effectiveMonoFontFamily(),
					FontSize:   uiPt(13),
					Color:      a.roles().Text,
				}
			},
		}))
		if ownServer != "" {
			serverSuffix := ":" + ownServer
			fieldChildren = append(fieldChildren, core.View{
				TestID:  "room-alias-server-suffix",
				Tooltip: a.tooltip(serverSuffix),
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(0),
						Padding:      edgesXY(uiPt(6), uiPt(3)),
						CornerRadius: uiPt(6),
						Background:   a.roles().Hover,
						Overflow:     core.Hidden,
					}
				},
				Children: []core.Node{
					core.Text{
						Content:       serverSuffix,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{
								MinWidth:   core.Pt(0),
								FontFamily: a.effectiveMonoFontFamily(),
								FontSize:   uiPt(12.5),
								Color:      a.roles().TextMuted,
							}
						},
					},
				},
			})
		}
		res.aliasAddRow = core.View{
			NoFocus: true,
			OnPress: func(core.PressEvent) { aliasInputRef.Focus() },
			StyleFunc: func() core.Style {
				return core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(8),
					Padding:    core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(6), Bottom: uiPt(6)},
					Hover:      &core.Style{Background: a.roles().Hover},
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FlexBasis:  core.Pt(0),
						MinWidth:   core.Pt(0),
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(4),
					},
					Children: fieldChildren,
				},
				core.View{
					Style: core.Style{FlexShrink: core.NoShrink},
					Children: []core.Node{
						a.adwCompactButtonBusy(cx, func() string { return locales.RoomSettingsAdd(cx) }, adwButtonRegular, nil, aliasBusy.Get, addAlias),
					},
				},
			},
		}
	}

	// 5. Room Version upgrade trailing button (merged into Details -> Room Version row)
	if caps.CanUpgrade && (a.matrix != nil || (a.roomSettingsHooks != nil && a.roomSettingsHooks.upgradeRoomVersion != nil)) {
		if targetVersion, ok := a.serverCapabilities().RoomUpgradeTarget(d.RoomVersion); ok {
			req := &roomUpgradeRequest{
				roomID:        rid,
				isSpace:       isSpace,
				targetVersion: targetVersion,
			}
			res.upgradeButton = withTestID(
				a.adwCompactButton(cx, func() string { return locales.RoomSettingsUpgradeTo(cx, string(targetVersion)) }, adwButtonRegular, func() {
					a.roomUpgradeTarget.Set(req)
				}),
				"room-upgrade-open",
			)
		}
	}

	return res
}

// roomUpgradeDialog confirms an irreversible Matrix room/space version upgrade.
func (a *App) roomUpgradeDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = a.roomUpgradeTarget.Get()
		errText.Set("")
	})

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.roomUpgradeTarget.Set(nil)
		errText.Set("")
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		req := a.roomUpgradeTarget.Get()
		if req == nil || req.roomID == "" {
			return
		}
		var run func(context.Context, id.RoomID, id.RoomVersion) (id.RoomID, error)
		switch {
		case a.roomSettingsHooks != nil && a.roomSettingsHooks.upgradeRoomVersion != nil:
			run = a.roomSettingsHooks.upgradeRoomVersion
		case a.matrix != nil:
			run = a.matrix.UpgradeRoomVersion
		default:
			a.roomUpgradeTarget.Set(nil)
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			newRoomID, err := run(context.Background(), req.roomID, req.targetVersion)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.roomUpgradeTarget.Set(nil)
				a.detailsRoom.Set("")
				a.showToast(locales.RoomSettingsUpgradedTo(cx, string(req.targetVersion)))
				if newRoomID != "" {
					a.navigateRoom(newRoomID)
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.roomUpgradeTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			req := a.roomUpgradeTarget.Get()
			if req == nil {
				return ""
			}
			if req.isSpace {
				return locales.RoomSettingsUpgradeSpaceTitle(cx, string(req.targetVersion))
			}
			return locales.RoomSettingsUpgradeRoomTitle(cx, string(req.targetVersion))
		},
		Width: uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					a.adwDialogNotice(
						"room-upgrade-warning",
						lucide.TriangleAlert,
						nil,
						func() string {
							req := a.roomUpgradeTarget.Get()
							if req == nil {
								return ""
							}
							if req.isSpace {
								return locales.RoomSettingsUpgradeSpaceWarning(cx, string(req.targetVersion))
							}
							return locales.RoomSettingsUpgradeRoomWarning(cx, string(req.targetVersion))
						},
					),
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			withTestID(
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				"room-upgrade-cancel",
			),
			withTestID(
				a.adwCompactButtonBusy(cx, func() string { return locales.RoomSettingsUpgradeConfirm(cx) }, adwButtonDestructive, nil, busy.Get, confirm),
				"room-upgrade-confirm",
			),
		},
	})
}
