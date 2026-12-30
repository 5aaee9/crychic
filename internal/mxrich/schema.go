// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package mxrich defines Crychic's Matrix rich-text editor schema, custom
// extensions, and bidirectional Matrix HTML and Markdown codecs over
// nsgo's base/richeditor kernel.
package mxrich

import (
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix/id"
)

// Profile selects the feature set of a Crychic rich-text editor.
type Profile uint8

const (
	// ProfileMessage is the full chat and thread composer profile.
	ProfileMessage Profile = iota
	// ProfileCompact is the lighter profile for room topics and user bios.
	ProfileCompact
	// ProfilePlain is the raw Markdown composer profile: plain text without
	// live formatting or input rules, with explicit Markdown formatting tools.
	ProfilePlain
)

// Matrix-specific node, mark, and command names.
const (
	MarkSpoiler = "spoiler"

	NodeMathInline  = "mathInline"
	NodeMathBlock   = "mathBlock"
	NodeMention     = "mention"
	NodeRoomMention = "roomMention"
	NodeCustomEmote = "customEmote"

	CmdToggleSpoiler     = "toggleSpoiler"
	CmdSetSpoiler        = "setSpoiler"
	CmdUnsetSpoiler      = "unsetSpoiler"
	CmdInsertMathInline  = "insertMathInline"
	CmdSetMathInline     = "setMathInline"
	CmdInsertMathBlock   = "insertMathBlock"
	CmdSetMathBlock      = "setMathBlock"
	CmdInsertMention     = "insertMention"
	CmdInsertRoomMention = "insertRoomMention"
	CmdInsertCustomEmote = "insertCustomEmote"
	CmdClearFormatting   = "clearFormatting"
)

// Options configures a Crychic rich-text editor session.
type Options struct {
	Profile Profile
	// OpenLink handles Mod-click on links inside the editor. When nil,
	// clicking links in the editor does not open them externally.
	OpenLink func(href string)
	// ReadOnly prevents user edits.
	ReadOnly bool
	// ExtraExtensions are appended after the built-in Matrix extensions.
	ExtraExtensions []richeditor.Extension
	// ExtraPlugins are appended after extension plugins.
	ExtraPlugins []*richeditor.Plugin
}

// safeLinkProtocols are the external URL schemes permitted in Matrix links.
var safeLinkProtocols = []string{"http", "https", "ftp", "mailto", "magnet"}

// IsSafeLinkURL reports whether raw is an absolute URL with a safe external
// scheme allowed in Crychic messages and editors.
func IsSafeLinkURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u == nil {
		return false
	}
	return slices.Contains(safeLinkProtocols, strings.ToLower(u.Scheme))
}

// IsValidMXC reports whether raw is a syntactically valid mxc:// content URI.
func IsValidMXC(raw string) bool {
	parsed, err := id.ContentURIString(raw).Parse()
	return err == nil && id.ValidateServerName(parsed.Homeserver) && id.IsValidMediaID(parsed.FileID)
}

// IsSlashCommandDoc reports whether doc currently holds a slash command draft
// (starting with "/" and not escaped with "//"). Markdown input rules stay
// inactive while typing slash commands.
func IsSlashCommandDoc(doc *richeditor.Node) bool {
	if doc == nil || doc.ChildCount() == 0 {
		return false
	}
	first := doc.FirstChild()
	if first == nil || first.Type.Name != "paragraph" {
		return false
	}
	text := strings.TrimLeft(first.TextContent(), " \t")
	return strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "//")
}

