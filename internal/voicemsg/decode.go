// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/container/ogg"
)

// PlaybackRate is the sample rate DecodeWAV writes: it keeps Opus speech's
// 12 kHz of bandwidth at half the size of 48 kHz.
const PlaybackRate = 24000

// maxPlayback bounds what DecodeWAV writes, so a hostile file cannot fill
// the disk: a voice message runs MaxDuration at most.
const maxPlayback = 2 * MaxDuration

// ErrTooLong is an Ogg Opus stream longer than any voice message.
var ErrTooLong = errors.New("voicemsg: audio is too long to be a voice message")

const wavHeaderSize = 44

// DecodeWAV decodes the Ogg Opus stream r into a 24 kHz mono 16-bit WAV file
// on w, which players on every platform read, and measures its waveform.
func DecodeWAV(r io.Reader, w io.WriteSeeker) (Result, error) {
	reader, err := ogg.NewReader(r)
	if err != nil {
		return Result{}, fmt.Errorf("ogg: %w", err)
	}
	// Opus decodes a stereo stream to mono itself.
	decoder, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(PlaybackRate, 1))
	if err != nil {
		return Result{}, err
	}
	if _, err := w.Write(make([]byte, wavHeaderSize)); err != nil {
		return Result{}, err
	}
	const ratio = 48000 / PlaybackRate
	skip := int(reader.PreSkip()) / ratio
	limit := int(maxPlayback/time.Second) * PlaybackRate
	pcm := make([]int16, 120*PlaybackRate/1000)
	buf := make([]byte, 0, len(pcm)*2)
	frame := PlaybackRate * int(levelFrame/time.Millisecond) / 1000
	var levels []float32
	var level []int16
	written := 0
	for {
		packet, granule, err := reader.ReadPacket()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Result{}, fmt.Errorf("ogg: %w", err)
		}
		n, err := decoder.DecodeInt16(packet, pcm)
		if err != nil {
			return Result{}, fmt.Errorf("opus decode: %w", err)
		}
		out := pcm[:n]
		if skip > 0 {
			drop := min(skip, len(out))
			out, skip = out[drop:], skip-drop
		}
		// The last page's granule position trims the encoder's padding.
		if reader.EOF() && granule > uint64(reader.PreSkip()) {
			end := int(granule-uint64(reader.PreSkip())) / ratio
			out = out[:max(min(len(out), end-written), 0)]
		}
		if written+len(out) > limit {
			return Result{}, ErrTooLong
		}
		buf = buf[:0]
		for _, s := range out {
			buf = binary.LittleEndian.AppendUint16(buf, uint16(s))
		}
		if _, err := w.Write(buf); err != nil {
			return Result{}, err
		}
		written += len(out)
		for len(out) > 0 {
			k := min(frame-len(level), len(out))
			level, out = append(level, out[:k]...), out[k:]
			if len(level) == frame {
				levels = append(levels, rms(level))
				level = level[:0]
			}
		}
	}
	if len(level) > 0 {
		levels = append(levels, rms(level))
	}
	if written == 0 {
		return Result{}, ErrEmpty
	}
	if _, err := w.Seek(0, io.SeekStart); err != nil {
		return Result{}, err
	}
	if _, err := w.Write(wavHeader(written)); err != nil {
		return Result{}, err
	}
	d := time.Duration(written) * time.Second / PlaybackRate
	return Result{Duration: d, Waveform: Waveform(levels, waveformPoints(d))}, nil
}

// WAVWaveform measures the waveform of a WAV file DecodeWAV wrote.
func WAVWaveform(r io.Reader) (Result, error) {
	header := make([]byte, wavHeaderSize)
	if _, err := io.ReadFull(r, header); err != nil {
		return Result{}, err
	}
	samples := int(binary.LittleEndian.Uint32(header[40:44]) / 2)
	if string(header[:wavHeaderSize-4]) != string(wavHeader(samples)[:wavHeaderSize-4]) {
		return Result{}, errors.New("voicemsg: not a WAV file of a decoded voice message")
	}
	frame := PlaybackRate * int(levelFrame/time.Millisecond) / 1000
	buf := make([]byte, frame*2)
	pcm := make([]int16, frame)
	var levels []float32
	for read := 0; read < samples; {
		n, err := io.ReadFull(r, buf[:min(frame, samples-read)*2])
		for i := range n / 2 {
			pcm[i] = int16(binary.LittleEndian.Uint16(buf[2*i:]))
		}
		if n >= 2 {
			levels = append(levels, rms(pcm[:n/2]))
		}
		if err != nil {
			return Result{}, err
		}
		read += n / 2
	}
	d := time.Duration(samples) * time.Second / PlaybackRate
	return Result{Duration: d, Waveform: Waveform(levels, waveformPoints(d))}, nil
}

// wavHeader is the RIFF header of samples 16-bit mono samples at
// PlaybackRate.
func wavHeader(samples int) []byte {
	data := uint32(samples * 2)
	h := make([]byte, 0, wavHeaderSize)
	h = append(h, "RIFF"...)
	h = binary.LittleEndian.AppendUint32(h, 36+data)
	h = append(h, "WAVEfmt "...)
	h = binary.LittleEndian.AppendUint32(h, 16)
	h = binary.LittleEndian.AppendUint16(h, 1) // PCM
	h = binary.LittleEndian.AppendUint16(h, 1) // mono
	h = binary.LittleEndian.AppendUint32(h, PlaybackRate)
	h = binary.LittleEndian.AppendUint32(h, PlaybackRate*2)
	h = binary.LittleEndian.AppendUint16(h, 2)
	h = binary.LittleEndian.AppendUint16(h, 16)
	h = append(h, "data"...)
	h = binary.LittleEndian.AppendUint32(h, data)
	return h
}
