// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"bytes"
	"encoding/binary"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

// octetStream is the media type of bytes nothing names.
const octetStream = "application/octet-stream"

// SniffMIME returns the MIME type sample's content shows, without
// parameters. It tells SVG documents apart from other XML and knows AVIF,
// HEIF, JPEG XL, QuickTime and M4A, which http.DetectContentType does not.
func SniffMIME(sample []byte) string {
	if IsSVG(sample) {
		return SVGMIME
	}
	if t := brandMIME(sample); t != "" {
		return t
	}
	if bytes.HasPrefix(sample, []byte("\xff\x0a")) || bytes.HasPrefix(sample, []byte("\x00\x00\x00\x0cJXL \r\n\x87\n")) {
		return "image/jxl"
	}
	return bareMIME(http.DetectContentType(sample))
}

// brandMIMEs maps the ISO media file brands that name one media type. isom,
// dash and their like are left out: audio-only files carry them too.
var brandMIMEs = map[string]string{
	"avif": "image/avif",
	"avis": "image/avif",
	"heic": "image/heic",
	"heix": "image/heic",
	"heim": "image/heic",
	"heis": "image/heic",
	"hevc": "image/heic",
	"hevx": "image/heic",
	"qt  ": "video/quicktime",
	"M4V ": "video/mp4",
	"M4A ": "audio/mp4",
	"M4B ": "audio/mp4",
}

// brandMIME returns the media type the ftyp box of an ISO media file names,
// or "". The major brand decides, except that mif1 and msf1 say only HEIF
// and leave the codec to the compatible brands.
func brandMIME(sample []byte) string {
	if len(sample) < 16 || string(sample[4:8]) != "ftyp" {
		return ""
	}
	major := string(sample[8:12])
	if major != "mif1" && major != "msf1" {
		return brandMIMEs[major]
	}
	end := min(int64(binary.BigEndian.Uint32(sample)), int64(len(sample)))
	for i := int64(16); i+4 <= end; i += 4 {
		if t := brandMIMEs[string(sample[i:i+4])]; strings.HasPrefix(t, "image/") {
			return t
		}
	}
	return "image/heif"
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
