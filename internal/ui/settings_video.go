// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"image"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/mediacodec/pixel"
	"crychic/internal/rtc"
)

func (a *App) cameraVideoOptions() rtc.VideoOptions {
	p := a.callPrefs.Get()
	return rtc.VideoOptions{Device: p.CameraDevice, Height: p.CameraHeight, FPS: p.CameraFPS}
}

func (a *App) screenVideoOptions() rtc.VideoOptions {
	p := a.callPrefs.Get()
	return rtc.VideoOptions{Height: p.ScreenHeight, FPS: p.ScreenFPS, Audio: p.ScreenAudio}
}

func (s *settingsState) videoSetting(cx *core.Scope, key string, label func(*core.Scope) string, suffix string, field func(*config.CallPrefs) *int) core.Node {
	a := s.app
	setting, _ := config.LookupSetting(key)
	title := func() string { return label(cx) }
	current := func() int { p := a.callPrefs.Get(); return *field(&p) }
	format := func(n int) string {
		if n == 0 {
			return locales.ModalOriginalResLabel(cx)
		}
		return strconv.Itoa(n) + suffix
	}
	value := func() string { return format(current()) }
	var items []core.Node
	for _, i := range setting.Allowed {
		n := int(i)
		items = append(items, a.adwContextMenuRadioItemFunc(nil,
			func() string { return format(n) },
			func() bool { return current() == n },
			func() {
				apply := a.setCallPrefs
				if strings.HasPrefix(key, "calls.camera_") {
					apply = func(fn func(*config.CallPrefs)) { a.applyCallCamera(cx, fn) }
				}
				apply(func(p *config.CallPrefs) { *field(p) = n })
			}))
	}
	return a.adwSettingComboRow(cx, key, title, value, nil, key, items...)
}

func (s *settingsState) cameraPreview(cx *core.Scope) core.Node {
	a := s.app
	on := core.NewSignal(cx, false)
	busy := func() bool { st := a.activeCall.Get(); return st.CameraOn || st.CameraPending }
	cx.Effect(func() {
		if !a.settingsOpen.Get() || a.settingsTab.Get() != "voice" || busy() {
			on.Set(false)
		}
	})
	options := core.NewMemo(cx, a.cameraVideoOptions)
	return core.View{Children: []core.Node{
		a.adwActionRowFunc(cx, func() string { return locales.SettingsCameraPreview(cx) }, nil,
			a.adwCompactButtonDisabled(cx, func() string {
				if on.Get() {
					return locales.SettingsCameraPreviewStop(cx)
				}
				return locales.SettingsCameraPreview(cx)
			}, adwButtonRegular, busy, func() { on.Set(!on.Get()) }), nil),
		core.Show{When: on.Get, Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				opts := options.Get().CameraOptions()
				opts.Format = camera.FormatRGBA
				frame := core.NewSignal[*image.RGBA](cx, nil)
				var queued atomic.Bool
				camera.Frames(cx, opts, func(f camera.Frame) {
					if f.Format != camera.FormatRGBA || queued.Swap(true) {
						return
					}
					// FIXME: f.Mirrored is ignored because nsgo's Android, Linux, Windows, and
					// Web backends set it from FacingFront even though raw capture buffers are
					// un-mirrored (Apple reports AVCaptureConnection.isVideoMirrored). Re-check
					// whether nsgo still does that before honoring f.Mirrored here.
					data, w, h, stride := pixel.Orient32(f.Data, f.Width, f.Height, f.Stride, f.Rotation, false)
					cx.Post(func() {
						queued.Store(false)
						frame.Set(&image.RGBA{Pix: data, Stride: stride, Rect: image.Rect(0, 0, w, h)})
					})
				}, func(err error) {
					if err != nil {
						on.Set(false)
						a.showToast(locales.CallCameraFailed(cx))
					}
				})
				return core.Image{
					TestID:     "camera-preview",
					SourceFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame.Get(), Frozen: true} },
					ResizeMode: core.Contain,
					Style:      core.Style{Width: core.Pct(100), Height: core.Pt(uiPt(180))},
				}
			})
		}},
	}}
}
