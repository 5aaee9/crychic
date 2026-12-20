// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/secretstore"
)

const (
	subpageCredentialStorage = "credential-storage"
	subpageDataEncryption    = "data-encryption"
)

type localSecurityView struct {
	details *core.Signal[*matrix.LocalSecurityDetails]
	loading *core.Signal[bool]
	seq     uint64
}

func newLocalSecurityView(cx *core.Scope) *localSecurityView {
	return &localSecurityView{
		details: core.NewSignalFunc[*matrix.LocalSecurityDetails](cx, nil, nil),
		loading: core.NewSignal(cx, false),
	}
}

func (s *settingsState) showCredentialStorage() bool {
	return s.activeSection() == "privacy" && s.currentSubpage() == subpageCredentialStorage
}

func (s *settingsState) showDataEncryption() bool {
	return s.activeSection() == "privacy" && s.currentSubpage() == subpageDataEncryption
}

func (s *settingsState) showLocalSecuritySubpage() bool {
	return s.showCredentialStorage() || s.showDataEncryption()
}

func (s *settingsState) refreshLocalSecurity() {
	if s.localSecurity == nil {
		return
	}
	mgr := s.app.accounts
	svc := s.app.matrix
	if mgr == nil && svc == nil {
		s.localSecurity.seq++
		s.localSecurity.loading.Set(false)
		s.localSecurity.details.Set(nil)
		return
	}
	s.localSecurity.seq++
	seq := s.localSecurity.seq
	s.localSecurity.loading.Set(true)
	go func() {
		var details matrix.LocalSecurityDetails
		if mgr != nil {
			details = mgr.LocalSecurityDetails(context.Background())
		} else {
			details = svc.LocalSecurityDetails(context.Background())
		}
		s.cx.Post(func() {
			if seq != s.localSecurity.seq {
				return
			}
			s.localSecurity.loading.Set(false)
			s.localSecurity.details.Set(&details)
		})
	}()
}

// adwSwitchDetailRow renders a split preference row whose left area opens a
// detail page while the trailing switch toggles the setting independently.
func (a *App) adwSwitchDetailRow(cx *core.Scope, title, subtitle func() string, checked, disabled func() bool, onChange func(bool), onOpen func()) core.Node {
	left := core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:       1,
				MinWidth:       core.Pt(0),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(uiPt(52)),
				Padding:        core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(10), Bottom: uiPt(10)},
				Gap:            uiPt(8),
				Hover:          &core.Style{Background: a.roles().Hover},
			}
		},
		OnPress: func(core.PressEvent) { onOpen() },
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(14),
								FontWeight: core.FontWeightMedium,
								Color:      a.roles().Text,
							}
						},
					},
					core.Show{
						When: func() bool { return subtitle != nil && subtitle() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: subtitle,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: uiPt(12),
										Color:    a.roles().TextMuted,
									}
								},
							}
						},
					},
				},
			},
			adwRowTrailingIcon(core.Icon{
				SVG: lucide.ChevronRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
				},
			}),
		},
	}
	divider := core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Width:      core.Pt(1),
				Height:     core.Pt(uiPt(24)),
				Background: a.roles().Border,
				FlexShrink: core.NoShrink,
			}
		},
	}
	right := core.View{
		Style: core.Style{
			Padding:    core.Edges{Left: uiPt(12), Right: uiPt(14), Top: uiPt(10), Bottom: uiPt(10)},
			AlignItems: core.AlignCenter,
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{
			a.adwSwitch(cx, title, checked, disabled, onChange),
		},
	}
	row := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			MinHeight:  core.Pt(uiPt(52)),
		},
		Children: []core.Node{left, divider, right},
	}
	return a.settingsAnchor(cx, title, row, true)
}

