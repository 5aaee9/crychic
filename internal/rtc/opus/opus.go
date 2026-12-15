// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package opus holds the Opus settings calls use.
package opus

import (
	"fmt"

	"github.com/thesyncim/gopus"
)

// Call audio is 48 kHz mono in 20 ms frames.
const (
	SampleRate = 48000
	Channels   = 1
	FrameSize  = SampleRate / 50
	// MaxPacket bounds an encoded frame; RFC 6716 caps one at 1275 bytes.
	MaxPacket = 1275
)

const (
	callBitrate       = 32000
	callExpectedLossP = 10
)

// NewEncoder returns a VoIP encoder with in-band FEC and DTX on.
func NewEncoder() (*gopus.Encoder, error) {
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: SampleRate, Channels: Channels, Application: gopus.ApplicationVoIP})
	if err != nil {
		return nil, err
	}
	if err := enc.SetBitrate(callBitrate); err != nil {
		return nil, fmt.Errorf("opus bitrate: %w", err)
	}
	if err := enc.SetPacketLoss(callExpectedLossP); err != nil {
		return nil, fmt.Errorf("opus packet loss: %w", err)
	}
	enc.SetFEC(true)
	enc.SetDTX(true)
	return enc, nil
}

// NewDecoder returns a decoder for call audio.
func NewDecoder() (*gopus.Decoder, error) {
	return gopus.NewDecoder(gopus.DefaultDecoderConfig(SampleRate, Channels))
}
