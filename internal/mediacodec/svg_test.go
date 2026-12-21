// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import "testing"

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><text x="2" y="15">Hi</text></svg>`

func TestLooksLikeSVG(t *testing.T) {
	t.Parallel()
	yes := []string{
		testSVG,
		"\xef\xbb\xbf<svg/>",
		"<?xml version=\"1.0\"?>\n<!-- made by hand -->\n<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"x.dtd\" [ <!ENTITY a \"b\"> ]>\n<svg viewBox=\"0 0 1 1\">",
	}
	no := []string{
		"<html><svg></svg></html>",
		"<svgx/>",
		"<?xml version=\"1.0\"?><root/>",
		"<!-- unterminated <svg>",
		"\x89PNG\r\n\x1a\n",
		"",
	}
	for _, s := range yes {
		if !looksLikeSVG([]byte(s)) {
			t.Errorf("looksLikeSVG(%q) = false", s)
		}
	}
	for _, s := range no {
		if looksLikeSVG([]byte(s)) {
			t.Errorf("looksLikeSVG(%q) = true", s)
		}
	}
}

func TestSVGIntrinsicSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		doc  string
		w, h int
	}{
		{`<svg width="40" height="20"/>`, 40, 20},
		{`<svg width="30pt" height="15pt"/>`, 40, 20},
		{`<svg width="100%" height="100%" viewBox="0 0 64 32"/>`, 64, 32},
		{`<svg width="128" viewBox="0,0,64,32"/>`, 128, 64},
		{`<?xml version="1.0"?><!-- c --><svg viewBox="0 0 10 5"/>`, 10, 5},
		{`<svg/>`, 0, 0},
	}
	for _, tc := range tests {
		if w, h := SVGIntrinsicSize([]byte(tc.doc)); w != tc.w || h != tc.h {
			t.Errorf("SVGIntrinsicSize(%s) = %dx%d, want %dx%d", tc.doc, w, h, tc.w, tc.h)
		}
	}
}

func TestSniffMIMETellsSVGFromXML(t *testing.T) {
	t.Parallel()
	if got := SniffMIME([]byte("<?xml version=\"1.0\"?>" + testSVG)); got != SVGMIME {
		t.Fatalf("SniffMIME(svg) = %q, want %q", got, SVGMIME)
	}
	if got := SniffMIME([]byte("<?xml version=\"1.0\"?><feed/>")); got != "text/xml" {
		t.Fatalf("SniffMIME(xml) = %q, want text/xml", got)
	}
	if got := SniffMIME([]byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00")); got != "image/avif" {
		t.Fatalf("SniffMIME(avif) = %q, want image/avif", got)
	}
}