func (s *settingsState) credentialStoragePage(cx *core.Scope) core.Node {
	a := s.app
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{core.View{
			Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}},
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					d := s.localSecurity.details.Get()
					if d == nil {
						return core.View{
							Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
							Children: []core.Node{
								nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return a.roles().Accent }},
							},
						}
					}
					children := make([]core.Node, 0, 3)
					if a.accounts != nil {
						children = append(children, a.credentialPassphraseGroup(cx, d))
					}
					children = append(children,
						a.credentialBackendGroup(cx, d.Backend),
						a.credentialAccountsGroup(cx, d.Accounts),
					)
					return core.View{
						Style:    core.Style{Gap: uiPt(18)},
						Children: children,
					}
				}),
			},
		}},
	}
}

func (a *App) credentialPassphraseGroup(cx *core.Scope, d *matrix.LocalSecurityDetails) core.Node {
	chevron := func() core.Node {
		return adwRowTrailingIcon(core.Icon{
			SVG:       lucide.ChevronRight(),
			StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary} },
		})
	}
	lockedOrBusy := d.HasLockedAccounts || d.Migrating
	if !d.PassphraseEnabled {
		var subtitle func() string
		var suffix core.Node
		var onPress func()
		if d.HasLockedAccounts {
			subtitle = func() string { return locales.SettingsSecurityLocalEncryptionLocked(cx) }
		} else if !d.Migrating {
			suffix = chevron()
			onPress = func() { a.passphraseAction.Set(passphraseActionEnable) }
		}
		return a.adwPreferencesGroupFunc(cx,
			func() string { return locales.SettingsSecurityGroupPassphrase(cx) },
			func() string { return locales.SettingsSecurityPassphraseDesc(cx) },
			a.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseSetup(cx) }, subtitle, suffix, onPress),
		)
	}
	var changeSuffix core.Node
	var changePress func()
	if !d.Migrating {
		changeSuffix = chevron()
		changePress = func() { a.passphraseAction.Set(passphraseActionChange) }
	}
	var disableSubtitle func() string
	var disableSuffix core.Node
	var disablePress func()
	switch {
	case !d.Backend.Available:
		disableSubtitle = func() string { return locales.SettingsSecurityLocalEncryptionUnavailable(cx) }
	case d.HasLockedAccounts:
		disableSubtitle = func() string { return locales.SettingsSecurityLocalEncryptionLocked(cx) }
	case !lockedOrBusy:
		disableSuffix = chevron()
		disablePress = func() { a.passphraseAction.Set(passphraseActionDisable) }
	}
	return a.adwPreferencesGroupFunc(cx,
		func() string { return locales.SettingsSecurityGroupPassphrase(cx) },
		func() string { return locales.SettingsSecurityPassphraseDesc(cx) },
		a.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseChange(cx) }, nil, changeSuffix, changePress),
		a.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityPassphraseDisable(cx) }, disableSubtitle, disableSuffix, disablePress),
	)
}

func (a *App) credentialBackendGroup(cx *core.Scope, b secretstore.BackendInfo) core.Node {
	provider := b.Name
	if provider == "" {
		provider = locales.CommonUnavailable(cx)
	}
	rows := []core.Node{
		a.adwActionRowFunc(cx,
			func() string { return locales.SettingsSecurityBackendProvider(cx) },
			func() string { return provider },
			nil, nil),
	}
	if b.Detail != "" {
		detail := b.Detail
		rows = append(rows, a.adwActionRowFunc(cx,
			func() string { return locales.SettingsSecurityBackendStore(cx) },
			func() string { return detail },
			nil, nil))
	}
	if b.Service != "" {
		service := b.Service
		rows = append(rows, a.adwMonoActionRowFunc(cx,
			func() string { return locales.SettingsSecurityBackendService(cx) },
			func() string { return service },
			nil, nil))
	}
	statusFn := func() string {
		if b.Available {
			return locales.SettingsSecurityBackendAvailable(cx)
		}
		return locales.SettingsSecurityBackendUnavailable(cx)
	}
	rows = append(rows, a.adwActionRowFunc(cx,
		func() string { return locales.SettingsSecurityBackendStatus(cx) },
		statusFn,
		nil, nil))
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupBackend(cx) }, nil, rows...)
}

