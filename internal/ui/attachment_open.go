// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

var openableTypes = map[string]string{
	".txt":  "text/plain",
	".pdf":  "application/pdf",
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
	".mp3":  "audio/mpeg",
	".wav":  "audio/wave",
	".ogg":  "application/ogg",
	".oga":  "application/ogg",
	".opus": "application/ogg",
	".ogv":  "application/ogg",
	".mp4":  "video/mp4",
	".webm": "video/webm",
}

// runnableMagic starts executables and launchers whatever their name says.
var runnableMagic = [][]byte{
	[]byte("\x7fELF"),
	[]byte("MZ"),
	[]byte("#!"),
	[]byte("[Desktop Entry]"),
	{0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf},
	{0xce, 0xfa, 0xed, 0xfe}, {0xcf, 0xfa, 0xed, 0xfe},
	{0xca, 0xfe, 0xba, 0xbe},
}

// Only offer the system viewer when the saved name and content agree.
func safeToOpen(path string) bool {
	want := openableTypes[strings.ToLower(filepath.Ext(path))]
	if want == "" {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.ErrUnexpectedEOF {
		return false
	}
	head = head[:n]
	for _, magic := range runnableMagic {
		if bytes.HasPrefix(head, magic) {
			return false
		}
	}
	sniffed, _, _ := strings.Cut(http.DetectContentType(head), ";")
	return sniffed == want && !bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}
