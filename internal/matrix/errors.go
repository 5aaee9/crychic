// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"fmt"
	"net/http"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli"
	"crychic/internal/msc"
)

// IgnoredSender recognizes MSC4406 even if the server omits the sender.
func IgnoredSender(err error) (id.UserID, bool) {
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.RespError == nil {
		return "", false
	}
	resp := httpErr.RespError
	if resp.ErrCode != msc.SenderIgnored.Stable && resp.ErrCode != msc.SenderIgnored.Unstable {
		return "", false
	}
	sender, _ := resp.ExtraData["sender"].(string)
	return id.UserID(sender), true
}

var ErrUserLimitExceeded = mautrix.RespError{ErrCode: msc.UserLimitExceeded.ReadForm()}

// Sentinel errors for common client-side failures that the UI localizes.
var (
	ErrGuestAccessForbidden         = errors.New("guest accounts cannot perform this action")
	ErrGuestRegistrationUnsupported = errors.New("this homeserver does not allow guest access")
	ErrNotGuestAccount              = errors.New("current account is not a guest account")
	ErrDuplicateAccount             = errors.New("this account is already signed in")
	ErrAccountNotFound              = errors.New("account not found")
	ErrPendingAccountNotReady       = errors.New("account sign-in is not complete")
	ErrClientUnavailable            = errors.New("client unavailable")
	ErrServiceStopped               = errors.New("account service stopped")
	ErrNoRoomSelected               = errors.New("no room selected")
	ErrCryptoStoreUnavailable       = errors.New("encryption store unavailable")
	ErrAuthEnterHomeserver          = errors.New("enter a homeserver address")
	ErrAuthBrowserUnsupported       = errors.New("homeserver does not support browser login")
	ErrAuthDeviceUnsupported        = errors.New("this homeserver does not support logging in with another device")
	ErrRegisterUnsupported          = errors.New("this homeserver does not allow account registration")
	ErrUsernameInUse                = errors.New("this username is already taken")
	ErrUsernameInvalid              = errors.New("this username is not valid")
	ErrUsernameExclusive            = errors.New("this username is reserved")
	ErrRegisterRateLimited          = errors.New("too many requests, try again later")
	ErrRegisterTokenRequired        = errors.New("enter a registration token")
	ErrRegisterNoSupportedFlow      = errors.New("this homeserver requires a registration step that is not supported")
	ErrNotLoggedIn                  = errors.New("not logged in")
	ErrVerifyInProgress             = errors.New("a verification is already in progress")
	ErrVerifyNoRequest              = errors.New("no verification request to accept")
	ErrVerifyNothingConfirm         = errors.New("nothing to confirm")
	ErrVerifyEmojiUnavailable       = errors.New("emoji comparison is not available")
	ErrNotifyRulesNotLoaded         = errors.New("notification rules not loaded yet")
	ErrNotifyKeywordSlash           = errors.New("keywords cannot contain slashes")
	ErrReportUnsupported            = errors.New("this homeserver does not support this kind of report")
	ErrInviteBlocked                = errors.New("this user has blocked room invites")
	ErrInvalidTimeZone              = errors.New("invalid time zone")
	ErrBioUnsupported               = errors.New("this homeserver does not support profile biographies")
	ErrTimeZoneUnsupported          = errors.New("this homeserver does not support profile time zones")
	ErrBannerUnsupported            = errors.New("this homeserver does not support profile banners")
	ErrMediaTooLarge                = errors.New("file is larger than the media cache allows")
	ErrImageTooLarge                = errors.New("picture has too many pixels to show")
	ErrMediaBackoff                 = errors.New("media fetch in backoff")
	ErrIgnoreSelf                   = errors.New("you cannot ignore yourself")
	ErrDirectoryTimeout             = errors.New("the room directory did not respond")
	// ErrCannotLeaveServerNoticeRoom maps M_CANNOT_LEAVE_SERVER_NOTICE_ROOM.
	ErrCannotLeaveServerNoticeRoom = errors.New("the server notices room cannot be left")
	ErrJumpDateNoMessages          = errors.New("no messages found around this date")
	ErrJumpDateUnsupported         = errors.New("this homeserver does not support jumping to a date")
	// ErrNothingToRepeat means /fudu found no repeatable m.text or m.sticker message.
	ErrNothingToRepeat = errors.New("no message to repeat")
	// ErrCannotForward means a message is not one MSC4553 can forward: not
	// a message or sticker, still sending, redacted, undecryptable, or with
	// content invalid for its type.
	ErrCannotForward = errors.New("this message cannot be forwarded")
	// ErrForwardTooLarge means a forward would exceed the event size limit.
	ErrForwardTooLarge = errors.New("the forwarded message is too large to send")
	ErrGalleryTooLarge = errors.New("the gallery is too large to send")
	ErrInvalidGallery  = errors.New("the gallery contains invalid attachments")
	// ErrRecoverySecretsMissing means this device lacks a secret that the
	// recovery key must store, such as the master cross-signing key.
	ErrRecoverySecretsMissing = errors.New("this device does not have all encryption keys")
	// ErrDelayedEventsUnsupported means the homeserver cannot schedule events.
	ErrDelayedEventsUnsupported = errors.New("this homeserver does not support sending messages later")
	// ErrDelayTooLarge means the delay is over the homeserver's limit.
	ErrDelayTooLarge = errors.New("this homeserver does not allow sending that far ahead")
	// ErrTooManyScheduled means the account already has as many scheduled
	// events as the homeserver allows.
	ErrTooManyScheduled = errors.New("too many messages are already scheduled")
	// ErrDelayedEventNotFound means the homeserver no longer knows the
	// delayed event: it was never scheduled by this account, or its record
	// has expired.
	ErrDelayedEventNotFound = errors.New("the scheduled message no longer exists")
	// ErrDelayedEventFinalised means the delayed event was already sent or
	// cancelled, so the action conflicts with what happened to it.
	ErrDelayedEventFinalised = errors.New("the scheduled message was already sent or cancelled")
	// ErrScheduleTimePassed means the time to send a message later is not
	// in the future.
	ErrScheduleTimePassed = errors.New("the time to send has already passed")
	// ErrStickyUnsupported means the homeserver does not advertise MSC4354
	// sticky events.
	ErrStickyUnsupported = errors.New("this homeserver does not support sticky events")
	// ErrInvalidStickyDuration means a sticky event was asked to stay sticky
	// for no time at all.
	ErrInvalidStickyDuration = errors.New("a sticky event must stay sticky for a positive duration")
	// ErrPollNotFound means an event is no poll, or the poll was deleted.
	ErrPollNotFound = errors.New("the poll is no longer available")
	// ErrPollSending means a poll cannot take votes before it is sent.
	ErrPollSending = errors.New("the poll is still sending")
	// ErrPollEnded means a poll has ended and takes no more votes.
	ErrPollEnded = errors.New("the poll has ended")
	// ErrCannotEndPoll means only the poll's sender or a user who can
	// delete others' messages may end it.
	ErrCannotEndPoll = errors.New("you cannot end this poll")
	// ErrInvalidPoll means a poll needs a question and 2 to 20 answers.
	ErrInvalidPoll = errors.New("a poll needs a question and at least two answers")
)

