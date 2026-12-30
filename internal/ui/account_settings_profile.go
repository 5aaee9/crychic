// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// timeZoneStatusWidth fits the widest 12-hour preview, "12:30 PM · UTC+12:45",
// at 11.5pt, and stays fixed so errors replacing the preview never resize the input.
const timeZoneStatusWidth = 140

// Profile drafts and pending requests belong to the dialog, so switching
// sections can unmount the profile view without losing edits.
type settingsProfile struct {
	app *App
	cx  *core.Scope

	editingName      *core.Signal[bool]
	displayNameInput *core.Signal[string]
	savingName       *core.Signal[bool]
	statusInput      *core.Signal[string]
	savingStatus     *core.Signal[bool]
	timeZoneInput    *core.Signal[string]
	savingTimeZone   *core.Signal[bool]
	timeZoneErr      *core.Signal[string]
	timeZoneDirty    bool
	timeZoneRefresh  *scopedOp
	bioInput         *core.Signal[mxrich.Draft]
	savingBio        *core.Signal[bool]
	bioErr           *core.Signal[string]
	bioDirty         bool
	bioRefresh       *scopedOp
	pronounsInput    *core.Signal[string]
	savingPronouns   *core.Signal[bool]
	pronounsErr      *core.Signal[string]
	pronounsDirty    bool
	pronounsRefresh  *scopedOp
	uploadingAvatar  *core.Signal[bool]
	uploadingBanner  *core.Signal[bool]
}

func newSettingsProfile(cx *core.Scope, a *App) settingsProfile {
	return settingsProfile{
		app:              a,
		cx:               cx,
		editingName:      core.NewSignal(cx, false),
		displayNameInput: core.NewSignal(cx, ""),
		savingName:       core.NewSignal(cx, false),
		statusInput:      core.NewSignal(cx, ""),
		savingStatus:     core.NewSignal(cx, false),
		timeZoneInput:    core.NewSignal(cx, ""),
		savingTimeZone:   core.NewSignal(cx, false),
		timeZoneErr:      core.NewSignal(cx, ""),
		timeZoneRefresh:  newScopedOp(cx),
		bioInput:         core.NewSignal(cx, mxrich.Draft{}),
		savingBio:        core.NewSignal(cx, false),
		bioErr:           core.NewSignal(cx, ""),
		bioRefresh:       newScopedOp(cx),
		pronounsInput:    core.NewSignal(cx, ""),
		savingPronouns:   core.NewSignal(cx, false),
		pronounsErr:      core.NewSignal(cx, ""),
		pronounsRefresh:  newScopedOp(cx),
		uploadingAvatar:  core.NewSignal(cx, false),
		uploadingBanner:  core.NewSignal(cx, false),
	}
}

func (s *settingsProfile) openProfile() {
	s.editingName.Set(false)
	s.syncProfileInputs()
	s.refreshOwnTimeZone()
	s.refreshOwnBio()
	s.refreshOwnPronouns()
	s.refreshOwnBanner()
}

func (s *settingsProfile) closeProfile() {
	s.editingName.Set(false)
	s.timeZoneErr.Set("")
	s.timeZoneDirty = false
	s.pronounsErr.Set("")
	s.pronounsDirty = false
}

func (s *settingsProfile) accountSnapshot() state.AccountState {
	return readAccount(s.app, func(st *state.Store) state.AccountState {
		acc := st.Account
		acc.IgnoredUsers = nil
		acc.RecentEmoji = nil
		return acc
	})
}

func (s *settingsProfile) serverCaps() matrix.ServerCapabilities {
	s.app.observeService()
	caps := s.app.serverCapabilities()
	if s.app.isGuestAccount() {
		caps.CanSetDisplayName = false
		caps.CanSetAvatar = false
		caps.CanSetBanner = false
		caps.CanSetBio = false
		caps.CanSetPronouns = false
		caps.CanSetTimeZone = false
		caps.CanChangePassword = false
		caps.CanChangeThreePIDs = false
		caps.CanGetLoginToken = false
	}
	return caps
}

func (s *settingsProfile) ownStatus() string {
	s.app.observeAccountState()
	return readPresence(s.app, func(st *state.Store) string { return st.StatusMessages[st.Account.UserID] })
}

func (s *settingsProfile) ownTimeZone() string {
	tz := s.accountSnapshot().TimeZone
	if _, ok := matrix.ParseTimeZone(tz); !ok {
		return ""
	}
	return tz
}

func (s *settingsProfile) ownBio() string {
	return s.accountSnapshot().Bio
}

