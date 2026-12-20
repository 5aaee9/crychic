// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package opus holds the Opus settings calls and voice messages use.
package opus

import (
	"fmt"

	"github.com/thesyncim/gopus"
)

// Call audio is 48 kHz mono in 20 ms frames.
const (
	SampleRate     = 48000
	Channels       = 1
	ScreenChannels = 2
	FrameSize      = SampleRate / 50
	// MaxPacket bounds an encoded frame; RFC 6716 caps one at 1275 bytes.
	MaxPacket = 1275
)

const (
	callBitrate       = 32000
	screenBitrate     = 96000
	callExpectedLossP = 10
	// messageBitrate keeps speech clear at 3 kB a second.
	messageBitrate = 24000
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

// NewMessageEncoder returns a speech encoder for a recorded voice message.
// A file loses no packets, so it carries no FEC, and it keeps silence as
// sound rather than DTX gaps.
func NewMessageEncoder() (*gopus.Encoder, error) {
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: SampleRate, Channels: Channels, Application: gopus.ApplicationVoIP})
	if err != nil {
		return nil, err
	}
	if err := enc.SetBitrate(messageBitrate); err != nil {
		return nil, fmt.Errorf("opus bitrate: %w", err)
	}
	if err := enc.SetSignal(gopus.SignalVoice); err != nil {
		return nil, fmt.Errorf("opus signal: %w", err)
	}
	return enc, nil
}

// NewScreenEncoder returns a stereo encoder for shared system audio with
// in-band FEC enabled and DTX off so quiet tails remain intact.
func NewScreenEncoder() (*gopus.Encoder, error) {
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: SampleRate, Channels: ScreenChannels, Application: gopus.ApplicationAudio})
	if err != nil {
		return nil, err
	}
	if err := enc.SetBitrate(screenBitrate); err != nil {
		return nil, fmt.Errorf("opus screen bitrate: %w", err)
	}
	if err := enc.SetPacketLoss(callExpectedLossP); err != nil {
		return nil, fmt.Errorf("opus screen packet loss: %w", err)
	}
	enc.SetFEC(true)
	return enc, nil
}

// NewDecoder returns a decoder for call audio.
func NewDecoder() (*gopus.Decoder, error) {
	return gopus.NewDecoder(gopus.DefaultDecoderConfig(SampleRate, Channels))
}

// NewScreenDecoder returns a stereo decoder for shared system audio.
func NewScreenDecoder() (*gopus.Decoder, error) {
	return gopus.NewDecoder(gopus.DefaultDecoderConfig(SampleRate, ScreenChannels))
}
