// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog/log"
	"maunium.net/go/mautrix/event"

	"crychic/assets"
	"crychic/internal/locales"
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
			a.showToast(locales.DlSavedToast(cx, filepath.Base(path)))
		}
	})
}

// saveExampleScheme writes a copy of the bundled color scheme template to
// the path the user chooses.
func (a *App) saveExampleScheme(cx *core.Scope) {
	a.saveSchemeFile(cx, "example"+theme.SchemeFileExt, assets.SchemeExample, locales.AppearanceSchemeExampleSaveFailed)
}

// schemeExportData encodes family's light and dark pairing centered on
// selected as a .crychic_theme.yaml file.
func (a *App) schemeExportData(family string, selected theme.Variant) (filename string, data []byte, err error) {
	if selected.ID == "" {
		return "", nil, theme.ErrNotSchemeFile
	}
	var light, dark *theme.Ramp
	assign := func(v theme.Variant) {
		r := v.Ramp
		if v.Dark {
			dark = &r
		} else {
			light = &r
		}
	}
	assign(selected)
	if otherMembers := a.schemes.Get().Members(family, !selected.Dark); len(otherMembers) > 0 {
		other := otherMembers[0]
		if cur := a.variant(!selected.Dark); cur.Family == family {
			other = cur
		}
		assign(other)
	}
	name := strings.TrimSpace(selected.Name)
	if name == "" {
		name = family
	}
	if !selected.Custom {
		name += " Custom"
	}
	slug := theme.Slug(name)
	if slug == "" {
		slug = theme.Slug(family)
	}
	if slug == "" {
		slug = "scheme"
	}
	data, err = theme.FormatFile(name, light, dark)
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
	if a.forwardTarget == nil {
		return
	}
	subtitle := strings.TrimSpace(selected.Name)
	if subtitle == "" {
		subtitle = family
	}
	a.forwardTarget.Set(&forwardRequest{
		EvtTypes: []string{event.EventMessage.Type},
		File: &shareFileRequest{
			Name:     name,
			MIME:     "text/yaml",
			Subtitle: subtitle,
			Data:     data,
		},
	})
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
			log.Warn().Err(err).Msg("Could not import color scheme")
			if errors.Is(err, theme.ErrNotSchemeFile) {
				a.showToast(locales.AppearanceSchemeInvalid(cx))
			} else {
				a.showToast(locales.AppearanceSchemeImportFailed(cx))
			}
			return
		}
		for _, v := range vs {
			if v.Dark == dark {
				a.setScheme(dark, v.ID)
			}
		}
		a.showToast(locales.AppearanceSchemeImported(cx, vs[0].Family))
	})
}

func (a *App) importSchemeFile(file core.File) ([]theme.Variant, error) {
	dir := a.customSchemesDir()
	if dir == "" {
		return nil, errors.New("no config directory")
	}
	src, err := file.Open()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(src, maxSchemeFileBytes+1))
	if err = errors.Join(err, src.Close()); err != nil {
		return nil, err
	}
	if len(data) > maxSchemeFileBytes {
		return nil, theme.ErrNotSchemeFile
	}
	vs, err := theme.ParseFile(data)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Importing a scheme of the same name again replaces it.
	slug := theme.Slug(vs[0].Family)
	if err := os.WriteFile(filepath.Join(dir, slug+theme.SchemeFileExt), data, 0o600); err != nil {
		return nil, err
	}
	for _, legacyExt := range []string{".yaml", ".yml"} {
		_ = os.Remove(filepath.Join(dir, slug+legacyExt))
	}
	a.schemes.Set(a.loadSchemes())
	return vs, nil
}

// removeScheme deletes an imported family; appearances that showed it go
// back to the default scheme.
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
	for _, dark := range []bool{false, true} {
		if a.variant(dark).Family == family {
			a.setScheme(dark, "")
		}
	}
	a.schemes.Set(a.loadSchemes())
	a.showToast(locales.AppearanceSchemeRemoved(cx, family))
}
