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
	if roomID == "" || (busy != nil && busy.Get()) {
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
	handleFiles := func(files []core.File, err error) {
		if err != nil {
			a.showErrorToast(err, locales.RoomProfileAvatarUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
			return
		}
		if len(files) == 0 || files[0].Path == "" {
			return
		}
		f := files[0]
		if busy != nil {
			busy.Set(true)
		}
		go func() {
			defer removePickedFile(f)
			mxc, uErr := setAvatarFn(context.Background(), roomID, f.Path, f.Name, f.MIME)
			cx.Post(func() {
				if busy != nil {
					busy.Set(false)
				}
				if uErr != nil {
					a.showErrorToast(uErr, locales.RoomProfileAvatarUpdateFailed(cx, formatMatrixError(locales.For(cx), uErr)))
					return
				}
				if onUpdated != nil {
					onUpdated(mxc)
				}
				a.showToast(locales.CmdFeedbackRoomAvatarUpdated(cx))
			})
		}()
	}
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
		go func() {
			if _, err := svc.RefreshOwnAccountProfile(context.Background()); err != nil {
				cx.Post(func() { a.showErrorToast(err, formatMatrixError(locales.For(cx), err)) })
			}
		}()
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
		if savingName.Get() || !hasNameChanges() {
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
		savingName.Set(true)
		go func() {
			err := setNameFn(context.Background(), roomID, newName)
			cx.Post(func() {
				savingName.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileNameUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(newName)
				nameInput.Set(newName)
				bumpLocal()
				a.showToast(locales.CmdFeedbackRoomDisplayNameUpdated(cx))
			})
		}()
	}

	pickAvatar := func() {
		a.pickOwnRoomAvatar(cx, roomID, uploadingAvatar, func(id.ContentURIString) {
			bumpLocal()
		})
	}

	clearAvatar := func() {
		if uploadingAvatar.Get() {
			return
		}
		var clearAvatarFn func(context.Context, id.RoomID) error
		if a.roomProfileHooks != nil && a.roomProfileHooks.clearAvatar != nil {
			clearAvatarFn = a.roomProfileHooks.clearAvatar
		} else if a.matrix != nil {
			clearAvatarFn = a.matrix.ClearOwnRoomAvatar
		}
		if clearAvatarFn == nil {
			return
		}
		uploadingAvatar.Set(true)
		go func() {
			err := clearAvatarFn(context.Background(), roomID)
			cx.Post(func() {
				uploadingAvatar.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileAvatarRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				bumpLocal()
				a.showToast(locales.RoomProfileAvatarRemoved(cx))
			})
		}()
	}

	resetToAccount := func() {
		if resetting.Get() {
			return
		}
		var resetFn func(context.Context, id.RoomID) (matrix.OwnRoomProfile, error)
		if a.roomProfileHooks != nil && a.roomProfileHooks.resetProfile != nil {
			resetFn = a.roomProfileHooks.resetProfile
		} else if a.matrix != nil {
			resetFn = a.matrix.ResetOwnRoomProfile
		}
		if resetFn == nil {
			return
		}
		resetting.Set(true)
		go func() {
			updated, err := resetFn(context.Background(), roomID)
			cx.Post(func() {
				resetting.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.RoomProfileResetFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(updated.DisplayName)
				nameInput.Set(updated.DisplayName)
				bumpLocal()
				a.showToast(locales.RoomProfileResetToast(cx))
			})
		}()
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