// Extensions returns the ordered richeditor extensions for opts.
// Arbitrary remote images, text alignment, highlight marks, and typography
// substitutions are excluded to keep documents faithful to Matrix HTML and
// prevent unintended network loads or code/Mermaid mangling.
func Extensions(opts Options) []richeditor.Extension {
	if opts.Profile == ProfilePlain {
		return plainExtensions(opts)
	}
	linkOpts := richeditor.LinkOptions{
		NoAutolink:    true,
		NoOpenOnClick: opts.OpenLink == nil,
		Open: func(href string) {
			if opts.OpenLink != nil && IsSafeLinkURL(href) {
				opts.OpenLink(href)
			}
		},
		Protocols: safeLinkProtocols,
	}
	starter := richeditor.StarterKit(richeditor.StarterOptions{
		Levels:       []int{1, 2, 3, 4, 5, 6},
		NoTypography: true,
		Link:         linkOpts,
	})

	excluded := map[string]bool{
		"image":     true,
		"textAlign": true,
		"highlight": true,
	}
	exts := make([]richeditor.Extension, 0, len(starter)+8+len(opts.ExtraExtensions))
	for _, e := range starter {
		if excluded[e.Name] {
			continue
		}
		if e.Name == "link" {
			e = wrapLinkExtension(e)
		}
		exts = append(exts, e)
	}

	if opts.Profile == ProfileMessage {
		exts = append(exts, richeditor.TableKit(richeditor.TableOptions{FullWidth: true}))
		exts = append(exts, richeditor.Details())
	}

	exts = append(exts,
		spoilerExtension(),
		mathExtension(),
		mentionExtension(),
		customEmoteExtension(),
	)
	exts = append(exts,
		clearFormattingExtension(),
		clipboardExtension(),
	)
	exts = append(exts, opts.ExtraExtensions...)

	if opts.Profile == ProfileMessage {
		exts = guardSlashCommandInputRules(exts)
	}
	return exts
}

// NewSchema builds the Matrix richeditor schema for profile.
func NewSchema(profile Profile) (*richeditor.Schema, error) {
	built, err := richeditor.Build(Extensions(Options{Profile: profile})...)
	if err != nil {
		return nil, err
	}
	return built.Schema, nil
}

// MessageSchema returns the shared cached ProfileMessage richeditor schema.
var MessageSchema = sync.OnceValue(func() *richeditor.Schema {
	s, err := NewSchema(ProfileMessage)
	if err != nil {
		panic(err)
	}
	return s
})

// NewSession builds a live richeditor.Session configured for Matrix editing.
func NewSession(opts Options) (*richeditor.Session, error) {
	return richeditor.NewSession(richeditor.SessionConfig{
		Extensions: Extensions(opts),
		Plugins:    opts.ExtraPlugins,
		ReadOnly:   opts.ReadOnly,
	})
}

// wrapLinkExtension tightens setLink and toggleLink commands to reject URLs
// outside safeLinkProtocols.
func wrapLinkExtension(ext richeditor.Extension) richeditor.Extension {
	origCommands := ext.Commands
	ext.Commands = func(s *richeditor.Schema) map[string]richeditor.CommandFactory {
		cmds := map[string]richeditor.CommandFactory{}
		if origCommands != nil {
			for k, v := range origCommands(s) {
				cmds[k] = v
			}
		}
		t := s.Marks["link"]
		hrefOf := func(a richeditor.Attrs) string {
			v, _ := a["href"].(string)
			return strings.TrimSpace(v)
		}
		setSafe := func(a richeditor.Attrs) richeditor.Command {
			href := hrefOf(a)
			return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
				if !IsSafeLinkURL(href) {
					return false
				}
				attrs := richeditor.Attrs{"href": href}
				if title, ok := a["title"].(string); ok && title != "" {
					attrs["title"] = title
				}
				return richeditor.SetMark(t, attrs)(st, dispatch)
			}
		}
		cmds["setLink"] = setSafe
		cmds["toggleLink"] = func(a richeditor.Attrs) richeditor.Command {
			return func(st *richeditor.State, dispatch func(*richeditor.Transaction)) bool {
				if richeditor.IsMarkActive(st, t, nil) {
					return richeditor.UnsetMark(t)(st, dispatch)
				}
				return setSafe(a)(st, dispatch)
			}
		}
		return cmds
	}
	return ext
}
