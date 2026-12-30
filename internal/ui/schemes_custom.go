// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/rs/zerolog/log"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/assets"
	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// maxSchemeFileBytes bounds a scheme file; a real one is about 2 KB.
const maxSchemeFileBytes = 64 << 10

// customSchemesDir holds the scheme files the user imported, or is "" where
// the app has no config directory.
func (a *App) customSchemesDir() string {
	if a.dirs.Config == "" {
		return ""
	}
	return filepath.Join(a.dirs.Config, "schemes")
}

// loadSchemes is the built-in schemes and the ones the user imported.
func (a *App) loadSchemes() theme.Registry {
	dir := a.customSchemesDir()
	if dir == "" {
		return theme.Builtin
	}
	custom, errs := theme.LoadDir(dir)
	for _, err := range errs {
		log.Warn().Err(err).Msg("Skipping color scheme file")
	}
	return theme.Builtin.WithCustom(custom)
}

func (a *App) saveSchemeFile(cx *core.Scope, name string, data []byte, failMsg func(*core.Scope) string) {
	cx.SaveFile(core.SaveOptions{
		Name:      name,
		MIME:      "text/yaml",
		Types:     []string{theme.SchemeFileExt},
		TypesName: locales.AppearanceSchemeFileType(cx),
		Data:      data,
	}, func(saved bool, path string, err error) {
		switch {
		case err != nil:
			log.Warn().Err(err).Str("name", name).Msg("Could not save color scheme")
			a.showToast(failMsg(cx))
		case saved:
			a.showToast(locales.DlSavedToast(cx, savedToastName(path, name)))
		}
	})
}

// saveExampleScheme writes a copy of the bundled color scheme template to
// the path the user chooses.
func (a *App) saveExampleScheme(cx *core.Scope) {
	a.saveSchemeFile(cx, "example"+theme.SchemeFileExt, assets.SchemeExample, locales.AppearanceSchemeExampleSaveFailed)
}

// schemeExportData encodes all variants of family as a .crychic_theme.yaml
// file, keeping the original family name.
func (a *App) schemeExportData(family string, selected theme.Variant) (filename string, data []byte, err error) {
	if selected.ID == "" {
		return "", nil, theme.ErrNotSchemeFile
	}
	name := strings.TrimSpace(family)
	if name == "" {
		name = strings.TrimSpace(selected.Name)
	}
	var vs []theme.Variant
	for _, v := range a.schemes.Get().Variants {
		if v.Family == family {
			vs = append(vs, v)
		}
	}
	if len(vs) == 0 {
		vs = []theme.Variant{selected}
	}
	slug := theme.Slug(name)
	if slug == "" {
		slug = theme.Slug(selected.Name)
	}
	if slug == "" {
		slug = "scheme"
	}
	data, err = theme.FormatVariants(vs)
	if err != nil {
		return "", nil, err
	}
	return slug + theme.SchemeFileExt, data, nil
}

func (a *App) exportScheme(cx *core.Scope, family string, selected theme.Variant) {
	name, data, err := a.schemeExportData(family, selected)
	if err != nil {
		log.Warn().Err(err).Str("family", family).Msg("Could not format color scheme")
		a.showToast(locales.AppearanceSchemeExportFailed(cx))
		return
	}
	a.saveSchemeFile(cx, name, data, locales.AppearanceSchemeExportFailed)
}

func (a *App) openShareScheme(cx *core.Scope, family string, selected theme.Variant) {
	name, data, err := a.schemeExportData(family, selected)
	if err != nil {
		log.Warn().Err(err).Str("family", family).Msg("Could not format color scheme")
		a.showToast(locales.AppearanceSchemeExportFailed(cx))
		return
	}
	subtitle := strings.TrimSpace(family)
	if subtitle == "" {
		subtitle = strings.TrimSpace(selected.Name)
	}
	a.openForwardDialog(&forwardRequest{
		EvtTypes: []string{event.EventMessage.Type},
		File: &shareFileRequest{
			Name:     name,
			MIME:     "text/yaml",
			Subtitle: subtitle,
			Data:     data,
		},
	})
}

// isSchemeAttachment reports whether m is a readable .crychic_theme.yaml file message.
func isSchemeAttachment(m *state.Message) bool {
	if !isAttachmentMessage(m) || m.DecryptionError != "" || m.MsgType != string(event.MsgFile) {
		return false
	}
	name := strings.TrimSpace(cmp.Or(m.MediaFilename, m.Body))
	return strings.HasSuffix(strings.ToLower(name), theme.SchemeFileExt)
}

