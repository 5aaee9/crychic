// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android

// Package sysprop reads Android system properties through bionic.
package sysprop

import (
	"runtime/cgo"
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

type bionic struct {
	find     func(name string) uintptr
	read     func(pi, callback uintptr, cookie cgo.Handle)
	callback uintptr
}

var libc = sync.OnceValue(func() *bionic {
	h, err := purego.Dlopen("libc.so", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	b := &bionic{callback: purego.NewCallback(storeValue)}
	purego.RegisterLibFunc(&b.find, h, "__system_property_find")
	purego.RegisterLibFunc(&b.read, h, "__system_property_read_callback")
	return b
})

// Get returns the value of the system property name, or "" when it is unset.
func Get(name string) string {
	b := libc()
	if b == nil {
		return ""
	}
	pi := b.find(name)
	if pi == 0 {
		return ""
	}
	var value string
	cookie := cgo.NewHandle(&value)
	defer cookie.Delete()
	b.read(pi, b.callback, cookie)
	return value
}

// storeValue is __system_property_read_callback's callback, which bionic
// calls before the read returns.
func storeValue(cookie cgo.Handle, _, value *byte, _ uint32) {
	*cookie.Value().(*string) = unix.BytePtrToString(value)
}