func (s *settingsProfile) ownBioDraft() mxrich.Draft {
	acc := s.accountSnapshot()
	if strings.TrimSpace(acc.Bio) != "" {
		return mxrich.MarkdownDraft(strings.TrimSpace(acc.Bio))
	}
	if strings.TrimSpace(acc.BioHTML) != "" {
		if doc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), "", acc.BioHTML); err == nil && doc != nil {
			return mxrich.RichDraft(doc)
		}
	}
	return mxrich.Draft{}
}

func (s *settingsProfile) ownPronouns() string {
	return matrix.CleanPronounsSummary(s.accountSnapshot().Pronouns)
}

func (s *settingsProfile) syncProfileInputs() {
	var name, status, tz, bio, pronouns string
	s.app.observePresence()
	withAccountStore(s.app, func(st *state.Store) {
		name = st.Account.DisplayName
		status = st.StatusMessages[st.Account.UserID]
		if _, ok := matrix.ParseTimeZone(st.Account.TimeZone); ok {
			tz = st.Account.TimeZone
		}
		bio = st.Account.Bio
		pronouns = matrix.CleanPronounsSummary(st.Account.Pronouns)
	})
	s.displayNameInput.Set(name)
	s.statusInput.Set(status)
	s.timeZoneInput.Set(tz)
	s.timeZoneErr.Set("")
	s.timeZoneDirty = false
	s.bioInput.Set(mxrich.MarkdownDraft(bio))
	s.bioErr.Set("")
	s.bioDirty = false
	s.pronounsInput.Set(pronouns)
	s.pronounsErr.Set("")
	s.pronounsDirty = false
}

func (s *settingsProfile) refreshOwnTimeZone() {
	svc := s.app.matrix
	get := s.app.getOwnTimeZoneFn
	if get == nil && svc != nil {
		get = svc.GetOwnTimeZone
	}
	current := s.app.sameMatrix(svc)
	startScopedOp(s.timeZoneRefresh, 0, get, func(tz string, err error) {
		if err != nil || !current() || !s.app.settingsOpen.GetUntracked() || s.timeZoneDirty || s.savingTimeZone.GetUntracked() {
			return
		}
		if _, ok := matrix.ParseTimeZone(tz); !ok {
			tz = ""
		}
		s.timeZoneInput.Set(tz)
	})
}

func (s *settingsProfile) refreshOwnBio() {
	svc := s.app.matrix
	if svc == nil {
		return
	}
	current := s.app.sameMatrix(svc)
	startScopedOp(s.bioRefresh, 0, svc.GetOwnBio, func(bio matrix.UserBio, err error) {
		if err != nil || !current() || !s.app.settingsOpen.GetUntracked() || s.bioDirty || s.savingBio.GetUntracked() {
			return
		}
		var next mxrich.Draft
		if bio.EditSource != "" {
			next = mxrich.MarkdownDraft(bio.EditSource)
		} else if strings.TrimSpace(bio.PlainText) != "" || strings.TrimSpace(bio.HTML) != "" {
			if doc, decErr := mxrich.DecodeMatrix(mxrich.MessageSchema(), bio.PlainText, bio.HTML); decErr == nil && doc != nil {
				next = mxrich.RichDraft(doc)
			} else {
				next = mxrich.MarkdownDraft(bio.PlainText)
			}
		}
		s.bioInput.Set(next)
	})
}

func (s *settingsProfile) refreshOwnPronouns() {
	svc := s.app.matrix
	if svc == nil {
		return
	}
	current := s.app.sameMatrix(svc)
	startScopedOp(s.pronounsRefresh, 0, svc.GetOwnPronouns, func(pronouns string, err error) {
		if err != nil || !current() || !s.app.settingsOpen.GetUntracked() || s.pronounsDirty || s.savingPronouns.GetUntracked() {
			return
		}
		s.pronounsInput.Set(matrix.CleanPronounsSummary(pronouns))
	})
}

func (s *settingsProfile) startEditName() {
	if !s.serverCaps().CanSetDisplayName {
		return
	}
	s.syncProfileInputs()
	s.editingName.Set(true)
}

func (s *settingsProfile) cancelEditName() {
	s.editingName.Set(false)
	s.syncProfileInputs()
}

func (s *settingsProfile) hasNameChanges() bool {
	cur := s.accountSnapshot().DisplayName
	next := strings.TrimSpace(s.displayNameInput.Get())
	return next != cur
}

func (s *settingsProfile) saveDisplayName() {
	if s.savingName.Get() || s.app.matrix == nil {
		return
	}
	next := strings.TrimSpace(s.displayNameInput.Get())
	if next == s.accountSnapshot().DisplayName {
		s.editingName.Set(false)
		return
	}
	s.app.runMatrixOp(s.cx, matrixOp{
		Busy: s.savingName,
		Work: func(ctx context.Context, svc *matrix.Service) error {
			return svc.SetOwnDisplayName(ctx, next)
		},
		ErrToast: locales.SettingsUpdateNameFailed,
		OnOK: func() {
			s.editingName.Set(false)
			s.app.showToast(locales.SettingsNameUpdated(s.cx))
		},
	})
}