func (a *App) credentialAccountsGroup(cx *core.Scope, accounts []matrix.AccountLocalSecurity) core.Node {
	if len(accounts) == 0 {
		return core.Group{}
	}
	rows := make([]core.Node, 0, len(accounts))
	for _, acc := range accounts {
		title := localSecurityAccountTitle(acc)
		if title == "" {
			title = locales.SettingsSecurityLocalCredentials(cx)
		}
		subtitle := func() string {
			switch {
			case acc.Locked:
				return locales.SettingsSecurityAccountLocked(cx)
			case acc.CredentialProtection == matrix.LocalCredentialProtectionPassphrase:
				return locales.SettingsSecurityAccountPassphrase(cx)
			case acc.CredentialProtection == matrix.LocalCredentialProtectionSystemStorage:
				return locales.SettingsSecurityAccountProtected(cx)
			case acc.HasLegacyKeyFile:
				return locales.SettingsSecurityAccountLegacyFile(cx)
			default:
				return locales.SettingsSecurityLocalCredentialsDisabled(cx)
			}
		}
		rows = append(rows, a.adwActionRowFunc(cx, func() string { return title }, subtitle, nil, nil))
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupAccounts(cx) }, nil, rows...)
}

func (s *settingsState) dataEncryptionPage(cx *core.Scope) core.Node {
	a := s.app
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{core.View{
			Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}},
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					d := s.localSecurity.details.Get()
					if d == nil {
						return core.View{
							Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
							Children: []core.Node{
								nsui.Spinner{Size: uiPt(22), LineWidth: uiPt(2.5), Tint: func() core.Color { return a.roles().Accent }},
							},
						}
					}
					children := []core.Node{
						a.cipherParamsGroup(cx, d),
						a.keyCustodyGroup(cx, d),
					}
					children = append(children, a.accountDatabasesGroups(cx, d.Accounts)...)
					return core.View{
						Style:    core.Style{Gap: uiPt(18)},
						Children: children,
					}
				}),
			},
		}},
	}
}

func (a *App) cipherParamsGroup(cx *core.Scope, d *matrix.LocalSecurityDetails) core.Node {
	if !d.Cipher.Active {
		return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupCipher(cx) }, nil,
			a.adwActionRowFunc(cx,
				func() string { return locales.SettingsSecurityLocalEncryption(cx) },
				func() string { return locales.SettingsSecurityCipherInactive(cx) },
				nil, nil),
		)
	}
	c := d.Cipher
	engine := "SQLCipher"
	if c.Version != "" {
		engine = "SQLCipher " + c.Version
	}
	rows := []core.Node{
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsSecurityCipherEngine(cx) }, func() string { return engine }, nil, nil),
	}
	if c.Algorithm != "" {
		alg := c.Algorithm
		rows = append(rows, a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsSecurityCipherAlgorithm(cx) }, func() string { return alg }, nil, nil))
	}
	if c.PageSize > 0 {
		pageSize := strconv.Itoa(c.PageSize) + " B"
		rows = append(rows, a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsSecurityCipherPageSize(cx) }, func() string { return pageSize }, nil, nil))
	}
	if c.HMACAlgorithm != "" {
		hmacAlg := c.HMACAlgorithm
		rows = append(rows, a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsSecurityCipherHMAC(cx) }, func() string { return hmacAlg }, nil, nil))
	}
	if c.KDFAlgorithm != "" {
		kdf := c.KDFAlgorithm
		if c.KDFIter > 0 {
			kdf = fmt.Sprintf("%s (%d)", c.KDFAlgorithm, c.KDFIter)
		}
		rows = append(rows, a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsSecurityCipherKDF(cx) }, func() string { return kdf }, nil, nil))
	}
	if c.KeyDerivation != "" {
		kd := c.KeyDerivation
		rows = append(rows, a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsSecurityCipherKeyDerivation(cx) }, func() string { return kd }, nil, nil))
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupCipher(cx) }, nil, rows...)
}

