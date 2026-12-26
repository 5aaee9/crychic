// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package opus holds the Opus settings calls use.
package opus

import (
	"time"

	"github.com/nsgo-dev/nsgo-media/codec"
)

// Call audio is 48 kHz mono in 20 ms frames.
const (
	SampleRate     = 48000
	Channels       = 1
	ScreenChannels = 2
	FrameSize      = SampleRate / 50
)

const (
	callBitrate       = 32000
	screenBitrate     = 96000
	callExpectedLossP = 10
)

// Encoder encodes one stream's 20 ms frames.
type Encoder = codec.AudioEncoder

// Decoder decodes one stream's packets.
type Decoder = codec.AudioDecoder

// NewEncoder returns a VoIP encoder with in-band FEC and DTX on.
func NewEncoder() (*Encoder, error) {
	return codec.NewAudioEncoder(codec.AudioEncoderConfig{
		SampleRate: SampleRate, Channels: Channels, BitRate: callBitrate,
		FrameDuration: 20 * time.Millisecond, Application: codec.Voice,
		FEC: true, DTX: true, PacketLoss: callExpectedLossP,
	})
}

// NewScreenEncoder returns a stereo encoder for shared system audio with
// in-band FEC enabled and DTX off so quiet tails remain intact.
func NewScreenEncoder() (*Encoder, error) {
	return codec.NewAudioEncoder(codec.AudioEncoderConfig{
		SampleRate: SampleRate, Channels: ScreenChannels, BitRate: screenBitrate,
		FrameDuration: 20 * time.Millisecond, Application: codec.Music,
		FEC: true, PacketLoss: callExpectedLossP,
	})
}

// Encode encodes one frame of FrameSize samples a channel into a packet;
// DTX may leave it empty.
func Encode(enc *Encoder, samples []float32) ([]byte, error) {
	packets, err := enc.Encode(samples)
	if err != nil || len(packets) == 0 {
		return nil, err
	}
	return packets[0].Data, nil
}

// NewDecoder returns a decoder giving channels channels at SampleRate,
// which recovers lost packets from FEC (Decoder.DecodeLost).
func NewDecoder(channels int) (*Decoder, error) {
	return codec.NewAudioDecoder(codec.AudioDecoderConfig{SampleRate: SampleRate, Channels: channels})
}
