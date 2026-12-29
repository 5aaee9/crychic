// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/msc"
	"encoding/json/jsontext"

	"context"
	"encoding/json/v2"
	"errors"
	"net/http"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

const (
	invitePermissionActionBlock = "block"
)

var (
	accountDataInvitePermissionConfig = event.Type{
		Type:  msc.InvitePermissionConfig.ReadForm(),
		Class: event.AccountDataEventType,
	}
	// mInviteBlocked matches the Matrix v1.18 (MSC4380) error returned when
	// inviting a user who blocks room invites.
	mInviteBlocked = mautrix.RespError{
		ErrCode:    msc.InviteBlocked.ReadForm(),
		StatusCode: http.StatusForbidden,
	}
)

// parseInvitePermissionConfig reports whether m.invite_permission_config
// blocks all incoming room invites. Per Matrix v1.18, only "block" enables
// blocking; missing, invalid, or unsupported values allow invites as normal.
func parseInvitePermissionConfig(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	var obj map[string]jsontext.Value
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	rawAction, ok := obj["default_action"]
	if !ok {
		return false
	}
	var action string
	if err := json.Unmarshal(rawAction, &action); err != nil {
		return false
	}
	return action == invitePermissionActionBlock
}

// buildInvitePermissionConfig updates m.invite_permission_config while
// preserving any unknown top-level JSON fields for forward compatibility.
// Disabling removes default_action completely instead of setting "" or null.
func buildInvitePermissionConfig(existing []byte, block bool) map[string]jsontext.Value {
	content := make(map[string]jsontext.Value)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil || content == nil {
			content = make(map[string]jsontext.Value)
		}
	}
	if block {
		content["default_action"] = jsontext.Value(`"block"`)
	} else {
		delete(content, "default_action")
	}
	return content
}

func applyInvitePermissionConfigLocked(st *state.Store, accountData map[event.Type]*database.AccountData) bool {
	for t, ad := range accountData {
		if t.Type != msc.InvitePermissionConfig.ReadForm() {
			continue
		}
		blocked := ad != nil && parseInvitePermissionConfig(ad.Content)
		if st.Account.BlockInvites != blocked {
			st.Account.BlockInvites = blocked
			return true
		}
		return false
	}
	return false
}

func (s *Service) loadInvitePermissionConfig(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" {
		return
	}
	ad, err := s.client.DB.AccountData.GetGlobal(ctx, s.client.Account.UserID, accountDataInvitePermissionConfig)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read invite permission config from local DB")
		return
	}
	blocked := ad != nil && parseInvitePermissionConfig(ad.Content)
	if s.store != nil {
		s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
			st.Account.BlockInvites = blocked
		})
	}
}

// SetBlockInvites updates the account's m.invite_permission_config global
// account data (MSC4380) to block or allow incoming room invites from all users.
func (s *Service) SetBlockInvites(ctx context.Context, block bool) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	s.invitePermMu.Lock()
	defer s.invitePermMu.Unlock()

	err := s.updateAccountData(ctx, msc.InvitePermissionConfig.WriteForm(), func(existing jsontext.Value) (any, bool, error) {
		return buildInvitePermissionConfig(existing, block), true, nil
	})
	if err != nil {
		return err
	}
	if s.store != nil {
		s.store.WithDomainLock(state.DomainAccount, func(st *state.Store) {
			st.Account.BlockInvites = block
		})
	}
	s.notify()
	return nil
}

// IsInviteBlockedError reports whether err is a Matrix M_INVITE_BLOCKED error
// (or the mapped ErrInviteBlocked sentinel).
func IsInviteBlockedError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrInviteBlocked) || errors.Is(err, mInviteBlocked) {
		return true
	}
	var respErr mautrix.RespError
	if errors.As(err, &respErr) && respErr.ErrCode == mInviteBlocked.ErrCode {
		return true
	}
	var respErrPtr *mautrix.RespError
	if errors.As(err, &respErrPtr) && respErrPtr != nil && respErrPtr.ErrCode == mInviteBlocked.ErrCode {
		return true
	}
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.RespError != nil && httpErr.RespError.ErrCode == mInviteBlocked.ErrCode {
		return true
	}
	return false
}

func classifyInviteError(err error) error {
	if err == nil {
		return nil
	}
	if IsInviteBlockedError(err) {
		return ErrInviteBlocked
	}
	return err
}
