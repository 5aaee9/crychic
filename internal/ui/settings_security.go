// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"os"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// roomKeysAction is the open room key dialog: an export, or an import of
// File.
type roomKeysAction struct {
	Import bool
	File   core.File
}

const roomKeysFileName = "crychic-keys.txt"

func (s *settingsState) securityStatusGroup(cx *core.Scope) core.Node {
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupStatus(cx) }, nil,
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityMatrixEncryption(cx) }, func() string {
			account := s.accountSnapshot()
			chain := account.TrustChain
			switch {
			case chain.MasterKeyChanged() && chain.MasterKeyDeviceSignature != state.SignatureValid:
				return locales.SettingsSecurityMasterKeyChanged(cx)
			case chain.MasterKey != "" || account.HasCrossSigning:
				return locales.SettingsSecurityCrossSigningSetUp(cx)
			case account.VerificationChecked:
				return locales.SettingsSecurityCrossSigningNotSetUp(cx)
			default:
				return locales.SettingsSecurityPending(cx)
			}
		}, adwRowTrailingIcon(core.Icon{
			SVG:       lucide.ChevronRight(),
			StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary} },
		}), func() { s.matrixEncryptionOpen.Set(true) }),
	)
}

func (a *App) localCredentialProtection() matrix.LocalCredentialProtection {
	if a.accounts != nil {
		return a.accounts.LocalCredentialProtection()
	}
	if a.matrix != nil {
		return a.matrix.LocalCredentialProtection()
	}
	return matrix.LocalCredentialProtectionUnknown
}

func (a *App) localEncryptionEnabled() bool {
	return a.accounts != nil && a.accounts.DatabaseEncryptionEnabled()
}

func (a *App) hasLockedAccounts() bool { return a.accounts != nil && a.accounts.HasLockedAccounts() }

func (a *App) isMigratingEncryption() bool { return a.accounts != nil && a.accounts.IsMigrating() }

func (s *settingsState) localProtectionGroup(cx *core.Scope) core.Node {
	a := s.app
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupDevice(cx) }, nil,
		a.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityLocalCredentials(cx) }, func() string {
			_ = a.rev.Get()
			_ = a.accountRev.Get()
			switch a.localCredentialProtection() {
			case matrix.LocalCredentialProtectionSystemStorage:
				if s.localSecurity != nil {
					if d := s.localSecurity.details.Get(); d != nil && d.Backend.Name != "" {
						return locales.SettingsSecurityLocalCredentialsProtectedBy(cx, d.Backend.Name)
					}
				}
				return locales.SettingsSecurityLocalCredentialsProtected(cx)
			case matrix.LocalCredentialProtectionDisabled:
				return locales.SettingsSecurityLocalCredentialsDisabled(cx)
			default:
				return locales.SettingsSecurityPending(cx)
			}
		}, adwRowTrailingIcon(core.Icon{
			SVG:       lucide.ChevronRight(),
			StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
		}), func() { s.pushSubpage(subpageCredentialStorage) }),
		s.localEncryptionRow(cx),
	)
}

type localEncryptionAction struct{ Enable bool }

func (s *settingsState) localEncryptionRow(cx *core.Scope) core.Node {
	a := s.app
	checked := func() bool {
		_ = a.rev.Get()
		_ = a.accountRev.Get()
		return a.localEncryptionEnabled()
	}
	return a.adwSwitchDetailRow(cx, func() string { return locales.SettingsSecurityLocalEncryption(cx) }, func() string {
		enabled := checked()
		protection := a.localCredentialProtection()
		switch {
		case protection == matrix.LocalCredentialProtectionUnknown && a.accounts == nil && a.matrix == nil:
			return locales.SettingsSecurityPending(cx)
		case !enabled && protection != matrix.LocalCredentialProtectionSystemStorage:
			return locales.SettingsSecurityLocalEncryptionUnavailable(cx)
		case a.hasLockedAccounts():
			return locales.SettingsSecurityLocalEncryptionLocked(cx)
		case enabled:
			return locales.SettingsSecurityLocalEncryptionOn(cx)
		default:
			return locales.SettingsSecurityLocalEncryptionOff(cx)
		}
	}, checked, func() bool {
		unavailable := !checked() && a.localCredentialProtection() != matrix.LocalCredentialProtectionSystemStorage
		return unavailable || a.hasLockedAccounts() || a.accounts == nil || a.isMigratingEncryption()
	}, func(enable bool) { a.localEncryptionAction.Set(&localEncryptionAction{Enable: enable}) }, func() { s.pushSubpage(subpageDataEncryption) })
}

