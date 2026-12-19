// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/screencapture"
	"github.com/rs/zerolog"
	"testing"
)

func captureTestCall(t *testing.T) (*nsgotest.App, *call) {
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { scope = cx; return core.View{} })
	app.SetCameraDevices(camera.Device{ID: "front", Default: true})
	ctx, cancel := context.WithCancel(t.Context())
	c := NewController(zerolog.Nop())
	k := &call{cx: scope, ctx: ctx, cancel: cancel, session: &matrix.CallSession{MemberID: "a"}, ctl: c}
	c.call = k
	c.st.Phase = state.CallConnected
	t.Cleanup(cancel)
	return app, k
}
func TestCaptureCancellation(t *testing.T) {
	app, k := captureTestCall(t)
	failed := func() { t.Error("unexpected capture error") }
	app.SetScreenCapturePickError(screencapture.ErrCancelled)
	k.ctl.ToggleVideo(state.CallStreamScreen, failed)
	waitFor(t, "cancelled picker", func() bool { app.Settle(); return !k.ctl.State().ScreenPending })
	k.ctl.ToggleVideo(state.CallStreamCamera, failed)
	app.Settle()
	if !app.CameraStreaming() {
		t.Fatal("camera not started")
	}
	k.ctl.update(func(st *state.ActiveCall) { st.Phase = state.CallReconnecting })
	k.ctl.ToggleVideo(state.CallStreamCamera, failed)
	waitFor(t, "camera release", func() bool { app.Settle(); return !app.CameraStreaming() && !k.ctl.State().CameraPending })
}
