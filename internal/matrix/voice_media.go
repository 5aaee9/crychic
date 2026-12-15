// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"

	"crychic/internal/voicemsg"
)

// playableKeyPrefix names a decoded copy of an upload in the media cache.
const playableKeyPrefix = "play:"

// PlayableAudioFile returns the path of a copy of the audio upload ref names
// that every platform's player reads. Ogg Opus, which voice messages use and
// few platform decoders read, is decoded once into a WAV file kept in the
// media cache; other audio is the upload's own copy.
func (m *MediaManager) PlayableAudioFile(ctx context.Context, ref FileRef, onProgress func(downloaded, total int64)) (string, error) {
	if m == nil || ref.MXC == "" {
		return "", errNoMedia
	}
	if m.cache == nil {
		return "", errNoMediaCache
	}
	key := playableKeyPrefix + mediaFileKey(ref.MXC, ref.File)
	if path, ok, err := m.cache.MediaFile(ctx, key); err == nil && ok {
		return path, nil
	}
	src, err := m.MediaFile(ctx, ref, onProgress)
	if err != nil {
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	var magic [4]byte
	if _, err := io.ReadFull(in, magic[:]); err != nil || !bytes.Equal(magic[:], []byte("OggS")) {
		return src, nil
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	out, err := m.cache.CreateMediaFile()
	if err != nil {
		return "", err
	}
	tmp := out.Name()
	defer func() {
		_ = out.Close()
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := voicemsg.DecodeWAV(in, out); err != nil {
		return "", fmt.Errorf("decode voice message: %w", err)
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	path, err := m.cache.PutMediaFile(ctx, key, ".wav", tmp)
	if err != nil {
		return "", err
	}
	tmp = ""
	return path, nil
}
