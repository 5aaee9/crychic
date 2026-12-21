// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"bytes"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// octetStream is the media type of bytes nothing names.
const octetStream = "application/octet-stream"

// SniffMIME returns the MIME type sample's content shows, without
// parameters. It tells SVG documents apart from other XML and knows AVIF,
// which http.DetectContentType does not.
func SniffMIME(sample []byte) string {
	if IsSVG(sample) {
		return SVGMIME
	}
	if len(sample) >= 12 && bytes.Equal(sample[4:8], []byte("ftyp")) && (string(sample[8:12]) == "avif" || string(sample[8:12]) == "avis") {
		return "image/avif"
	}
	return bareMIME(http.DetectContentType(sample))
}

// ExtMIME returns the MIME type a file name's extension names, without
// parameters, or "" when the extension names none.
func ExtMIME(name string) string {
	ext := filepath.Ext(name)
	if ext == "" {
		return ""
	}
	return bareMIME(mime.TypeByExtension(ext))
}

// FileMIME returns the MIME type of a file, in this order: the type its
// content shows when that is a picture, video or audio, since a wrong
// extension is common and content is not; hint, the type a picker,
// clipboard or event named; the type its name's extension names; any other
// type its content shows; and application/octet-stream. Each of name and
// sample may be empty.
func FileMIME(name string, sample []byte, hint string) string {
	sniffed := ""
	if len(sample) > 0 {
		sniffed = SniffMIME(sample)
	}
	if isMediaMIME(sniffed) {
		return sniffed
	}
	if hint = bareMIME(hint); hint != "" && hint != octetStream {
		return hint
	}
	if t := ExtMIME(name); t != "" {
		return t
	}
	if sniffed != "" {
		return sniffed
	}
	return octetStream
}

func isMediaMIME(t string) bool {
	return strings.HasPrefix(t, "image/") || strings.HasPrefix(t, "video/") || strings.HasPrefix(t, "audio/")
}

// bareMIME drops a media type's parameters and surrounding space.
func bareMIME(t string) string {
	t, _, _ = strings.Cut(t, ";")
	return strings.TrimSpace(t)
}

// ExtFor returns the file extension, with its dot, for a MIME type Encode
// produces, or "" for another type.
func ExtFor(mimeType string) string {
	switch bareMIME(mimeType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	}
	return ""
}