// isEndpointUnsupported reports whether err means the homeserver does not
// implement the endpoint: M_UNRECOGNIZED, or a 404 without errcode from a
// reverse proxy or an old server. extraStatuses adds more bare statuses that
// mean the same thing for a particular endpoint.
func isEndpointUnsupported(err error, extraStatuses ...int) bool {
	if errors.Is(err, mautrix.MUnrecognized) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || (httpErr.RespError != nil && httpErr.RespError.ErrCode != "") {
		return false
	}
	if httpErr.IsStatus(http.StatusNotFound) {
		return true
	}
	for _, status := range extraStatuses {
		if httpErr.IsStatus(status) {
			return true
		}
	}
	return false
}

// UploadTooLargeError reports a file over the upload size limit, detected
// before any bytes are sent.
type UploadTooLargeError struct {
	Size  int64
	Limit int64
}

func (e *UploadTooLargeError) Error() string {
	return fmt.Sprintf("file is %d bytes, over the %d byte upload limit", e.Size, e.Limit)
}

// AuthServerErrorKind classifies structured homeserver discovery errors.
type AuthServerErrorKind uint8

const (
	AuthServerUnreachable AuthServerErrorKind = iota + 1
	AuthServerNoLoginMethod
)

// AuthServerError wraps a homeserver-specific discovery failure with its server name.
type AuthServerError struct {
	Kind   AuthServerErrorKind
	Server string
	Err    error
}

