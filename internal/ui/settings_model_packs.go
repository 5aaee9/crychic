// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"

	"crychic/internal/theme"
)

type modelPackStatus int

const (
	modelPackNotInstalled modelPackStatus = iota
	modelPackReady
	modelPackDamaged
)

// modelPack is one downloadable row of a model pack list. A not-installed pack
// with zero DownloadBytes has no known size yet.
type modelPack struct {
	ID            string
	Title         string
	Status        modelPackStatus
	DiskBytes     int64
	DownloadBytes int64
}

type modelPackDownload struct {
	fraction float64
	total    int64
}

// modelPackRefresh adds a refresh button for lists backed by a remote catalog.
type modelPackRefresh struct {
	Run    func(context.Context) error
	OnOpen bool
	Label  func(*core.Scope) string
	Failed func(*core.Scope) string
}

// modelPackList configures the shared model list used by offline translation
// and voice transcription. Packs lists every known pack, including the
// common ones that are not installed. TestIDPrefix names the test IDs
// "<prefix>-models-*" and "<prefix>-model-*-<id>".
type modelPackList struct {
	TestIDPrefix string
	Title        func(*core.Scope) string
	Description  func(*core.Scope) string
	Summary      func(cx *core.Scope, packs []modelPack) string
	ShowAll      func(*core.Scope) string
	ShowCommon   func(*core.Scope) string
	NoMatches    func(*core.Scope) string
	Common       []string
	Packs        func() []modelPack
	Matches      func(id, query string) bool
	Install      func(ctx context.Context, id string, progress func(modelPackDownload)) error
	Remove       func(id string) error
	// Changed runs after every reload of Packs.
	Changed func()
	Refresh *modelPackRefresh
}

func modelPackRank(status modelPackStatus) int {
	switch status {
	case modelPackDamaged:
		return 0
	case modelPackReady:
		return 1
	default:
		return 2
	}
}

// visibleModelPacks returns the rows to show: everything matching query when
// showAll is set, otherwise the common packs plus any installed or damaged
// pack. Damaged packs sort first, then installed ones, then common order.
func visibleModelPacks(packs []modelPack, common map[string]int, showAll bool, query string, matches func(id, query string) bool) []modelPack {
	var visible []modelPack
	for _, p := range packs {
		_, isCommon := common[p.ID]
		if showAll {
			if !matches(p.ID, query) {
				continue
			}
		} else if !isCommon && p.Status == modelPackNotInstalled {
			continue
		}
		visible = append(visible, p)
	}
	slices.SortStableFunc(visible, func(x, y modelPack) int {
		if rx, ry := modelPackRank(x.Status), modelPackRank(y.Status); rx != ry {
			return cmp.Compare(rx, ry)
		}
		ix, okX := common[x.ID]
		iy, okY := common[y.ID]
		switch {
		case okX && okY:
			return cmp.Compare(ix, iy)
		case okX:
			return -1
		case okY:
			return 1
		}
		return strings.Compare(x.ID, y.ID)
	})
	return visible
}

