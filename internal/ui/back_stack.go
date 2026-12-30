// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

type backAction struct {
	run     func()
	preview workspacePreview
}

func (action backAction) take() bool {
	if action.run == nil {
		return false
	}
	action.run()
	return true
}
