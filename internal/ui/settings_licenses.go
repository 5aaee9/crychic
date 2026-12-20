// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"path"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic"
	"crychic/internal/locales"
)

const (
	// Cap each virtualized license block so native Pango/GTK shaping and
	// selection hit-testing stay sub-millisecond on Linux.
	licenseBlockMaxLines = 12
	licenseBlockMaxBytes = 1024
)

type licenseBlock struct {
	text     string
	gapAfter bool
}

type licenseBlockKey struct {
	id  string
	idx int
}

type licenseEntry struct {
	id       string
	title    string
	subtitle string
	text     string
	blocks   []licenseBlock
}

var crychicLicenseOnce = sync.OnceValue(func() *licenseEntry {
	text := strings.TrimSpace(crychic.License)
	return &licenseEntry{
		id:       "crychic",
		title:    "Crychic",
		subtitle: crychic.LicenseSPDX,
		text:     text,
		blocks:   splitLicenseBlocks(text),
	}
})

var thirdPartyNoticesCache struct {
	mu      sync.Mutex
	raw     string
	parsed  bool
	entries []*licenseEntry
}

func thirdPartyLicenseEntries() []*licenseEntry {
	raw := core.ThirdPartyNotices()
	thirdPartyNoticesCache.mu.Lock()
	defer thirdPartyNoticesCache.mu.Unlock()
	if thirdPartyNoticesCache.parsed && thirdPartyNoticesCache.raw == raw {
		return thirdPartyNoticesCache.entries
	}
	entries := parseThirdPartyNotices(raw)
	thirdPartyNoticesCache.raw = raw
	thirdPartyNoticesCache.parsed = true
	thirdPartyNoticesCache.entries = entries
	return entries
}

// parseThirdPartyNotices splits the plain-text document produced by "nsgo licenses"
// into per-component entries, omitting Crychic's own top-level AGPL entry because
// the Licenses page displays Crychic separately at the top.
func parseThirdPartyNotices(raw string) []*licenseEntry {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if strings.TrimSpace(normalized) == "" {
		return nil
	}

	lines := strings.Split(normalized, "\n")
	type sectionSpan struct {
		heading string
		start   int
		end     int
	}
	var spans []sectionSpan
	for i := 0; i < len(lines); i++ {
		if !isNoticeSectionHeader(lines, i) {
			continue
		}
		if len(spans) > 0 {
			spans[len(spans)-1].end = i
		}
		spans = append(spans, sectionSpan{
			heading: lines[i],
			start:   i + 2,
			end:     len(lines),
		})
		i++ // skip underline row
	}

	if len(spans) == 0 {
		body := strings.TrimSpace(normalized)
		return []*licenseEntry{{
			id:     "third-party-raw",
			text:   body,
			blocks: splitLicenseBlocks(body),
		}}
	}

	entries := make([]*licenseEntry, 0, len(spans))
	for i, sp := range spans {
		if strings.EqualFold(strings.TrimSpace(sp.heading), "crychic") {
			continue
		}
		body := strings.Trim(strings.Join(lines[sp.start:sp.end], "\n"), "\n")
		if strings.TrimSpace(body) == "" {
			continue
		}
		title, subtitle := splitNoticeHeading(sp.heading, body)
		entries = append(entries, &licenseEntry{
			id:       fmt.Sprintf("third-party-%d", i),
			title:    title,
			subtitle: subtitle,
			text:     body,
			blocks:   splitLicenseBlocks(body),
		})
	}
	return entries
}

// isNoticeSectionHeader matches a top-level component heading emitted by "nsgo licenses"
// while rejecting underlined subheadings inside license texts (such as MPL-2.0 sections).
func isNoticeSectionHeader(lines []string, i int) bool {
	if i == 0 || i+1 >= len(lines) {
		return false
	}
	if strings.TrimSpace(lines[i-1]) != "" {
		return false
	}
	title := lines[i]
	if title == "" || title != strings.TrimSpace(title) {
		return false
	}
	dash := lines[i+1]
	if len(dash) < 3 || !allDashes(dash) {
		return false
	}
	if len(dash) != len(title) && len(dash) != utf8.RuneCountInString(title) {
		return false
	}
	if i+2 < len(lines) && lines[i+2] == "License identification incomplete." {
		return true
	}
	if i+3 < len(lines) && lines[i+2] == "" {
		next := lines[i+3]
		if strings.HasPrefix(next, "License: ") {
			return true
		}
		if isLicenseDocFilename(next) && (i+4 >= len(lines) || lines[i+4] == "") {
			return true
		}
	}
	return false
}