func (a *App) isSchemeImporting(mxc id.ContentURIString) bool {
	if mxc == "" || a.schemeImports == nil {
		return false
	}
	return a.schemeImports.Get()[mxc]
}

func (a *App) setSchemeImporting(mxc id.ContentURIString, active bool) {
	if mxc == "" || a.schemeImports == nil {
		return
	}
	cur := a.schemeImports.GetUntracked()
	next := make(map[id.ContentURIString]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	if active {
		next[mxc] = true
	} else {
		delete(next, mxc)
	}
	a.schemeImports.Set(next)
}

func schemeHasLowContrast(vs []theme.Variant) bool {
	return slices.ContainsFunc(vs, func(v theme.Variant) bool {
		return !theme.HasReadableContrast(v)
	})
}

func (a *App) applyImportedScheme(cx *core.Scope, vs []theme.Variant, targetDark bool) {
	if len(vs) == 0 {
		return
	}
	if schemeHasLowContrast(vs) {
		a.showToast(locales.AppearanceSchemeLowContrast(cx, vs[0].Family))
		return
	}
	curID := a.variant(targetDark).ID
	var picked string
	for _, v := range vs {
		if v.Dark != targetDark {
			continue
		}
		if v.ID == curID {
			picked = v.ID
			break
		}
		if picked == "" {
			picked = v.ID
		}
	}
	if picked != "" {
		a.setScheme(targetDark, picked)
	}
	a.showToast(locales.AppearanceSchemeImported(cx, vs[0].Family))
}

func (a *App) showSchemeImportError(cx *core.Scope, err error) {
	log.Warn().Err(err).Msg("Could not import color scheme")
	if errors.Is(err, theme.ErrNotSchemeFile) || errors.Is(err, media.ErrMediaTooLarge) {
		a.showToast(locales.AppearanceSchemeInvalid(cx))
	} else {
		a.showToast(locales.AppearanceSchemeImportFailed(cx))
	}
}

// importSchemeFromMessage fetches a shared .crychic_theme.yaml attachment within
// maxSchemeFileBytes, validates and saves it, and applies it when readable.
func (a *App) importSchemeFromMessage(cx *core.Scope, m *state.Message) {
	if !isSchemeAttachment(m) {
		return
	}
	mxc := m.MediaMXC
	if a.isSchemeImporting(mxc) {
		return
	}
	if m.MediaSize > maxSchemeFileBytes {
		a.showToast(locales.AppearanceSchemeInvalid(cx))
		return
	}
	fetch := a.fetchSchemeBytesFn
	if fetch == nil {
		if a.matrix == nil {
			return
		}
		fetch = a.matrix.Media().FetchBoundedBytes
	}
	encFile := m.MediaFile
	a.setSchemeImporting(mxc, true)
	runScopedOpResult(a.chatRootScope(), scopedOpResultOptions[[]byte]{
		CancelOnDispose: true,
		Finally:         func() { a.setSchemeImporting(mxc, false) },
		Guard:           a.sameMatrix(a.matrix),
		Work: func(ctx context.Context) ([]byte, error) {
			return fetch(ctx, mxc, encFile, maxSchemeFileBytes)
		},
		OnDone: func(data []byte, err error) {
			if cx.Disposed() {
				return
			}
			if err != nil {
				a.showSchemeImportError(cx, err)
				return
			}
			vs, err := a.importSchemeBytes(data)
			if err != nil {
				a.showSchemeImportError(cx, err)
				return
			}
			a.applyImportedScheme(cx, vs, a.isDark())
		},
	})
}

// schemeImportRow renders the flat action row/button shown on .crychic_theme.yaml
// attachments with an in-place spinner while fetching.
func (a *App) schemeImportRow(cx *core.Scope, msgAt func() *state.Message, textScale func() float32, compact bool) core.Node {
	importing := func() bool {
		m := msgAt()
		return m != nil && a.isSchemeImporting(m.MediaMXC)
	}
	label := func() string { return locales.AppearanceImportSchemeAction(cx) }
	pad := edgesXY(uiPt(11), uiPt(7))
	var radius core.Points
	var margin core.Edges
	if compact {
		pad = edgesXY(uiPt(10), uiPt(6))
		radius = uiPt(8)
		margin = core.Edges{Left: uiPt(46), Bottom: uiPt(4)}
	}
	return core.View{
		Role:      core.RoleButton,
		LabelFunc: label,
		OnPress:   func(core.PressEvent) { a.importSchemeFromMessage(cx, msgAt()) },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(7),
				Padding:      pad,
				Margin:       margin,
				CornerRadius: radius,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
				Active:       &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Show{
				When: importing,
				Then: func(*core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(13), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().Accent }}
				},
				Else: func(*core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Palette(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: scalePt(uiPt(14), textScale()), Color: a.roles().TextSecondary}
						},
					}
				},
			},
			core.Text{
				ContentFunc: label,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   scalePt(uiPt(12.5), textScale()),
						FontWeight: core.FontWeightMedium,
						Color:      a.roles().Text,
					}
				},
			},
		},
	}
}

