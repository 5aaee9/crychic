// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"
	"io"
	"os"

	"crychic/internal/mediacodec"
	"crychic/internal/voicemsg"
)

// playableKeyPrefix names a decoded copy of an upload in the media cache.
const playableKeyPrefix = "play:"

// PlayableAudio is a copy of an audio upload every platform's player reads.
type PlayableAudio struct {
	Path string
	// Waveform is measured when this call decoded the upload; nil when the
	// copy came from the cache or the upload is not Ogg Opus.
	Waveform []int
}

// PlayableAudioFile returns a copy of the audio upload ref names that every
// platform's player reads. Ogg Opus, which voice messages use and few
// platform decoders read, is decoded once into a WAV file kept in the media
// cache; other audio is the upload's own copy. mediacodec.Formats says
// which audio needs decoding.
func (m *MediaManager) PlayableAudioFile(ctx context.Context, ref FileRef, onProgress func(downloaded, total int64)) (PlayableAudio, error) {
	if m == nil || ref.MXC == "" {
		return PlayableAudio{}, errNoMedia
	}
	if m.cache == nil {
		return PlayableAudio{}, errNoMediaCache
	}
	key := playableKeyPrefix + mediaFileKey(ref.MXC, ref.File)
	if path, ok, err := m.cache.MediaFile(ctx, key); err == nil && ok {
		return PlayableAudio{Path: path}, nil
	}
	src, err := m.MediaFile(ctx, ref, onProgress)
	if err != nil {
		return PlayableAudio{}, err
	}
	in, err := os.Open(src)
	if err != nil {
		return PlayableAudio{}, err
	}
	defer in.Close()
	var header [64]byte
	n, _ := io.ReadFull(in, header[:])
	if !mediacodec.NeedsPlaybackDecode(header[:n]) {
		return PlayableAudio{Path: src}, nil
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return PlayableAudio{}, err
	}
	out, err := m.cache.CreateMediaFile()
	if err != nil {
		return PlayableAudio{}, err
	}
	tmp := out.Name()
	defer func() {
		_ = out.Close()
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}()
	res, err := voicemsg.DecodeWAV(in, out)
	if err != nil {
		return PlayableAudio{}, fmt.Errorf("decode voice message: %w", err)
	}
	if err := out.Close(); err != nil {
		return PlayableAudio{}, err
	}
	path, err := m.cache.PutMediaFile(ctx, key, ".wav", tmp)
	if err != nil {
		return PlayableAudio{}, err
	}
	tmp = ""
	return PlayableAudio{Path: path, Waveform: res.Waveform}, nil
}

// CreateVoiceFile opens a new file in the account's media cache for a voice
// recording. The caller removes it; a file left behind by a crash is swept
// when the cache next opens.
func (s *Service) CreateVoiceFile() (*os.File, error) {
	if s == nil || s.media == nil || s.media.cache == nil {
		return nil, errNoMediaCache
	}
	return s.media.cache.CreateMediaFile()
}
