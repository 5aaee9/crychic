// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux && !darwin && !windows

package memstat

func readProcessMemory() ProcessMemory { return ProcessMemory{} }

func trimNativeHeap() bool { return false }
