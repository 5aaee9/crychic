// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type roomProfileTestHooks struct {
	getProfile     func(id.RoomID) matrix.OwnRoomProfile
	setDisplayName func(ctx context.Context, roomID id.RoomID, name string) error
	setAvatar      func(ctx context.Context, roomID id.RoomID, filePath, filename, mimeHint string) (id.ContentURIString, error)
	clearAvatar    func(ctx context.Context, roomID id.RoomID) error
	resetProfile   func(ctx context.Context, roomID id.RoomID) (matrix.OwnRoomProfile, error)
	pickFile       func(cb func([]core.File, error))
}

func (a *App) hasRoomProfile(roomID id.RoomID) bool {
	return roomID != "" && (a.matrix != nil || a.roomProfileHooks != nil)
}

func (a *App) ownRoomProfile(roomID id.RoomID) matrix.OwnRoomProfile {
	if a.roomProfileHooks != nil && a.roomProfileHooks.getProfile != nil {
		return a.roomProfileHooks.getProfile(roomID)
	}
	if a.matrix != nil {
		return a.matrix.GetOwnRoomProfile(context.Background(), roomID)
	}
	if a.store == nil {
		return matrix.OwnRoomProfile{}
	}
	var p matrix.OwnRoomProfile
	a.store.WithRLock(func(st *state.Store) {
		self := st.Account.UserID
		p.UserID = self
		if st.Account.DisplayName != "" && st.Account.DisplayName != string(self) {
			p.AccountDisplayName = st.Account.DisplayName
		}
		p.AccountAvatarMXC = st.Account.AvatarMXC
		for _, m := range st.Members[roomID] {
			if m.UserID == self {
				if m.DisplayName != string(self) {
					p.DisplayName = m.DisplayName
				}
				p.AvatarMXC = m.AvatarMXC
				break
			}
		}
	})
	return p
}

// pickOwnRoomAvatar opens the file picker and uploads an unencrypted image as
// the current user's avatar in roomID. Used by both the room profile subpage
// and /myroomavatar with no arguments.
func (a *App) pickOwnRoomAvatar(cx *core.Scope, roomID id.RoomID, busy *core.Signal[bool], onUpdated func(id.ContentURIString)) {
	if cx == nil || cx.Disposed() || roomID == "" || (busy != nil && busy.GetUntracked()) {
		return
	}
	var setAvatarFn func(context.Context, id.RoomID, string, string, string) (id.ContentURIString, error)
	if a.roomProfileHooks != nil && a.roomProfileHooks.setAvatar != nil {
		setAvatarFn = a.roomProfileHooks.setAvatar
	} else if a.matrix != nil {
		setAvatarFn = a.matrix.SetOwnRoomAvatar
	}
	if setAvatarFn == nil {
		return
	}
	handleFiles := a.roomImagePickHandler(cx, locales.RoomProfileAvatarUpdateFailed, func(f core.File) bool {
		return runScopedOpResult(cx, scopedOpResultOptions[id.ContentURIString]{
			Busy:  busy,
			Guard: a.sameMatrix(a.matrix),
			Work: func(ctx context.Context) (id.ContentURIString, error) {
				defer removePickedFile(f)
				return setAvatarFn(ctx, roomID, f.Path, f.Name, f.MIME)
			},
			OnDone: func(mxc id.ContentURIString, err error) {
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileAvatarUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				if onUpdated != nil {
					onUpdated(mxc)
				}
				a.showToast(locales.CmdFeedbackRoomAvatarUpdated(cx))
			},
		})
	})
	if a.roomProfileHooks != nil && a.roomProfileHooks.pickFile != nil {
		a.roomProfileHooks.pickFile(handleFiles)
		return
	}
	pickImageFiles(cx, locales.RoomProfileChooseAvatar(cx), locales.RoomSettingsSelect(cx), handleFiles)
}

