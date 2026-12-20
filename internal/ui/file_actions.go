// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"errors"
	"mime"
	"os"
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

// pickImageFiles picks one image. Mobile uses the system photo picker and
// stages the picked bytes in a temporary file for upload; desktop keeps
// the file picker.
func pickImageFiles(cx *core.Scope, title, button string, done func([]core.File, error)) {
	if !isMobilePlatform(cx) {
		cx.PickFiles(core.PickFilesOptions{Multiple: false, Title: title, Button: button}, done)
		return
	}
	cx.PickImages(core.PickOptions{Limit: 1}, func(picked []core.PickedFile) {
		if len(picked) == 0 {
			done(nil, nil)
			return
		}
		f := picked[0]
		if f.TooLarge > 0 {
			done(nil, errors.New(locales.ImagePickTooLarge(cx)))
			return
		}
		if len(f.Data) == 0 {
			done(nil, errors.New(locales.ImagePickReadFailed(cx)))
			return
		}
		ext := cmp.Or(filepath.Ext(f.Name), extForMIME(f.MIME))
		tmp, err := os.CreateTemp("", "crychic-image-*"+ext)
		if err != nil {
			done(nil, err)
			return
		}
		path := tmp.Name()
		_, writeErr := tmp.Write(f.Data)
		closeErr := tmp.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			_ = os.Remove(path)
			done(nil, err)
			return
		}
		name := cmp.Or(f.Name, "image"+ext)
		done([]core.File{{
			Path:      path,
			Name:      name,
			MIME:      f.MIME,
			Size:      int64(len(f.Data)),
			Temporary: true,
		}}, nil)
	})
}

func removePickedFile(f core.File) {
	if f.Temporary && f.Path != "" {
		_ = os.Remove(f.Path)
	}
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
