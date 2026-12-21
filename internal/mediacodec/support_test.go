// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestImageSupport(t *testing.T) {
	t.Parallel()
	native, reported := imageMIMETypes([]core.ImageDecoder{
		{Name: "glycin", MIMETypes: []string{"image/heif", "Image/AVIF"}},
		{Name: "off", MIMETypes: []string{"image/tiff"}, Off: "disabled"},
	})
	for _, test := range []struct {
		mime     string
		native   map[string]bool
		reported bool
		want     core.MediaSupport
	}{
		{"image/png", nil, false, core.MediaProbably},
		{"image/avif", native, reported, core.MediaProbably},
		{"image/heic", native, reported, core.MediaProbably},
		{"image/tiff", native, reported, core.MediaUnsupported},
		{"image/tiff", nil, false, core.MediaMaybe},
	} {
		if got := imageSupport(test.mime, test.native, test.reported); got != test.want {
			t.Errorf("imageSupport(%s, reported=%v) = %v, want %v", test.mime, test.reported, got, test.want)
		}
	}
	if _, reported := imageMIMETypes(nil); reported {
		t.Error("no decoders reported as reported")
	}
}
