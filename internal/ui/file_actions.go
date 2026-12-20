// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"mime"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

// isMobilePlatform reports whether cx is running on Android or iOS.
func isMobilePlatform(cx *core.Scope) bool {
	if cx == nil {
		return false
	}
	switch cx.Env().OS() {
	case core.OSAndroid, core.OSIOS:
		return true
	}
	return false
}

func (a *App) mobilePlatform() bool {
	return isMobilePlatform(a.chatRootScope())
}

// savedToastName names a saved file in a toast. Platforms whose save
// dialog returns no local path, such as Android, use the suggested name.
func savedToastName(path, fallback string) string {
	usable := func(name string) bool {
		return name != "" && name != "." && name != string(filepath.Separator)
	}
	if filepath.IsAbs(path) {
		if base := filepath.Base(path); usable(base) {
			return base
		}
	}
	if fallback != "" {
		if base := filepath.Base(fallback); usable(base) {
			return base
		}
	}
	return fallback
}

func (a *App) showSaveResult(cx *core.Scope, saved bool, path, name string, err error) {
	switch {
	case err != nil:
		a.showErrorToast(err, locales.DlSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
	case saved:
		a.showToast(locales.DlSavedToast(cx, savedToastName(path, name)))
	}
}

// photoSaveMIME reports the image media type to save through the system
// photo library, or false for files that are not images.
func photoSaveMIME(mimeHint, name string) (string, bool) {
	mimeType, _, _ := strings.Cut(mimeHint, ";")
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	if mimeType == "" || mimeType == "application/octet-stream" {
		if ext := filepath.Ext(name); ext != "" {
			extMIME, _, _ := strings.Cut(mime.TypeByExtension(ext), ";")
			mimeType = strings.ToLower(strings.TrimSpace(extMIME))
		}
	}
	return mimeType, strings.HasPrefix(mimeType, "image/")
}

// saveLightboxMobile saves the lightbox target through the system photo
// library for images and through the system save dialog for videos and
// other files. Matrix media downloads into the app's storage first.
func (a *App) saveLightboxMobile(cx *core.Scope, t *lightboxTarget, name string) {
	if t == nil {
		return
	}
	if t.MXC != "" {
		a.downloadAttachmentForSave(cx, lightboxMessage(t, name), func(cx *core.Scope, dl downloadItem) {
			a.exportDownload(cx, dl, name)
		})
		return
	}
	data, path := t.Data, ""
	if len(data) == 0 {
		path = t.LocalPath
	}
	if len(data) == 0 && path == "" {
		return
	}
	mimeType := cmp.Or(t.MIME, inferFileMIME(name, t.LocalPath, "", nil))
	onResult := func(saved bool, savedPath string, err error) {
		a.showSaveResult(cx, saved, savedPath, name, err)
	}
	if !t.IsVideo {
		if photoMIME, ok := photoSaveMIME(mimeType, name); ok {
			cx.SavePhoto(core.PhotoSaveOptions{Name: name, MIME: photoMIME, Data: data, Path: path}, onResult)
			return
		}
	}
	cx.SaveFile(core.SaveOptions{Name: name, MIME: mimeType, Data: data, Path: path}, onResult)
}