func (s *settingsProfile) saveStatus(next string) {
	if s.savingStatus.Get() || s.app.matrix == nil {
		return
	}
	next = strings.TrimSpace(next)
	if next == s.ownStatus() {
		s.statusInput.Set(next)
		return
	}
	s.app.runMatrixOp(s.cx, matrixOp{
		Busy: s.savingStatus,
		Work: func(ctx context.Context, svc *matrix.Service) error {
			presence := svc.Presence()
			if presence == nil {
				return mxerr.ErrClientUnavailable
			}
			return presence.SetStatusMessage(ctx, next)
		},
		ErrToast: locales.SettingsUpdateStatusFailed,
		OnOK: func() {
			s.statusInput.Set(next)
			if next == "" {
				s.app.showToast(locales.SettingsStatusCleared(s.cx))
			} else {
				s.app.showToast(locales.SettingsStatusUpdated(s.cx))
			}
		},
	})
}

func (s *settingsProfile) saveTimeZone(raw string) {
	svc := s.app.matrix
	set := s.app.setOwnTimeZoneFn
	if set == nil && svc != nil {
		set = svc.SetOwnTimeZone
	}
	if set == nil || s.savingTimeZone.GetUntracked() {
		return
	}
	next := strings.TrimSpace(raw)
	if next != "" {
		if _, ok := matrix.ParseTimeZone(next); !ok {
			s.timeZoneErr.Set(locales.ErrInvalidTimeZone(s.cx))
			return
		}
	}
	s.timeZoneErr.Set("")
	if next == s.ownTimeZone() {
		s.timeZoneInput.Set(next)
		s.timeZoneDirty = false
		return
	}
	runScopedOp(s.cx, scopedOpOptions{
		Busy:  s.savingTimeZone,
		Guard: s.app.sameMatrix(svc),
		Work:  func(ctx context.Context) error { return set(ctx, next) },
		OnDone: func(err error) {
			if err != nil {
				s.timeZoneErr.Set(s.app.inlineMatrixError(locales.For(s.cx), err))
				return
			}
			s.timeZoneRefresh.Cancel()
			s.timeZoneInput.Set(next)
			s.timeZoneErr.Set("")
			s.timeZoneDirty = false
			if next == "" {
				s.app.showToast(locales.SettingsTimeZoneCleared(s.cx))
			} else {
				s.app.showToast(locales.SettingsTimeZoneUpdated(s.cx))
			}
		},
	})
}

func (s *settingsProfile) saveBio(raw mxrich.Draft) {
	svc := s.app.matrix
	set := s.app.setOwnBioFn
	if set == nil && svc != nil {
		set = svc.SetOwnBio
	}
	if set == nil || s.savingBio.GetUntracked() {
		return
	}
	next := raw.Trimmed()
	s.bioErr.Set("")
	if next.Equal(s.ownBioDraft()) {
		s.bioInput.Set(next)
		s.bioDirty = false
		return
	}
	runScopedOp(s.cx, scopedOpOptions{
		Busy:  s.savingBio,
		Guard: s.app.sameMatrix(svc),
		Work:  func(ctx context.Context) error { return set(ctx, next) },
		OnDone: func(err error) {
			if err != nil {
				s.bioErr.Set(s.app.inlineMatrixError(locales.For(s.cx), err))
				return
			}
			s.bioRefresh.Cancel()
			s.bioInput.Set(next)
			s.bioErr.Set("")
			s.bioDirty = false
			if next.IsBlank() {
				s.app.showToast(locales.SettingsBioCleared(s.cx))
			} else {
				s.app.showToast(locales.SettingsBioUpdated(s.cx))
			}
		},
	})
}

func (s *settingsProfile) savePronouns(raw string) {
	svc := s.app.matrix
	set := s.app.setOwnPronounsFn
	if set == nil && svc != nil {
		set = svc.SetOwnPronouns
	}
	if set == nil || s.savingPronouns.GetUntracked() {
		return
	}
	next := strings.TrimSpace(raw)
	s.pronounsErr.Set("")
	if next != "" {
		if err := matrix.ValidatePronouns(next); err != nil {
			s.pronounsErr.Set(formatMatrixError(locales.For(s.cx), err))
			return
		}
		next = matrix.CleanPronounsSummary(next)
	}
	if next == "" && s.ownPronouns() == "" {
		s.pronounsInput.Set("")
		s.pronounsDirty = false
		return
	}
	runScopedOp(s.cx, scopedOpOptions{
		Busy:  s.savingPronouns,
		Guard: s.app.sameMatrix(svc),
		Work:  func(ctx context.Context) error { return set(ctx, next) },
		OnDone: func(err error) {
			if err != nil {
				s.pronounsErr.Set(s.app.inlineMatrixError(locales.For(s.cx), err))
				return
			}
			s.pronounsRefresh.Cancel()
			s.pronounsInput.Set(next)
			s.pronounsErr.Set("")
			s.pronounsDirty = false
			if next == "" {
				s.app.showToast(locales.SettingsPronounsCleared(s.cx))
			} else {
				s.app.showToast(locales.SettingsPronounsUpdated(s.cx))
			}
		},
	})
}