func (a *App) roomProfileSubpage(cx *core.Scope, roomID id.RoomID, isSpace bool) core.Node {
	localRev := core.NewSignal[uint64](cx, 0)
	bumpLocal := func() { localRev.Set(localRev.GetUntracked() + 1) }

	profile := core.NewMemo(cx, func() matrix.OwnRoomProfile {
		a.observeAccountState()
		a.observeMembers()
		a.observeService()
		_ = localRev.Get()
		return a.ownRoomProfile(roomID)
	})
	initial := profile.Get()
	if svc := a.matrix; svc != nil && a.roomProfileHooks == nil {
		runScopedOp(cx, scopedOpOptions{
			CancelOnDispose: true,
			Guard:           a.sameMatrix(svc),
			Work: func(ctx context.Context) error {
				_, err := svc.RefreshOwnAccountProfile(ctx)
				return err
			},
			OnDone: func(err error) {
				if err != nil {
					a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
				}
			},
		})
	}

	nameInput := core.NewSignal(cx, initial.DisplayName)
	savedName := core.NewSignal(cx, initial.DisplayName)
	savingName := core.NewSignal(cx, false)
	uploadingAvatar := core.NewSignal(cx, false)
	resetting := core.NewSignal(cx, false)

	hasNameChanges := func() bool {
		return strings.TrimSpace(nameInput.Get()) != savedName.Get()
	}

	saveName := func() {
		if !hasNameChanges() {
			return
		}
		var setNameFn func(context.Context, id.RoomID, string) error
		if a.roomProfileHooks != nil && a.roomProfileHooks.setDisplayName != nil {
			setNameFn = a.roomProfileHooks.setDisplayName
		} else if a.matrix != nil {
			setNameFn = a.matrix.SetOwnRoomDisplayName
		}
		if setNameFn == nil {
			return
		}
		newName := strings.TrimSpace(nameInput.Get())
		runScopedOp(cx, scopedOpOptions{
			Busy:  savingName,
			Guard: a.sameMatrix(a.matrix),
			Work:  func(ctx context.Context) error { return setNameFn(ctx, roomID, newName) },
			OnDone: func(err error) {
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileNameUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(newName)
				nameInput.Set(newName)
				bumpLocal()
				a.showToast(locales.CmdFeedbackRoomDisplayNameUpdated(cx))
			},
		})
	}

	pickAvatar := func() {
		a.pickOwnRoomAvatar(cx, roomID, uploadingAvatar, func(id.ContentURIString) {
			bumpLocal()
		})
	}

	clearAvatar := func() {
		var clearAvatarFn func(context.Context, id.RoomID) error
		if a.roomProfileHooks != nil && a.roomProfileHooks.clearAvatar != nil {
			clearAvatarFn = a.roomProfileHooks.clearAvatar
		} else if a.matrix != nil {
			clearAvatarFn = a.matrix.ClearOwnRoomAvatar
		}
		if clearAvatarFn == nil {
			return
		}
		runScopedOp(cx, scopedOpOptions{
			Busy:  uploadingAvatar,
			Guard: a.sameMatrix(a.matrix),
			Work:  func(ctx context.Context) error { return clearAvatarFn(ctx, roomID) },
			OnDone: func(err error) {
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileAvatarRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				bumpLocal()
				a.showToast(locales.RoomProfileAvatarRemoved(cx))
			},
		})
	}

	resetToAccount := func() {
		var resetFn func(context.Context, id.RoomID) (matrix.OwnRoomProfile, error)
		if a.roomProfileHooks != nil && a.roomProfileHooks.resetProfile != nil {
			resetFn = a.roomProfileHooks.resetProfile
		} else if a.matrix != nil {
			resetFn = a.matrix.ResetOwnRoomProfile
		}
		if resetFn == nil {
			return
		}
		runScopedOpResult(cx, scopedOpResultOptions[matrix.OwnRoomProfile]{
			Busy:  resetting,
			Guard: a.sameMatrix(a.matrix),
			Work:  func(ctx context.Context) (matrix.OwnRoomProfile, error) { return resetFn(ctx, roomID) },
			OnDone: func(updated matrix.OwnRoomProfile, err error) {
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileResetFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(updated.DisplayName)
				nameInput.Set(updated.DisplayName)
				bumpLocal()
				a.showToast(locales.RoomProfileResetToast(cx))
			},
		})
	}

	avatarRow := a.adwActionRowWithPrefixFunc(
		cx,
		a.adwAvatar(
			cx,
			func() id.ContentURIString { return profile.Get().AvatarMXC },
			func() string { return state.AbbrFor(profile.Get().EffectiveDisplayName()) },
			func() int { return state.ColorIndexFor(string(profile.Get().UserID)) },
			uiPt(40), uiPt(999), uiPt(15),
		),
		func() string { return locales.SettingsAvatar(cx) },
		nil,
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.Show{
					When: func() bool { return profile.Get().AvatarMXC != "" },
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
	)

	nameRow := a.adwEntryRowWithSuffixFunc(
		cx,
		func() string { return locales.SettingsDisplayName(cx) },
		func() string {
			if uid := string(profile.Get().UserID); uid != "" {
				return uid
			}
			return locales.SettingsDisplayName(cx)
		},
		nameInput, false, saveName,
		a.adwEntrySaveSuffix("room-profile-save-name", hasNameChanges, savingName.Get, saveName),
	)

	accountRow := a.adwActionRowFunc(
		cx,
		func() string { return locales.RoomProfileUseAccount(cx) },
		func() string {
			p := profile.Get()
			if p.MatchesAccount() {
				return locales.RoomProfileMatchesAccount(cx)
			}
			if p.AccountDisplayName != "" {
				return p.AccountDisplayName
			}
			return string(p.UserID)
		},
		core.Show{
			When: func() bool { return !profile.Get().MatchesAccount() },
			Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButtonBusy(
					cx,
					func() string { return locales.RoomProfileApply(cx) },
					adwButtonRegular,
					nil,
					resetting.Get,
					resetToAccount,
				)
			},
		},
		nil,
	)

	sections := []core.Node{
		a.adwPreferencesGroupFunc(cx, nil, nil, avatarRow, nameRow),
		a.adwPreferencesGroupFunc(cx, nil, nil, accountRow),
	}
	return a.detailsSubpage(cx, detailsPageProfile, isSpace, sections)
}
