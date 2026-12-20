// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android && !cgo

package rtc

import (
	"context"
	"errors"
	"image"
)

var errHardwareCodecUnavailable = errors.New("hardware video codec requires cgo on Android")

type hardwareEncoder struct {
	codec videoCodec
}

func newHardwareEncoder(context.Context, videoCodec, int, int, int, int) (*hardwareEncoder, error) {
	return nil, errHardwareCodecUnavailable
}

func (*hardwareEncoder) setBitrate(int, int) error { return errHardwareCodecUnavailable }
func (*hardwareEncoder) encode(bgraFrame, bool) ([]byte, error) {
	return nil, errHardwareCodecUnavailable
}
func (*hardwareEncoder) Close() error { return nil }

type hardwareDecoder struct{}

func newHardwareDecoder(context.Context, videoCodec) (*hardwareDecoder, error) {
	return nil, errHardwareCodecUnavailable
}

func (*hardwareDecoder) decode([]byte) (*image.RGBA, error) { return nil, errHardwareCodecUnavailable }
func (*hardwareDecoder) Close() error                       { return nil }