// pickSchemeFile imports a scheme file the user picks and shows it in the
// appearance being edited, where it has a variant.
func (a *App) pickSchemeFile(cx *core.Scope, dark bool) {
	cx.PickFiles(core.PickFilesOptions{
		Types:     []string{theme.SchemeFileExt, ".yaml", ".yml"},
		TypesName: locales.AppearanceSchemeFileType(cx),
		Title:     locales.AppearanceImportScheme(cx),
		Button:    locales.CommonSelect(cx),
	}, func(files []core.File, err error) {
		if err != nil || len(files) == 0 {
			return
		}
		vs, err := a.importSchemeFile(files[0])
		if err != nil {
			a.showSchemeImportError(cx, err)
			return
		}
		a.applyImportedScheme(cx, vs, dark)
	})
}

func (a *App) importSchemeFile(file core.File) ([]theme.Variant, error) {
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(src, maxSchemeFileBytes+1))
	if err = errors.Join(err, src.Close()); err != nil {
		return nil, err
	}
	return a.importSchemeBytes(data)
}

func (a *App) importSchemeBytes(data []byte) ([]theme.Variant, error) {
	dir := a.customSchemesDir()
	if dir == "" {
		return nil, errors.New("no config directory")
	}
	if len(data) > maxSchemeFileBytes {
		return nil, theme.ErrNotSchemeFile
	}
	vs, err := theme.ParseFile(data)
	if err != nil {
		return nil, err
	}
	slug := theme.Slug(vs[0].Family)
	// Merge per-variant when an existing custom file for this family already
	// exists so incremental light/dark or flavor patches do not discard others.
	merged := mergeCustomSchemeFile(dir, slug, vs)
	// Re-encode parsed variants so only canonical YAML reaches disk.
	canonical, err := theme.FormatVariants(merged)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, slug+theme.SchemeFileExt), canonical, 0o600); err != nil {
		return nil, err
	}
	for _, legacyExt := range []string{".yaml", ".yml"} {
		_ = os.Remove(filepath.Join(dir, slug+legacyExt))
	}
	a.schemes.Set(a.loadSchemes())
	return vs, nil
}

func mergeCustomSchemeFile(dir, slug string, incoming []theme.Variant) []theme.Variant {
	for _, ext := range []string{theme.SchemeFileExt, ".yaml", ".yml"} {
		raw, err := os.ReadFile(filepath.Join(dir, slug+ext))
		if err != nil {
			continue
		}
		existing, err := theme.ParseFile(raw)
		if err != nil || len(existing) == 0 {
			break
		}
		out := slices.Clone(existing)
		for _, v := range incoming {
			replaced := false
			for i := range out {
				if out[i].ID == v.ID {
					out[i] = v
					replaced = true
					break
				}
			}
			if !replaced {
				out = append(out, v)
			}
		}
		return out
	}
	return incoming
}

// removeScheme deletes an imported family; overridden built-in variants
// revert in place, while custom-only variants fall back to the default.
func (a *App) removeScheme(cx *core.Scope, family string) {
	dir, slug := a.customSchemesDir(), theme.Slug(family)
	for _, ext := range []string{theme.SchemeFileExt, ".yaml", ".yml"} {
		err := os.Remove(filepath.Join(dir, slug+ext))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn().Err(err).Msg("Could not remove color scheme")
			a.showToast(locales.AppearanceSchemeRemoveFailed(cx))
			return
		}
	}
	next := a.loadSchemes()
	a.schemes.Set(next)
	for _, dark := range []bool{false, true} {
		var chosen string
		if dark && a.darkScheme != nil {
			chosen = a.darkScheme.Get()
		} else if !dark && a.lightScheme != nil {
			chosen = a.lightScheme.Get()
		}
		if chosen != "" && next.Lookup(chosen, dark).ID != chosen {
			a.setScheme(dark, "")
		}
	}
	a.showToast(locales.AppearanceSchemeRemoved(cx, family))
}