func allDashes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '-' {
			return false
		}
	}
	return len(s) > 0
}

func isLicenseDocFilename(line string) bool {
	if line == "" || line != strings.TrimSpace(line) {
		return false
	}
	base := strings.ToUpper(path.Base(line))
	prefix, _, _ := strings.Cut(base, ".")
	prefix, _, _ = strings.Cut(prefix, "-")
	switch prefix {
	case "LICENSE", "LICENCE", "COPYING", "UNLICENSE", "OFL", "NOTICE", "NOTICES", "COPYRIGHT", "PATENTS":
		return true
	}
	return false
}

func splitNoticeHeading(heading, body string) (title, subtitle string) {
	heading = strings.TrimSpace(heading)
	if idx := strings.Index(heading, ", "); idx > 0 {
		return heading[:idx], strings.TrimSpace(heading[idx+2:])
	}
	if strings.HasSuffix(heading, ")") {
		if idx := strings.LastIndex(heading, " ("); idx > 0 {
			return heading[:idx], heading[idx+2 : len(heading)-1]
		}
	}
	if idx := strings.IndexByte(heading, ' '); idx > 0 {
		rest := strings.TrimSpace(heading[idx+1:])
		if strings.HasPrefix(rest, "v") || strings.HasPrefix(rest, "(") || strings.HasPrefix(rest, "=>") {
			return heading[:idx], rest
		}
	}
	if firstLine, _, _ := strings.Cut(body, "\n"); strings.HasPrefix(firstLine, "License: ") {
		return heading, strings.TrimSpace(strings.TrimPrefix(firstLine, "License: "))
	}
	return heading, ""
}

// splitLicenseBlocks breaks a license document into bounded chunks so virtualized
// rows stay small while preserving paragraph spacing and indentation.
func splitLicenseBlocks(text string) []licenseBlock {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.Trim(normalized, "\n")
	if normalized == "" {
		return nil
	}

	lines := strings.Split(normalized, "\n")
	var paragraphs [][]string
	var cur []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				paragraphs = append(paragraphs, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		paragraphs = append(paragraphs, cur)
	}

	blocks := make([]licenseBlock, 0, len(paragraphs))
	for pi, para := range paragraphs {
		hasGap := pi+1 < len(paragraphs)
		appendParagraphBlocks(&blocks, para, hasGap)
	}
	return blocks
}

func appendParagraphBlocks(out *[]licenseBlock, para []string, gapAfter bool) {
	var chunk []string
	chunkBytes := 0
	flush := func(final bool) {
		if len(chunk) == 0 {
			return
		}
		*out = append(*out, licenseBlock{
			text:     strings.Join(chunk, "\n"),
			gapAfter: final && gapAfter,
		})
		chunk = nil
		chunkBytes = 0
	}

	for i, line := range para {
		if len(line) > licenseBlockMaxBytes {
			flush(false)
			pieces := splitLongLine(line, licenseBlockMaxBytes)
			for j, piece := range pieces {
				isLast := i == len(para)-1 && j == len(pieces)-1
				*out = append(*out, licenseBlock{
					text:     piece,
					gapAfter: isLast && gapAfter,
				})
			}
			continue
		}
		addBytes := len(line)
		if len(chunk) > 0 {
			addBytes++ // newline separator
		}
		if len(chunk) > 0 && (len(chunk) >= licenseBlockMaxLines || chunkBytes+addBytes > licenseBlockMaxBytes) {
			flush(false)
		}
		chunk = append(chunk, line)
		chunkBytes += addBytes
	}
	flush(true)
}

func splitLongLine(line string, maxBytes int) []string {
	var pieces []string
	for len(line) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		if cut == 0 {
			_, cut = utf8.DecodeRuneInString(line)
		}
		best := cut
		for idx := cut; idx > maxBytes/2; {
			r, size := utf8.DecodeLastRuneInString(line[:idx])
			if unicode.IsSpace(r) {
				best = idx
				break
			}
			idx -= size
		}
		pieces = append(pieces, strings.TrimRightFunc(line[:best], unicode.IsSpace))
		line = strings.TrimLeftFunc(line[best:], unicode.IsSpace)
	}
	if line != "" {
		pieces = append(pieces, line)
	}
	return pieces
}

func (s *settingsState) openLicenseDetail(entry *licenseEntry) {
	if entry == nil {
		return
	}
	s.selectedLicense.Set(entry)
	s.pushSubpage("license-detail")
}

