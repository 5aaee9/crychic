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

// runnableExtensions name files that a system handler runs, installs, or
// renders with script access instead of just showing.
var runnableExtensions = map[string]bool{
	// Linux
	".desktop": true, ".appimage": true, ".flatpak": true, ".flatpakref": true, ".flatpakrepo": true,
	".deb": true, ".rpm": true, ".run": true, ".bin": true,
	// Scripts
	".sh": true, ".bash": true, ".zsh": true, ".fish": true, ".csh": true, ".ksh": true,
	".py": true, ".pyw": true, ".pl": true, ".rb": true, ".php": true, ".js": true, ".mjs": true,
	".jar": true, ".jnlp": true,
	// Windows
	".exe": true, ".msi": true, ".msix": true, ".appx": true, ".com": true, ".bat": true, ".cmd": true,
	".ps1": true, ".psm1": true, ".vbs": true, ".vbe": true, ".jse": true, ".wsf": true, ".wsh": true,
	".hta": true, ".scr": true, ".cpl": true, ".lnk": true, ".reg": true, ".pif": true, ".url": true,
	// macOS
	".app": true, ".command": true, ".tool": true, ".pkg": true, ".dmg": true, ".workflow": true,
	".scpt": true, ".applescript": true, ".terminal": true, ".webloc": true, ".fileloc": true, ".inetloc": true,
	// Android
	".apk": true,
	// Documents a browser opens from file:// with scripts enabled
	".html": true, ".htm": true, ".xhtml": true, ".shtml": true, ".mht": true, ".mhtml": true,
	".svg": true, ".svgz": true,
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

// safeToOpen reports whether handing the file at path to the system's
// default app only shows it. Both the name and the content decide, since
// the sender chose both.
func safeToOpen(path string) bool {
	if runnableExtensions[strings.ToLower(filepath.Ext(path))] {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	for _, magic := range runnableMagic {
		if bytes.HasPrefix(head, magic) {
			return false
		}
	}
	sniffed := http.DetectContentType(head)
	if strings.HasPrefix(sniffed, "text/html") || strings.HasPrefix(sniffed, "text/xml") {
		return false
	}
	return !bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}
