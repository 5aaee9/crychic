// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mediacodec is the one place Crychic tells media formats apart,
// reads their size, decodes and encodes them. Pictures go to the platform's
// native decoder first and fall back to Go's decoders, so every caller
// sees the same formats and the same limits. Other packages call it rather
// than importing image codecs themselves.
package mediacodec

import "errors"

// MaxDecodePixels bounds a picture's area before it decodes, as Telegram's
// kReadMaxArea does: decoding one this large to RGBA takes 434 MB.
const MaxDecodePixels = 12032 * 9024

// SniffBytes is how much of a file SniffMIME and FileMIME look at: far
// enough for the root <svg> element to start past an XML prologue.
const SniffBytes = 4096

// ErrImageTooLarge reports a picture whose area is over MaxDecodePixels.
var ErrImageTooLarge = errors.New("picture has too many pixels to show")
