// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/mxrich"

	"crychic/internal/theme"
)

// ownHomeserver returns the signed-in account's homeserver name, or "".
func (a *App) ownHomeserver() string {
	return a.ownUserID().Homeserver()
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
	joinRuleLabel   func() string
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
	setRoomTopic       func(ctx context.Context, roomID id.RoomID, topic mxrich.Draft) error
	setRoomBanner      func(id.RoomID, core.File) (id.ContentURIString, error)
	clearRoomBanner    func(id.RoomID) error
	setJoinRule        func(id.RoomID, event.JoinRule) error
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

// The picker can outlive the view or account. Only a started upload owns the temporary file.
func (a *App) roomImagePickHandler(cx *core.Scope, failed func(*core.Scope, string) string, start func(core.File) bool) func([]core.File, error) {
	current := a.sameMatrix(a.matrix)
	return func(files []core.File, err error) {
		active := cx != nil && !cx.Disposed() && current()
		if err != nil && active {
			a.showErrorToast(err, failed(cx, formatMatrixError(locales.For(cx), err)))
		}
		if len(files) == 0 || files[0].Path == "" {
			return
		}
		if err != nil || !active || !start(files[0]) {
			removePickedFile(files[0])
		}
	}
}

func (a *App) buildRoomSettingsSections(
	cx *core.Scope,
	d *matrix.RoomDetails,
	privateChat bool,
	banner *core.LinkedSignal[id.ContentURIString],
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
	var initialTopic mxrich.Draft
	if strings.TrimSpace(d.Topic) != "" || strings.TrimSpace(d.TopicHTML) != "" {
		if doc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), d.Topic, d.TopicHTML); err == nil && doc != nil {
			initialTopic = mxrich.RichDraft(doc)
		} else {
			initialTopic = mxrich.MarkdownDraft(d.Topic)
		}
	}
	topicInput := core.NewSignal(cx, initialTopic)
	savedTopic := core.NewSignal(cx, initialTopic)
	savingTopic := core.NewSignal(cx, false)
	hasAvatar := core.NewSignal(cx, d.AvatarMXC != "")
	uploadingAvatar := core.NewSignal(cx, false)
	hasBanner := func() bool { return banner.Get() != "" }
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

	if caps.CanEditVisibility {
		runMatrixOpResult(a, cx, matrixOpResult[bool]{
			CancelOnDispose: true,
			Work: func(ctx context.Context, svc *matrix.Service) (bool, error) {
				return svc.GetRoomDirectoryVisibility(ctx, rid)
			},
			OnDone: func(pub bool, err error) {
				if err == nil {
					dirPublic.Set(pub)
				}
				dirLoaded.Set(true)
			},
		})
	}

	notifyAndRefresh := func(msg string) {
		a.showToast(msg)
		if refreshDetails != nil {
			refreshDetails()
		}
	}

	hasNameChanges := func() bool {
		newName := strings.TrimSpace(nameInput.Get())
		return caps.CanEditName && newName != "" && newName != savedName.Get()
	}

	saveName := func() {
		if !hasNameChanges() {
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
		runScopedOp(cx, scopedOpOptions{
			Busy:  savingName,
			Guard: a.sameMatrix(a.matrix),
			Work:  func(ctx context.Context) error { return setNameFn(ctx, rid, newName) },
			OnDone: func(err error) {
				if err != nil {
					a.showErrorToast(err, locales.RoomSettingsSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(newName)
				nameInput.Set(newName)
				d.Name = newName
				a.showToast(locales.RoomSettingsSaved(cx))
			},
		})
	}

	hasTopicChanges := func() bool {
		return caps.CanEditTopic && !topicInput.Get().Trimmed().Equal(savedTopic.Get().Trimmed())
	}

	saveTopicValue := func(raw mxrich.Draft) {
		if savingTopic.Get() || !caps.CanEditTopic {
			return
		}
		newTopic := raw.Trimmed()
		if newTopic.Equal(savedTopic.Get().Trimmed()) {
			topicInput.Set(newTopic)
			return
		}
		var setTopicFn func(context.Context, id.RoomID, mxrich.Draft) error
		if a.roomSettingsHooks != nil && a.roomSettingsHooks.setRoomTopic != nil {
			setTopicFn = a.roomSettingsHooks.setRoomTopic
		} else if a.matrix != nil {
			setTopicFn = a.matrix.SetRoomTopic
		}
		if setTopicFn == nil {
			return
		}
		runScopedOp(cx, scopedOpOptions{
			Busy:  savingTopic,
			Guard: a.sameMatrix(a.matrix),
			Work:  func(ctx context.Context) error { return setTopicFn(ctx, rid, newTopic) },
			OnDone: func(err error) {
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
			},
		})
	}

	saveTopic := func() { saveTopicValue(topicInput.Get()) }
	clearTopic := func() { saveTopicValue(mxrich.Draft{}) }

	pickAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		pickerTitle := locales.RoomSettingsChooseRoomAvatar(cx)
		if isSpace {
			pickerTitle = locales.RoomSettingsChooseSpaceAvatar(cx)
		}
		handleFiles := a.roomImagePickHandler(cx, locales.RoomSettingsAvatarUpdateFailed, func(f core.File) bool {
			return a.runMatrixOp(cx, matrixOp{
				Busy: uploadingAvatar,
				Work: func(ctx context.Context, svc *matrix.Service) error {
					defer removePickedFile(f)
					return svc.SetRoomAvatar(ctx, rid, f.Path, f.Name, f.MIME)
				},
				ErrToast: locales.RoomSettingsAvatarUpdateFailed,
				OnOK: func() {
					hasAvatar.Set(true)
					a.showToast(locales.RoomSettingsAvatarUpdated(cx))
				},
			})
		})
		pickImageFiles(cx, pickerTitle, locales.RoomSettingsSelect(cx), handleFiles)
	}

	clearAvatar := func() {
		a.runMatrixOp(cx, matrixOp{
			Busy:     uploadingAvatar,
			Work:     func(ctx context.Context, svc *matrix.Service) error { return svc.ClearRoomAvatar(ctx, rid) },
			ErrToast: locales.RoomSettingsAvatarRemoveFailed,
			OnOK: func() {
				hasAvatar.Set(false)
				d.AvatarMXC = ""
				a.showToast(locales.RoomSettingsAvatarRemoved(cx))
			},
		})
	}

	hooks := a.roomSettingsHooks
	bannerSaved := func(mxc id.ContentURIString, message string) {
		d.BannerMXC = mxc
		banner.Set(mxc)
		a.showToast(message)
	}
	pickBanner := func() {
		if uploadingBanner.Get() || a.matrix == nil {
			return
		}
		pickerTitle := locales.RoomSettingsChooseRoomBanner(cx)
		if isSpace {
			pickerTitle = locales.RoomSettingsChooseSpaceBanner(cx)
		}
		handleFiles := a.roomImagePickHandler(cx, locales.RoomSettingsBannerUpdateFailed, func(f core.File) bool {
			return runMatrixOpResult(a, cx, matrixOpResult[id.ContentURIString]{
				Busy: uploadingBanner,
				Work: func(ctx context.Context, svc *matrix.Service) (id.ContentURIString, error) {
					defer removePickedFile(f)
					if hooks != nil && hooks.setRoomBanner != nil {
						return hooks.setRoomBanner(rid, f)
					}
					return svc.SetRoomBanner(ctx, rid, f.Path, f.Name, f.MIME)
				},
				ErrToast: locales.RoomSettingsBannerUpdateFailed,
				OnOK: func(mxc id.ContentURIString) {
					bannerSaved(mxc, locales.RoomSettingsBannerUpdated(cx))
				},
			})
		})
		pickImageFiles(cx, pickerTitle, locales.RoomSettingsSelect(cx), handleFiles)
	}

	clearBanner := func() {
		a.runMatrixOp(cx, matrixOp{
			Busy: uploadingBanner,
			Work: func(ctx context.Context, svc *matrix.Service) error {
				if hooks != nil && hooks.clearRoomBanner != nil {
					return hooks.clearRoomBanner(rid)
				}
				return svc.ClearRoomBanner(ctx, rid)
			},
			ErrToast: locales.RoomSettingsBannerRemoveFailed,
			OnOK: func() {
				bannerSaved("", locales.RoomSettingsBannerRemoved(cx))
			},
		})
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
			a.bannerRowControls(cx, hasBanner, uploadingBanner.Get, pickBanner, clearBanner),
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
			Style: core.Style{
				Padding: core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(8), Bottom: uiPt(8)},
				Gap:     uiPt(4),
				Hover:   &core.Style{Background: theme.ColorHover},
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.RoomSettingsTopicLabel(cx) },
					MaxLines:    1,
					Style: core.Style{
						FontSize:   uiPt(11.5),
						FontWeight: core.FontWeightMedium,
						Color:      theme.ColorTextMuted,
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
							TestID:        "room-settings-topic-input",
							Handle:        topicHandle,
							RoomID:        func() id.RoomID { return d.ID },
							Draft:         topicInput.Get,
							OnDraftChange: topicInput.Set,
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
											When: func() bool { return !savedTopic.Get().IsBlank() },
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
					if joinRule.Get() == choice.rule {
						return
					}
					a.runMatrixOp(cx, matrixOp{
						Busy: savingRule,
						Work: func(ctx context.Context, svc *matrix.Service) error {
							if hooks != nil && hooks.setJoinRule != nil {
								return hooks.setJoinRule(rid, choice.rule)
							}
							return svc.SetRoomJoinRule(ctx, rid, choice.rule)
						},
						ErrToast: locales.RoomSettingsJoinRuleFailed,
						OnOK: func() {
							joinRule.Set(choice.rule)
							d.JoinRule = choice.rule
							a.showToast(locales.RoomSettingsJoinRuleSet(cx, choice.label(cx)))
						},
					})
				},
			})
		}
		res.joinRuleLabel = func() string { return formatJoinRuleLabel(locales.For(cx), joinRule.Get()) }
		res.joinRuleRow = core.View{
			Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(12)), Gap: uiPt(8)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.RoomSettingsWhoCanJoin(cx) },
							Style:       core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: theme.ColorText},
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
					if guestAccess.Get() == choice.access {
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
					runScopedOp(cx, scopedOpOptions{
						Busy:  savingGuestAccess,
						Guard: a.sameMatrix(a.matrix),
						Work:  func(ctx context.Context) error { return setFn(ctx, rid, choice.access) },
						OnDone: func(err error) {
							if err != nil {
								a.showErrorToast(err, locales.RoomSettingsGuestAccessFailed(cx, formatMatrixError(locales.For(cx), err)))
								return
							}
							guestAccess.Set(choice.access)
							d.GuestAccess = choice.access
							a.showToast(locales.RoomSettingsGuestAccessSet(cx, choice.label(cx)))
						},
					})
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
							Style:       core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: theme.ColorText},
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
				if !dirLoaded.Get() {
					return
				}
				next := !dirPublic.Get()
				a.runMatrixOp(cx, matrixOp{
					Busy: savingDir,
					Work: func(ctx context.Context, svc *matrix.Service) error {
						return svc.SetRoomDirectoryVisibility(ctx, rid, next)
					},
					ErrToast: locales.RoomSettingsDirFailed,
					OnOK: func() {
						dirPublic.Set(next)
						if next {
							a.showToast(locales.RoomSettingsDirPublished(cx))
						} else {
							a.showToast(locales.RoomSettingsDirRemoved(cx))
						}
					},
				})
			}),
			nil,
		)
	}

	// 4. Editable alias actions + Add row (merged into the unified Addresses block in details.go)
	if caps.CanEditAliases {
		res.setPrimaryAlias = func(al id.RoomAlias) {
			a.runMatrixOp(cx, matrixOp{
				Busy:     aliasBusy,
				Work:     func(ctx context.Context, svc *matrix.Service) error { return svc.SetRoomCanonicalAlias(ctx, rid, al) },
				ErrToast: locales.RoomSettingsPrimaryAliasFailed,
				OnOK:     func() { notifyAndRefresh(locales.RoomSettingsPrimaryAliasSet(cx, string(al))) },
			})
		}
		res.removeAlias = func(al id.RoomAlias) {
			a.runMatrixOp(cx, matrixOp{
				Busy:     aliasBusy,
				Work:     func(ctx context.Context, svc *matrix.Service) error { return svc.RemoveRoomAlias(ctx, rid, al) },
				ErrToast: locales.RoomSettingsRemoveAliasFailed,
				OnOK:     func() { notifyAndRefresh(locales.RoomSettingsRemovedAlias(cx, string(al))) },
			})
		}

		ownServer := a.ownHomeserver()
		addAlias := func() {
			alias := buildRoomAlias(aliasInput.Get(), ownServer)
			if alias == "" {
				return
			}
			setCanonical := d.CanonicalAlias == ""
			a.runMatrixOp(cx, matrixOp{
				Busy: aliasBusy,
				Work: func(ctx context.Context, svc *matrix.Service) error {
					return svc.AddRoomAlias(ctx, rid, alias, setCanonical)
				},
				ErrToast: locales.RoomSettingsAddAliasFailed,
				OnOK: func() {
					aliasInput.Set("")
					notifyAndRefresh(locales.RoomSettingsAddedAlias(cx, string(alias)))
				},
			})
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
				Style: core.Style{
					FlexShrink:   core.Shrink(1),
					MinWidth:     core.Pt(0),
					Padding:      edgesXY(uiPt(6), uiPt(3)),
					CornerRadius: uiPt(6),
					Background:   theme.ColorHover,
					Overflow:     core.Hidden,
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
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(8),
				Padding:    core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(6), Bottom: uiPt(6)},
				Hover:      &core.Style{Background: theme.ColorHover},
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
					a.openRoomUpgrade(req)
				}),
				"room-upgrade-open",
			)
		}
	}

	return res
}