func (s *settingsState) licenseEntryTitle(cx *core.Scope, entry *licenseEntry) string {
	if entry == nil {
		return locales.SettingsAboutLicense(cx)
	}
	if entry.id == "crychic" {
		return locales.AppName(cx)
	}
	if entry.title != "" {
		return entry.title
	}
	return locales.SettingsAboutThirdPartyLicenses(cx)
}

func (s *settingsState) licensesPage(cx *core.Scope) core.Node {
	chevron := func() core.Node {
		return adwRowTrailingIcon(core.Icon{
			SVG: lucide.ChevronRight(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(15), Color: s.app.roles().TextSecondary}
			},
		})
	}

	crychicEntry := crychicLicenseOnce()
	crychicRow := s.app.adwActionRowFunc(
		cx,
		func() string { return locales.AppName(cx) },
		func() string { return crychicEntry.subtitle },
		chevron(),
		func() { s.openLicenseDetail(crychicEntry) },
	)

	children := []core.Node{
		s.app.adwPreferencesGroupFunc(cx, nil, nil, crychicRow),
	}

	if thirdParty := thirdPartyLicenseEntries(); len(thirdParty) > 0 {
		rows := make([]core.Node, 0, len(thirdParty))
		for _, item := range thirdParty {
			entry := item
			var sub func() string
			if entry.subtitle != "" {
				sub = func() string { return entry.subtitle }
			}
			rows = append(rows, s.app.adwActionRowFunc(
				cx,
				func() string { return s.licenseEntryTitle(cx, entry) },
				sub,
				chevron(),
				func() { s.openLicenseDetail(entry) },
			))
		}
		children = append(children, s.app.adwPreferencesGroupFunc(
			cx,
			func() string { return locales.SettingsAboutThirdPartyLicenses(cx) },
			nil,
			rows...,
		))
	}

	return core.View{
		TestID: "about-licenses-page",
		Style: core.Style{
			Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)},
			Gap:     uiPt(18),
		},
		Children: children,
	}
}

func (s *settingsState) licenseDetailPage(cx *core.Scope) core.Node {
	blockAt := func(i int) (licenseBlock, bool) {
		doc := s.selectedLicense.Get()
		if doc == nil || i < 0 || i >= len(doc.blocks) {
			return licenseBlock{}, false
		}
		return doc.blocks[i], true
	}

	header := core.Show{
		When: func() bool {
			doc := s.selectedLicense.Get()
			return doc != nil && doc.subtitle != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestID: "about-license-subtitle",
				ContentFunc: func() string {
					if doc := s.selectedLicense.Get(); doc != nil {
						return doc.subtitle
					}
					return ""
				},
				Selectable: core.SelectableOn,
				StyleFunc: func() core.Style {
					p := s.app.roles()
					return core.Style{
						FontFamily:     s.app.effectiveMonoFontFamily(),
						FontSize:       uiPt(12),
						LineHeight:     uiPt(18),
						Color:          p.TextMuted,
						SelectionColor: p.Selection,
						Margin:         core.Edges{Bottom: uiPt(12)},
					}
				},
			}
		},
	}

	return core.View{
		TestID:     "about-license-detail",
		Selectable: true,
		Style:      core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.List{
				TestID:        "about-license-list",
				Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}},
				EstimatedSize: uiPt(120),
				Header:        header,
				Count: func() int {
					if doc := s.selectedLicense.Get(); doc != nil {
						return len(doc.blocks)
					}
					return 0
				},
				Key: func(i int) any {
					if doc := s.selectedLicense.GetUntracked(); doc != nil {
						return licenseBlockKey{id: doc.id, idx: i}
					}
					return i
				},
				Row: func(cx *core.Scope, row core.ListRow) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							var bottom core.Points
							if blk, ok := blockAt(row.Index()); ok && blk.gapAfter {
								bottom = uiPt(12)
							}
							return core.Style{Padding: core.Edges{Bottom: bottom}}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if blk, ok := blockAt(row.Index()); ok {
										return blk.text
									}
									return ""
								},
								Selectable: core.SelectableOn,
								StyleFunc: func() core.Style {
									p := s.app.roles()
									return core.Style{
										FontFamily:     s.app.effectiveMonoFontFamily(),
										FontSize:       uiPt(12),
										LineHeight:     uiPt(18),
										Color:          p.Text,
										SelectionColor: p.Selection,
									}
								},
							},
						},
					}
				},
			},
		},
	}
}