func (a *App) localEncryptionDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	enabling := func() bool {
		action := a.localEncryptionAction.Get()
		return action != nil && action.Enable
	}
	inCall := func() bool { return a.activeCall != nil && a.activeCall.Get().Active() }
	disabled := func() bool { return busy.Get() || inCall() }
	closeDialog := func() {
		if !busy.Get() {
			errMsg.Set("")
			a.localEncryptionAction.Set(nil)
		}
	}
	submit := func() {
		if disabled() {
			return
		}
		enable := enabling()
		mgr := a.accounts
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := mgr.SetDatabaseEncryption(context.Background(), enable)
			cx.Post(func() {
				busy.Set(false)
				switch {
				case err == nil:
					closeDialog()
					if enable {
						a.showToast(locales.SettingsSecurityLocalEncryptionEnabledToast(cx))
					} else {
						a.showToast(locales.SettingsSecurityLocalEncryptionDisabledToast(cx))
					}
				case errors.Is(err, matrix.ErrDatabaseEncryptionSpace):
					errMsg.Set(locales.SettingsSecurityLocalEncryptionErrSpace(cx))
				case errors.Is(err, matrix.ErrDatabaseEncryptionUnavailable):
					errMsg.Set(locales.SettingsSecurityLocalEncryptionErrStorage(cx))
				case errors.Is(err, matrix.ErrLockedAccountsPresent):
					errMsg.Set(locales.SettingsSecurityLocalEncryptionLocked(cx))
				default:
					errMsg.Set(locales.SettingsSecurityLocalEncryptionErrGeneric(cx))
				}
			})
		}()
	}
	textStyle := func() core.Style {
		return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
	}
	status := core.View{Style: core.Style{MinHeight: core.Pt(uiPt(40)), JustifyContent: core.JustifyCenter}, Children: []core.Node{
		core.Show{When: busy.Get, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)}, Children: []core.Node{
				nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }},
				core.Text{ContentFunc: func() string {
					if enabling() {
						return locales.SettingsSecurityLocalEncryptionEnabling(cx)
					}
					return locales.SettingsSecurityLocalEncryptionDisabling(cx)
				}, StyleFunc: textStyle},
			}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: inCall, Then: func(cx *core.Scope) core.Node {
				return a.inlineError(core.NewSignal(cx, locales.SettingsSecurityLocalEncryptionInCall(cx)))
			}, Else: func(*core.Scope) core.Node { return a.inlineError(errMsg) }}
		}},
	}}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.localEncryptionAction.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if enabling() {
				return locales.SettingsSecurityLocalEncryptionEnableTitle(cx)
			}
			return locales.SettingsSecurityLocalEncryptionDisableTitle(cx)
		},
		Width: uiPt(400),
		Body: []core.Node{core.View{
			Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
			Children: []core.Node{
				core.Text{ContentFunc: func() string {
					if enabling() {
						return locales.SettingsSecurityLocalEncryptionEnableDesc(cx)
					}
					return locales.SettingsSecurityLocalEncryptionDisableDesc(cx)
				}, StyleFunc: textStyle},
				status,
			}}},
		Footer: []core.Node{
			a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, busy.Get, closeDialog),
			core.Show{When: enabling, Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButtonBusy(cx, func() string { return locales.SettingsSecurityLocalEncryptionEnableAction(cx) }, adwButtonSuggested, disabled, busy.Get, submit)
			}, Else: func(cx *core.Scope) core.Node {
				return a.adwCompactButtonBusy(cx, func() string { return locales.SettingsSecurityLocalEncryptionDisableAction(cx) }, adwButtonRegular, disabled, busy.Get, submit)
			}},
		}})
}

