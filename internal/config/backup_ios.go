// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build ios

package config

import (
	"fmt"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/nsgo-dev/nsgo/apple"
)

// ExcludeFromBackup keeps d's databases, settings and logs out of iCloud and
// computer backups, as allow_backup does on Android. iOS never backs up caches.
func ExcludeFromBackup(d Dirs) error {
	if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		return err
	}
	for _, dir := range []string{d.Config, d.Data} {
		if !excludeFromBackup(dir) {
			return fmt.Errorf("the system refused to exclude %s", dir)
		}
	}
	return nil
}

func excludeFromBackup(dir string) (ok bool) {
	apple.WithAutoreleasePool(func() {
		str := func(s string) objc.ID {
			return objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), s)
		}
		url := objc.ID(objc.GetClass("NSURL")).Send(objc.RegisterName("fileURLWithPath:isDirectory:"), str(dir), true)
		yes := objc.ID(objc.GetClass("NSNumber")).Send(objc.RegisterName("numberWithBool:"), true)
		ok = objc.Send[bool](url, objc.RegisterName("setResourceValue:forKey:error:"), yes, str("NSURLIsExcludedFromBackupKey"), uintptr(0))
	})
	return ok
}