func (a *App) modelPackListGroup(cx *core.Scope, cfg modelPackList) core.Node {
	packsSig := core.NewSignalFunc(cx, cfg.Packs(), nil)
	refreshingSig := core.NewSignal(cx, false)
	refreshErrSig := core.NewSignal(cx, "")
	showAllSig := core.NewSignal(cx, false)
	searchSig := core.NewSignal(cx, "")
	downloadsSig := core.NewSignalFunc(cx, map[string]modelPackDownload{}, nil)
	rowErrorsSig := core.NewSignalFunc(cx, map[string]string{}, nil)

	installs := make(map[string]*scopedOp)
	removing := newKeyedValues[string, bool](cx)

	reload := func() {
		packsSig.Set(cfg.Packs())
		if cfg.Changed != nil {
			cfg.Changed()
		}
	}

	setRowError := func(id, msg string) {
		next := maps.Clone(rowErrorsSig.GetUntracked())
		if msg == "" {
			delete(next, id)
		} else {
			next[id] = msg
		}
		rowErrorsSig.Set(next)
	}

	setDownload := func(id string, st *modelPackDownload) {
		next := maps.Clone(downloadsSig.GetUntracked())
		if st == nil {
			delete(next, id)
		} else {
			next[id] = *st
		}
		downloadsSig.Set(next)
	}

	triggerRefresh := func() {
		refresh := cfg.Refresh
		if refresh == nil {
			return
		}
		if runScopedOp(cx, scopedOpOptions{
			Busy:            refreshingSig,
			CancelOnDispose: true,
			Work:            refresh.Run,
			OnDone: func(err error) {
				if err != nil {
					if refresh.Failed != nil {
						refreshErrSig.Set(refresh.Failed(cx))
					}
					return
				}
				reload()
			},
		}) {
			refreshErrSig.Set("")
		}
	}
	if cfg.Refresh != nil && cfg.Refresh.OnOpen {
		triggerRefresh()
	}

	startInstall := func(id string) {
		op := installs[id]
		install := cfg.Install
		if cx.Disposed() || install == nil || op.Active() || removing.GetUntracked(id) {
			return
		}
		if op == nil {
			op = newScopedOp(cx)
			installs[id] = op
		}
		setRowError(id, "")
		setDownload(id, &modelPackDownload{})
		op.Start(0, func(ctx context.Context) error {
			lastPct := -1
			return install(ctx, id, func(p modelPackDownload) {
				pct := int(math.Round(p.fraction * 100))
				if p.total > 0 && pct == lastPct && p.fraction < 1.0 {
					return
				}
				lastPct = pct
				cx.Post(func() {
					// A retry can already own this row when progress arrives.
					if ctx.Err() == nil {
						setDownload(id, &p)
					}
				})
			})
		}, func(err error) {
			setDownload(id, nil)
			reload()
			if err != nil {
				setRowError(id, locales.SettingsModelDownloadFailed(cx))
			}
		})
	}

	cancelInstall := func(id string) {
		if op := installs[id]; op.Active() {
			op.Cancel()
			setDownload(id, nil)
			reload()
		}
	}

	removePack := func(id string) {
		remove := cfg.Remove
		if remove == nil || installs[id].Active() || removing.GetUntracked(id) {
			return
		}
		if runScopedOp(cx, scopedOpOptions{
			Work:    func(context.Context) error { return remove(id) },
			Finally: func() { removing.Set(id, false) },
			OnDone: func(err error) {
				reload()
				if err != nil {
					setRowError(id, locales.SettingsModelRemoveFailed(cx))
				}
			},
		}) {
			removing.Set(id, true)
			setRowError(id, "")
		}
	}

	commonIndex := make(map[string]int, len(cfg.Common))
	for i, id := range cfg.Common {
		commonIndex[id] = i
	}
	hasExtraPacks := func() bool {
		for _, p := range packsSig.Get() {
			if _, ok := commonIndex[p.ID]; !ok {
				return true
			}
		}
		return false
	}

	modelTestID := func(kind, id string) string { return cfg.TestIDPrefix + "-model-" + kind + "-" + id }
	listTestID := func(kind string) string { return cfg.TestIDPrefix + "-models-" + kind }

	removeButton := func(btnCx *core.Scope, id string) core.Node {
		button := a.adwIconButtonFunc(btnCx, lucide.Trash, func() string { return locales.SettingsModelRemove(btnCx) }, nil, func() { removePack(id) })
		button.Disabled = func() bool { return removing.Get(id) }
		return withTestID(button, modelTestID("remove", id))
	}

	downloadingLabel := func(rowCx *core.Scope, id string) string {
		st := downloadsSig.Get()[id]
		return locales.SettingsModelDownloading(rowCx, strconv.Itoa(int(math.Round(st.fraction*100))))
	}

	buildRow := func(rowCx *core.Scope, p modelPack) core.Node {
		id := p.ID
		subtitle := func() string {
			if _, ok := downloadsSig.Get()[id]; ok {
				return downloadingLabel(rowCx, id)
			}
			if msg := rowErrorsSig.Get()[id]; msg != "" {
				return msg
			}
			switch p.Status {
			case modelPackReady:
				return storageSize(p.DiskBytes)
			case modelPackDamaged:
				return locales.SettingsModelDamaged(rowCx)
			}
			if p.DownloadBytes > 0 {
				return locales.SettingsModelDownloadSize(rowCx, storageSize(p.DownloadBytes))
			}
			return ""
		}

		suffix := core.Show{
			When: func() bool { _, ok := downloadsSig.Get()[id]; return ok },
			Then: func(dlCx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), FlexShrink: core.NoShrink},
					Children: []core.Node{
						nsui.ProgressRing{
							Size:      uiPt(18),
							LineWidth: uiPt(2),
							Indeterminate: func() bool {
								st, ok := downloadsSig.Get()[id]
								return !ok || st.total <= 0
							},
							Value: func() float32 {
								return float32(downloadsSig.Get()[id].fraction * 100)
							},
							LabelFunc: func() string { return downloadingLabel(dlCx, id) },
						},
						withTestID(
							a.adwIconButtonFunc(dlCx, lucide.X, func() string { return locales.SettingsModelCancelDownload(dlCx) }, nil, func() { cancelInstall(id) }),
							modelTestID("cancel", id),
						),
					},
				}
			},
			Else: func(idleCx *core.Scope) core.Node {
				switch p.Status {
				case modelPackReady:
					return removeButton(idleCx, id)
				case modelPackDamaged:
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
						Children: []core.Node{
							withTestID(
								a.adwCompactButtonDisabled(idleCx, func() string { return locales.SettingsModelRepair(idleCx) }, adwButtonFlat, func() bool { return removing.Get(id) }, func() { startInstall(id) }),
								modelTestID("repair", id),
							),
							removeButton(idleCx, id),
						},
					}
				}
				return withTestID(
					a.adwIconButtonFunc(idleCx, lucide.Download, func() string { return locales.SettingsModelDownload(idleCx) }, nil, func() { startInstall(id) }),
					modelTestID("download", id),
				)
			},
		}

		return withTestID(
			a.adwActionRowFunc(rowCx, func() string { return p.Title }, subtitle, suffix, nil),
			modelTestID("row", id),
		)
	}

	var summarySuffix core.Node
	if refresh := cfg.Refresh; refresh != nil && refresh.Run != nil && refresh.Label != nil {
		summarySuffix = core.Show{
			When: refreshingSig.Get,
			Then: func(*core.Scope) core.Node {
				return adwRowTrailingIcon(nsui.Spinner{
					Size:      uiPt(14),
					LineWidth: uiPt(2),
					Tint:      func() core.Color { return a.roles().Accent },
				})
			},
			Else: func(btnCx *core.Scope) core.Node {
				return withTestID(
					a.adwIconButtonFunc(btnCx, lucide.RefreshCw, func() string { return refresh.Label(btnCx) }, nil, triggerRefresh),
					listTestID("refresh"),
				)
			},
		}
	}

	return a.adwPreferencesGroupFunc(
		cx,
		func() string { return cfg.Title(cx) },
		func() string { return cfg.Description(cx) },
		core.View{
			Children: []core.Node{
				withTestID(
					a.adwActionRowFunc(cx, func() string { return cfg.Summary(cx, packsSig.Get()) }, refreshErrSig.Get, summarySuffix, nil),
					listTestID("summary"),
				),
				core.Show{
					When: showAllSig.Get,
					Then: func(searchCx *core.Scope) core.Node {
						return core.Group{
							hairline(a),
							withTestID(
								a.adwSearchField(
									searchCx,
									searchSig,
									func() string { return locales.SettingsModelSearchLanguages(searchCx) },
									func() string { return locales.SettingsModelSearchLanguages(searchCx) },
									false,
									nil,
									searchSig.Set,
									core.Edges{Left: uiPt(12), Top: uiPt(8), Right: uiPt(12), Bottom: uiPt(8)},
								),
								listTestID("search"),
							),
						}
					},
				},
				core.Dynamic(func(listCx *core.Scope) core.Node {
					showAll := showAllSig.Get()
					query := ""
					if showAll {
						query = searchSig.Get()
					}
					visible := visibleModelPacks(packsSig.Get(), commonIndex, showAll, query, cfg.Matches)
					if len(visible) == 0 {
						return core.Group{
							hairline(a),
							a.adwActionRowFunc(listCx, func() string { return cfg.NoMatches(listCx) }, nil, nil, nil),
						}
					}
					nodes := make(core.Group, 0, len(visible)*2)
					for _, p := range visible {
						nodes = append(nodes, hairline(a), buildRow(listCx, p))
					}
					return nodes
				}),
				core.Show{
					When: func() bool { return showAllSig.Get() || hasExtraPacks() },
					Then: func(toggleCx *core.Scope) core.Node {
						return core.Group{
							hairline(a),
							withTestID(
								a.adwActionRowFunc(
									toggleCx,
									func() string {
										if showAllSig.Get() {
											return cfg.ShowCommon(toggleCx)
										}
										return cfg.ShowAll(toggleCx)
									},
									nil,
									adwRowTrailingIcon(core.Icon{
										SVGFunc: func() *core.SVG {
											if showAllSig.Get() {
												return lucide.ChevronUp()
											}
											return lucide.ChevronDown()
										},
										Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
									}),
									func() {
										next := !showAllSig.GetUntracked()
										if !next {
											searchSig.Set("")
										}
										showAllSig.Set(next)
									},
								),
								listTestID("toggle-all"),
							),
						}
					},
				},
			},
		},
	)
}