func (s *settingsState) roomKeysGroup(cx *core.Scope) core.Node {
	chevron := func() core.Node {
		return adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSubtle}
			},
		})
	}
	return s.app.adwPreferencesGroupFunc(cx,
		func() string { return locales.SettingsSecurityGroupRoomKeys(cx) },
		func() string { return locales.SettingsSecurityRoomKeysDesc(cx) },
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityExportKeys(cx) }, nil, chevron(), func() {
			s.app.roomKeysAction.Set(&roomKeysAction{})
		}),
		s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityImportKeys(cx) }, nil, chevron(), s.pickRoomKeyFile),
	)
}

func (s *settingsState) pickRoomKeyFile() {
	s.cx.PickFiles(core.PickFilesOptions{
		Title:  locales.SettingsSecurityChooseKeyFile(s.cx),
		Button: locales.CommonSelect(s.cx),
	}, func(files []core.File, err error) {
		if err != nil || len(files) == 0 || files[0].Path == "" {
			return
		}
		s.app.roomKeysAction.Set(&roomKeysAction{Import: true, File: files[0]})
	})
}

func (a *App) roomKeysDialog(cx *core.Scope) core.Node {
	pass := core.NewSignal(cx, "")
	confirm := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	var reqSeq uint64

	isImport := func() bool {
		t := a.roomKeysAction.Get()
		return t != nil && t.Import
	}
	closeDialog := func() {
		reqSeq++
		pass.Set("")
		confirm.Set("")
		busy.Set(false)
		errMsg.Set("")
		a.roomKeysAction.Set(nil)
	}
	fail := func(err error) {
		busy.Set(false)
		errMsg.Set(a.inlineMatrixError(locales.For(cx), err))
	}

	exportKeys := func(seq uint64, passphrase string) {
		data, err := a.matrix.ExportRoomKeys(context.Background(), passphrase)
		cx.Post(func() {
			if seq != reqSeq {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			cx.SaveFile(core.SaveOptions{Name: roomKeysFileName, MIME: "text/plain", Data: data}, func(saved bool, path string, err error) {
				if seq != reqSeq {
					return
				}
				switch {
				case err != nil:
					fail(err)
				case saved:
					closeDialog()
					a.showToast(locales.DlSavedToast(cx, savedToastName(path, roomKeysFileName)))
				default:
					busy.Set(false)
				}
			})
		})
	}
	importKeys := func(seq uint64, passphrase string, file core.File) {
		var imported, total int
		data, err := os.ReadFile(file.Path)
		if err == nil {
			imported, total, err = a.matrix.ImportRoomKeys(context.Background(), passphrase, data)
		}
		cx.Post(func() {
			if seq != reqSeq {
				return
			}
			if err != nil {
				fail(err)
				return
			}
			closeDialog()
			a.showToast(locales.RoomKeysImported(cx, strconv.Itoa(imported), total))
		})
	}

	submit := func() {
		t := a.roomKeysAction.Get()
		if t == nil || busy.Get() {
			return
		}
		p := pass.Get()
		switch {
		case p == "":
			errMsg.Set(locales.RoomKeysPassphraseEmpty(cx))
			return
		case !t.Import && p != confirm.Get():
			errMsg.Set(locales.RoomKeysPassphraseMismatch(cx))
			return
		case a.matrix == nil:
			return
		}
		reqSeq++
		seq := reqSeq
		busy.Set(true)
		errMsg.Set("")
		if t.Import {
			go importKeys(seq, p, t.File)
		} else {
			go exportKeys(seq, p)
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.roomKeysAction.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if isImport() {
				return locales.SettingsSecurityImportKeys(cx)
			}
			return locales.SettingsSecurityExportKeys(cx)
		},
		Width: uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)}, Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							t := a.roomKeysAction.Get()
							switch {
							case t == nil:
								return ""
							case t.Import:
								return locales.RoomKeysImportDesc(cx, t.File.Name)
							default:
								return locales.RoomKeysExportDesc(cx)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.RoomKeysPassphrase(cx) }, nil, pass, true, submit),
						core.Show{
							When: func() bool { return !isImport() },
							Then: func(cx *core.Scope) core.Node {
								return a.adwEntryRowFunc(cx, func() string { return locales.RoomKeysConfirmPassphrase(cx) }, nil, confirm, true, submit)
							},
						},
					),
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string {
				if isImport() {
					return locales.RoomKeysImport(cx)
				}
				return locales.RoomKeysExport(cx)
			}, adwButtonSuggested, nil, busy.Get, submit),
		},
	})
}