func (e *AuthServerError) Error() string {
	switch e.Kind {
	case AuthServerUnreachable:
		if e.Err != nil {
			return fmt.Sprintf("could not reach %s: %v", e.Server, e.Err)
		}
		return fmt.Sprintf("could not reach %s", e.Server)
	case AuthServerNoLoginMethod:
		return fmt.Sprintf("%s does not advertise any supported login method", e.Server)
	default:
		if e.Err != nil {
			return e.Err.Error()
		}
		return e.Server
	}
}

func (e *AuthServerError) Unwrap() error { return e.Err }

// CommandErrorKind classifies structured slash-command errors.
type CommandErrorKind uint8

const (
	CmdErrUsage CommandErrorKind = iota + 1
	CmdErrUnknown
	CmdErrRawMsgJSON
)

// CommandError reports a slash command parsing or usage failure.
type CommandError struct {
	Kind CommandErrorKind
	Cmd  string
	Err  error
}

func (e *CommandError) Error() string {
	switch e.Kind {
	case CmdErrUsage:
		return fmt.Sprintf("usage: /%s", e.Cmd)
	case CmdErrUnknown:
		return fmt.Sprintf("unknown command /%s (use // to send a literal slash)", e.Cmd)
	case CmdErrRawMsgJSON:
		if e.Err != nil {
			return fmt.Sprintf("/rawmsg expects a JSON object: %v", e.Err)
		}
		return "/rawmsg expects a JSON object"
	default:
		if e.Err != nil {
			return e.Err.Error()
		}
		return e.Cmd
	}
}

func (e *CommandError) Unwrap() error { return e.Err }

// IsForbidden reports whether err is a Matrix M_FORBIDDEN error.
func IsForbidden(err error) bool {
	return errors.Is(err, mautrix.MForbidden)
}

type UserLimit struct {
	InfoURI    string
	CanUpgrade bool
}

// UserLimitError represents an M_USER_LIMIT_EXCEEDED error with structured details.
type UserLimitError struct {
	InfoURI    string
	CanUpgrade bool
}

func (e UserLimitError) Error() string { return ErrUserLimitExceeded.Error() }

func (e UserLimitError) Unwrap() error { return ErrUserLimitExceeded }

func UserLimitDetails(err error) UserLimit {
	var limitErr UserLimitError
	if errors.As(err, &limitErr) {
		return UserLimit{InfoURI: limitErr.InfoURI, CanUpgrade: limitErr.CanUpgrade}
	}
	var resp mautrix.RespError
	var ptr *mautrix.RespError
	if errors.As(err, &ptr) && ptr != nil {
		resp = *ptr
	} else if !errors.As(err, &resp) {
		return UserLimit{}
	}
	if resp.ErrCode != ErrUserLimitExceeded.ErrCode {
		return UserLimit{}
	}
	uri, _ := resp.ExtraData["info_uri"].(string)
	upgrade, _ := resp.ExtraData["can_upgrade"].(bool)
	return UserLimit{InfoURI: uri, CanUpgrade: upgrade}
}

func IsGuestAccessForbidden(err error) bool {
	var he mautrix.HTTPError
	return errors.Is(err, ErrGuestAccessForbidden) || errors.Is(err, hicli.MGuestAccessForbidden) || errors.As(err, &he) && he.RespError != nil && he.RespError.ErrCode == hicli.MGuestAccessForbidden.ErrCode
}

func classifyGuestError(err error) error {
	if IsGuestAccessForbidden(err) {
		return fmt.Errorf("%w: %w", ErrGuestAccessForbidden, err)
	}
	return err
}