// openRoomUpgrade confirms an irreversible Matrix room/space version upgrade.
func (a *App) openRoomUpgrade(initial *roomUpgradeRequest) {
	if initial == nil || initial.roomID == "" {
		return
	}
	presentActionPopup(a, "room-upgrade", initial, func(ctl *actionPopupCtl[*roomUpgradeRequest]) actionPopupSpec {
		cx := ctl.Cx
		return actionPopupSpec{
			Title: func() string {
				req := ctl.Target()
				if req.isSpace {
					return locales.RoomSettingsUpgradeSpaceTitle(cx, string(req.targetVersion))
				}
				return locales.RoomSettingsUpgradeRoomTitle(cx, string(req.targetVersion))
			},
			Body: []core.Node{
				a.adwDialogNotice(
					"room-upgrade-warning",
					lucide.TriangleAlert,
					nil,
					func() string {
						req := ctl.Target()
						if req.isSpace {
							return locales.RoomSettingsUpgradeSpaceWarning(cx, string(req.targetVersion))
						}
						return locales.RoomSettingsUpgradeRoomWarning(cx, string(req.targetVersion))
					},
				),
			},
			CancelTestID:  "room-upgrade-cancel",
			ConfirmLabel:  func() string { return locales.RoomSettingsUpgradeConfirm(cx) },
			ConfirmStyle:  adwButtonDestructive,
			ConfirmTestID: "room-upgrade-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				req := ctl.Target()
				var run func(context.Context, id.RoomID, id.RoomVersion) (id.RoomID, error)
				switch {
				case a.roomSettingsHooks != nil && a.roomSettingsHooks.upgradeRoomVersion != nil:
					run = a.roomSettingsHooks.upgradeRoomVersion
				case a.matrix != nil:
					run = a.matrix.UpgradeRoomVersion
				default:
					ctl.Dismiss()
					return nil, nil
				}
				var newRoomID id.RoomID
				return func(ctx context.Context) error {
						var err error
						newRoomID, err = run(ctx, req.roomID, req.targetVersion)
						return err
					}, func() {
						a.detailsRoom.Set("")
						a.showToast(locales.RoomSettingsUpgradedTo(cx, string(req.targetVersion)))
						if newRoomID != "" {
							a.navigateRoom(newRoomID)
						}
					}
			},
		}
	})
}