func (a *App) keyCustodyGroup(cx *core.Scope, d *matrix.LocalSecurityDetails) core.Node {
	storeLabel := formatBackendSummary(d.Backend)
	if d.PassphraseEnabled {
		storeLabel = locales.SettingsSecurityKeyStorePassphrase(cx)
	} else if storeLabel == "" {
		storeLabel = locales.SettingsSecurityBackendUnavailable(cx)
	}
	rows := []core.Node{
		a.adwActionRowFunc(cx,
			func() string { return locales.SettingsSecurityKeyBackend(cx) },
			func() string { return storeLabel },
			nil, nil),
	}
	multi := len(d.Accounts) > 1
	for _, acc := range d.Accounts {
		rowTitle := func() string { return locales.SettingsSecurityKeyProfile(cx) }
		if multi {
			if name := localSecurityAccountTitle(acc); name != "" {
				rowTitle = func() string { return name }
			}
		}
		switch {
		case d.PassphraseEnabled || acc.CredentialProtection == matrix.LocalCredentialProtectionPassphrase:
			rows = append(rows, a.adwActionRowFunc(cx, rowTitle,
				func() string { return locales.SettingsSecurityKeyPassphrase(cx) },
				nil, nil))
		case acc.SecretProfileID != "":
			profileID := acc.SecretProfileID
			rows = append(rows, a.adwMonoActionRowFunc(cx, rowTitle,
				func() string { return locales.SettingsSecurityKeyProfileValue(cx, profileID) },
				nil, nil))
		case acc.HasLegacyKeyFile:
			rows = append(rows, a.adwActionRowFunc(cx, rowTitle,
				func() string { return locales.SettingsSecurityKeyLegacyFile(cx) },
				nil, nil))
		default:
			rows = append(rows, a.adwActionRowFunc(cx, rowTitle,
				func() string { return locales.SettingsSecurityKeyNone(cx) },
				nil, nil))
		}
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSecurityGroupKeyCustody(cx) }, nil, rows...)
}

func (a *App) accountDatabasesGroups(cx *core.Scope, accounts []matrix.AccountLocalSecurity) []core.Node {
	if len(accounts) == 0 {
		return nil
	}
	multi := len(accounts) > 1
	groups := make([]core.Node, 0, len(accounts))
	for _, acc := range accounts {
		if len(acc.Databases) == 0 {
			continue
		}
		groupTitle := func() string { return locales.SettingsSecurityGroupDatabases(cx) }
		if multi {
			if name := localSecurityAccountTitle(acc); name != "" {
				groupTitle = func() string { return name }
			}
		}
		rows := make([]core.Node, 0, len(acc.Databases))
		for _, dbFile := range acc.Databases {
			name := dbFile.Name
			exists := dbFile.Exists
			encrypted := dbFile.Encrypted
			sizeBytes := dbFile.SizeBytes
			rows = append(rows, a.adwActionRowFunc(cx,
				func() string { return databaseDisplayName(cx, name) },
				func() string {
					if !exists {
						return locales.SettingsSecurityDbMissing(cx)
					}
					status := locales.SettingsSecurityDbPlaintext(cx)
					if encrypted {
						status = locales.SettingsSecurityDbEncrypted(cx)
					}
					return locales.SettingsSecurityDbStatusSize(cx, status, storageSize(sizeBytes))
				},
				nil, nil))
		}
		groups = append(groups, a.adwPreferencesGroupFunc(cx, groupTitle, nil, rows...))
	}
	return groups
}

func formatBackendSummary(b secretstore.BackendInfo) string {
	switch {
	case b.Name != "" && b.Detail != "":
		return b.Name + " (" + b.Detail + ")"
	case b.Name != "":
		return b.Name
	default:
		return ""
	}
}

func localSecurityAccountTitle(acc matrix.AccountLocalSecurity) string {
	switch {
	case acc.DisplayName != "" && acc.UserID != "":
		return acc.DisplayName + " (" + string(acc.UserID) + ")"
	case acc.UserID != "":
		return string(acc.UserID)
	case acc.DisplayName != "":
		return acc.DisplayName
	default:
		return acc.ID
	}
}

func databaseDisplayName(cx *core.Scope, name string) string {
	switch name {
	case "matrix.db":
		return locales.SettingsSecurityDbMatrix(cx)
	case "cache.db":
		return locales.SettingsSecurityDbCache(cx)
	default:
		return name
	}
}
