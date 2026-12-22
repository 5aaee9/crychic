// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package connstate names the connection states and problems shown to users.
package connstate

// State is the account's connection as the user sees it.
type State uint8

const (
	Initializing State = iota
	Connecting
	CatchingUp
	Online
	Offline
	ServerError
	AccountError
	LocalError
)

// Trouble reports whether the state needs the user's attention.
func (c State) Trouble() bool {
	return c == Offline || c == ServerError || c == AccountError || c == LocalError
}

// Problem narrows a failing state down to its cause.
type Problem uint8

const (
	ProblemNone Problem = iota
	ProblemNoNetwork
	ProblemTimeout
	ProblemCertificate
	ProblemRateLimited
	ProblemServerDown
	ProblemSessionEnded
	ProblemAccountLocked
	ProblemAccountSuspended
	ProblemUnknown
	ProblemProxy
	ProblemLocal
)

// Failure keeps the connection state and cause together across sync events.
type Failure struct {
	State   State
	Problem Problem
}