func (s *settingsProfile) useSystemTimeZone() {
	sysTZ := s.app.detectSystemTimeZone()
	if sysTZ == "" {
		return
	}
	s.timeZoneDirty = true
	s.timeZoneInput.Set(sysTZ)
	s.saveTimeZone(sysTZ)
}

func (s *settingsProfile) presenceModeOption(label func() string, mode config.PresenceMode) adwToggleOption {
	return adwToggleOption{
		LabelFunc: label,
		Active:    func() bool { return s.app.presenceMode.Get() == mode },
		OnPress:   func() { s.app.setPresencePrefs(mode, s.app.autoAwayMinutes.Get()) },
	}
}

func (s *settingsProfile) pickAvatar() {
	if s.serverCaps().CanSetAvatar {
		s.pickProfileImage(s.uploadingAvatar, locales.SettingsChooseAvatarTitle(s.cx),
			(*matrix.Service).SetOwnAvatar, locales.SettingsUpdateAvatarFailed, locales.SettingsAvatarUpdated)
	}
}

func (s *settingsProfile) pickProfileImage(
	busy *core.Signal[bool], title string,
	upload func(*matrix.Service, context.Context, string, string, string) error,
	failed func(*core.Scope, string) string, updated func(*core.Scope) string,
) {
	if s.app.matrix == nil || busy.GetUntracked() || s.cx.Disposed() {
		return
	}
	current := s.app.sameMatrix(s.app.matrix)
	pickImageFiles(s.cx, title, locales.CommonSelect(s.cx), func(files []core.File, err error) {
		active := !s.cx.Disposed() && current()
		if err != nil && active {
			s.app.showErrorToast(err, failed(s.cx, formatMatrixError(locales.For(s.cx), err)))
		}
		if len(files) == 0 || files[0].Path == "" {
			return
		}
		file := files[0]
		if err != nil || !active || !s.app.runMatrixOp(s.cx, matrixOp{
			Busy: busy,
			Work: func(ctx context.Context, svc *matrix.Service) error {
				defer removePickedFile(file)
				return upload(svc, ctx, file.Path, file.Name, file.MIME)
			},
			ErrToast: failed,
			OnOK:     func() { s.app.showToast(updated(s.cx)) },
		}) {
			removePickedFile(file)
		}
	})
}

func (s *settingsProfile) clearAvatar() {
	s.app.runMatrixOp(s.cx, matrixOp{
		Busy:     s.uploadingAvatar,
		Work:     func(ctx context.Context, svc *matrix.Service) error { return svc.ClearOwnAvatar(ctx) },
		ErrToast: locales.SettingsRemoveAvatarFailed,
		OnOK:     func() { s.app.showToast(locales.SettingsAvatarRemoved(s.cx)) },
	})
}

// refreshOwnBanner fetches the account's profile banner into the store.
func (s *settingsProfile) refreshOwnBanner() {
	if s.app.matrix == nil {
		return
	}
	uid := s.accountSnapshot().UserID
	s.app.runMatrixOp(s.cx, matrixOp{
		CancelOnDispose: true,
		Work: func(ctx context.Context, svc *matrix.Service) error {
			_, err := svc.GetUserBanner(ctx, uid)
			return err
		},
	})
}

func (s *settingsProfile) pickBanner() {
	if s.serverCaps().CanSetBanner {
		s.pickProfileImage(s.uploadingBanner, locales.SettingsChooseBannerTitle(s.cx),
			(*matrix.Service).SetOwnBanner, locales.SettingsUpdateBannerFailed, locales.SettingsBannerUpdated)
	}
}

func (s *settingsProfile) clearBanner() {
	s.app.runMatrixOp(s.cx, matrixOp{
		Busy:     s.uploadingBanner,
		Work:     func(ctx context.Context, svc *matrix.Service) error { return svc.ClearOwnBanner(ctx) },
		ErrToast: locales.SettingsRemoveBannerFailed,
		OnOK:     func() { s.app.showToast(locales.SettingsBannerRemoved(s.cx)) },
	})
}
