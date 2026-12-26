// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic"
	"crychic/assets"
	"crychic/internal/config"
	"crychic/internal/locales"
)

const (
	// The first check waits for startup to settle.
	updateFirstCheck    = 30 * time.Second
	updateCheckInterval = 24 * time.Hour
)

// updateState is what Crychic shows of its own updates, which it checks for
// itself rather than through NSGo's alerts.
type updateState struct {
	// offer is the newer release the last check found, nil for none.
	offer *core.Signal[*updater.Update]
	// checking is a check in flight; upToDate says the last manual one found nothing.
	checking, upToDate *core.Signal[bool]
	autoCheck          *core.Memo[bool]
	// detailOpen shows the offer's details, with its notes.
	detailOpen, notesExpanded *core.Signal[bool]
	notesLoading              *core.Signal[bool]
	notesMarkdown             *core.Signal[string]
	notesOffer                *updater.Update
	// restartAsk asks to restart into the downloaded update.
	restartAsk *core.Signal[bool]
}

func (a *App) initUpdates(cx *core.Scope) {
	a.update = updateState{
		offer:         core.NewSignal[*updater.Update](cx, nil),
		checking:      core.NewSignal(cx, false),
		upToDate:      core.NewSignal(cx, false),
		autoCheck:     prefMemo(cx, a, func(p config.Preferences) bool { return !p.NoUpdateChecks }),
		detailOpen:    core.NewSignal(cx, false),
		notesExpanded: core.NewSignal(cx, false),
		notesLoading:  core.NewSignal(cx, false),
		notesMarkdown: core.NewSignal(cx, ""),
		restartAsk:    core.NewSignal(cx, false),
	}
	if !a.updatesSelf(cx) {
		return
	}
	var scheduled func()
	scheduled = func() {
		if a.update.autoCheck.GetUntracked() {
			a.checkForUpdate(cx, true)
		}
		cx.AfterFunc(updateCheckInterval, scheduled)
	}
	cx.AfterFunc(updateFirstCheck, scheduled)
}

// updatesSelf reports whether this copy updates itself from its channel's feed.
func (a *App) updatesSelf(cx *core.Scope) bool {
	return crychic.Channel != "" && updater.Status(cx).Capability.Channels
}

func (a *App) setUpdateAutoCheck(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.NoUpdateChecks = !on })
}

func (a *App) setUpdateChannel(cx *core.Scope, channel string) {
	if updater.Status(cx).Channel == channel {
		return
	}
	updater.SetChannel(cx, channel)
	a.update.offer.Set(nil)
	a.update.upToDate.Set(false)
	a.update.notesOffer = nil
	a.update.notesLoading.Set(false)
	a.update.notesMarkdown.Set("")
}

// checkForUpdate finds a newer release; a manual check also says when there is none or it failed.
func (a *App) checkForUpdate(cx *core.Scope, background bool) {
	if a.update.checking.GetUntracked() {
		return
	}
	a.update.checking.Set(true)
	a.update.upToDate.Set(false)
	updater.Find(cx, background, func(u updater.Update) {
		a.update.checking.Set(false)
		switch {
		case u.Found():
			a.update.offer.Set(&u)
			if !background {
				a.openUpdateDetails(cx)
			}
		case background:
		case u.Err != nil:
			a.showToast(locales.UpdateCheckFailed(cx))
		default:
			a.update.offer.Set(nil)
			a.update.upToDate.Set(true)
		}
	})
}

// updatePhase is the in-app update's download state.
func (a *App) updatePhase(cx *core.Scope) updater.Phase { return updater.Status(cx).Phase }

// updateListed reports whether the downloads list shows the update.
func (a *App) updateListed(cx *core.Scope) bool {
	return a.update.offer.Get() != nil || a.updatePhase(cx) != updater.PhaseIdle
}

// updateProgress is the update download's share done, 0 to 100.
func (a *App) updateProgress(cx *core.Scope) float32 {
	st := updater.Status(cx)
	if st.Total <= 0 {
		return 0
	}
	return min(float32(st.Loaded)*100/float32(st.Total), 100)
}

func (a *App) downloadUpdate(cx *core.Scope) {
	u := a.update.offer.GetUntracked()
	if u == nil {
		return
	}
	a.download(cx, *u, true)
}

// download downloads u. When findAgain, a package gone from every source, as a
// newer build replaced it in the feed, has the newer build offered and downloaded.
func (a *App) download(cx *core.Scope, u updater.Update, findAgain bool) {
	updater.Download(cx, u, func(err error) {
		switch {
		case findAgain && errors.Is(err, updater.ErrGone):
			updater.Find(cx, false, func(newer updater.Update) {
				if !newer.Found() || newer.Version == u.Version {
					a.showToast(locales.UpdateDownloadFailed(cx))
					return
				}
				a.update.offer.Set(&newer)
				a.download(cx, newer, false)
			})
		case err != nil:
			a.showToast(locales.UpdateDownloadFailed(cx))
		default:
			a.update.restartAsk.Set(true)
		}
	})
}

// updateVersion returns the offered or staged release version, or "" if unknown.
func (a *App) updateVersion(cx *core.Scope) string {
	if u := a.update.offer.Get(); u != nil && u.Version != "" {
		return u.Version
	}
	return updater.Status(cx).Available.Version
}

// updateRowButton renders a compact inline action button suited for list cards.
func (a *App) updateRowButton(label func() string, kind adwButtonKind, onPress func()) core.Node {
	return nsui.Button{
		TextFunc:  label,
		TextStyle: core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightSemibold},
		Variant:   kind.variant(),
		Style:     core.Style{Height: core.Pt(uiPt(28)), CornerRadius: uiPt(7), FlexShrink: core.NoShrink},
		OnPress:   onPress,
	}
}

// updateRow is the update's entry at the top of the downloads list.
func (a *App) updateRow(cx *core.Scope) core.Node {
	title := func() string {
		if v := a.updateVersion(cx); v != "" {
			return v
		}
		if a.updatePhase(cx) == updater.PhaseReady {
			return locales.UpdateReadyTitle(cx)
		}
		return locales.UpdateDetailsTitle(cx)
	}
	subtitle := func() string {
		st := updater.Status(cx)
		switch st.Phase {
		case updater.PhaseDownloading:
			if st.Total > 0 {
				return locales.DlProgress(cx, formatByteSize(st.Loaded), formatByteSize(st.Total), fmt.Sprintf("%.0f", a.updateProgress(cx)))
			}
			return locales.AttachDownloading(cx)
		case updater.PhaseInstalling:
			return locales.UpdateInstalling(cx)
		case updater.PhaseReady:
			return locales.UpdateReadyRow(cx)
		}
		if u := a.update.offer.Get(); u != nil && u.Size > 0 {
			return locales.UpdateRowAvailable(cx, formatByteSize(u.Size))
		}
		return locales.UpdateDetailsTitle(cx)
	}
	return withTestID(core.View{
		OnPress: func(core.PressEvent) {
			if a.update.offer.GetUntracked() != nil {
				a.downloadsOpen.Set(false)
				a.openUpdateDetails(cx)
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(10),
				Padding: edgesXY(uiPt(12), uiPt(10)), CornerRadius: uiPt(10),
				Background: p.Card, BorderWidth: 1, BorderColor: p.Border,
			}
			if a.update.offer.Get() != nil {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Background: p.Hover}
			}
			return st
		},
		Children: []core.Node{
			core.SVGView{
				SVG:   assets.AppLogo(),
				Style: core.Style{Width: core.Pt(uiPt(34)), Height: core.Pt(uiPt(34)), FlexShrink: core.NoShrink},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(3)},
				Children: []core.Node{
					core.Text{
						ContentFunc:   title,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
						},
					},
					core.Text{
						ContentFunc:   subtitle,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(11.5), Color: a.roles().TextMuted, FontVariant: core.FontTabularNums}
						},
					},
				},
			},
			core.Show{
				When: func() bool {
					p := a.updatePhase(cx)
					return p == updater.PhaseDownloading || p == updater.PhaseInstalling
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pt(uiPt(28)), Height: core.Pt(uiPt(28)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.updatePhase(cx) == updater.PhaseInstalling },
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
								},
								Else: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value:         func() float32 { return a.updateProgress(cx) },
										Indeterminate: func() bool { return updater.Status(cx).Total <= 0 },
										Size:          uiPt(20),
										LineWidth:     uiPt(2.2),
										Tint:          func() core.Color { return a.roles().Accent },
									}
								},
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return a.updatePhase(cx) == updater.PhaseReady },
						Then: func(cx *core.Scope) core.Node {
							return a.updateRowButton(func() string { return locales.UpdateRestart(cx) }, adwButtonSuggested, func() {
								a.downloadsOpen.Set(false)
								a.update.restartAsk.Set(true)
							})
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool {
									u := a.update.offer.Get()
									return u != nil && (u.Size > 0 || u.Page != "")
								},
								Then: func(cx *core.Scope) core.Node {
									return a.updateRowButton(func() string { return locales.UpdateDownload(cx) }, adwButtonRegular, func() {
										u := a.update.offer.GetUntracked()
										if u == nil {
											return
										}
										if u.Size > 0 {
											a.downloadUpdate(cx)
										} else if u.Page != "" {
											cx.OpenURL(u.Page, nil)
										}
									})
								},
							}
						},
					}
				},
			},
		},
	}, "downloads-update")
}

// updateWaiting reports an update the user has not acted on: found and not downloading, or downloaded and not installed.
func (a *App) updateWaiting(cx *core.Scope) bool {
	switch a.updatePhase(cx) {
	case updater.PhaseIdle:
		return a.update.offer.Get() != nil
	case updater.PhaseReady:
		return true
	}
	return false
}

// updateNotesShown is how many note blocks/list items the details show before Show All.
const updateNotesShown = 6

// combineUpdateNotesMarkdown joins per-release Markdown newest first, adding a
// version heading before each section when several releases are included.
func combineUpdateNotesMarkdown(releases []updater.Release, sections []string) string {
	var parts []string
	for i, md := range sections {
		md = strings.TrimSpace(md)
		if md == "" {
			continue
		}
		if len(releases) > 1 && i < len(releases) && releases[i].Version != "" {
			md = "## " + releases[i].Version + "\n\n" + md
		}
		parts = append(parts, md)
	}
	return strings.Join(parts, "\n\n")
}

// truncateNotesDocument caps a parsed release notes document at maxItems
// headings, paragraphs, and list items, dropping any orphan trailing heading.
func truncateNotesDocument(doc textview.Document, maxItems int) (textview.Document, bool) {
	if maxItems <= 0 {
		return doc, false
	}
	var kept []textview.Block
	count := 0
	for i, blk := range doc.Blocks {
		if count >= maxItems {
			return textview.Document{Blocks: kept}, true
		}
		if list, ok := blk.(textview.List); ok {
			rem := maxItems - count
			if len(list.Items) > rem {
				short := list
				short.Items = list.Items[:rem]
				kept = append(kept, short)
				return textview.Document{Blocks: kept}, true
			}
			kept = append(kept, list)
			count += len(list.Items)
			continue
		}
		kept = append(kept, blk)
		count++
		if _, isHeading := blk.(textview.Heading); isHeading && count == maxItems && i+1 < len(doc.Blocks) {
			kept = kept[:len(kept)-1]
			return textview.Document{Blocks: kept}, true
		}
	}
	return doc, false
}

// loadUpdateNotes reads the notes of the releases since the running one, newest first.
func (a *App) loadUpdateNotes(cx *core.Scope, u *updater.Update) {
	if a.update.notesOffer == u {
		return
	}
	a.update.notesOffer = u
	a.update.notesMarkdown.Set("")
	releases := u.Releases
	if len(releases) == 0 {
		a.update.notesLoading.Set(false)
		return
	}
	a.update.notesLoading.Set(true)
	sections := make([]string, len(releases))
	left := len(releases)
	for i, r := range releases {
		updater.LoadNotes(cx, r.Notes, func(markdown string, _ error) {
			sections[i] = markdown
			if left--; left == 0 && a.update.offer.GetUntracked() == u {
				a.update.notesLoading.Set(false)
				a.update.notesMarkdown.Set(combineUpdateNotesMarkdown(releases, sections))
			}
		})
	}
}

func (a *App) openUpdateDetails(cx *core.Scope) {
	u := a.update.offer.GetUntracked()
	if u == nil {
		return
	}
	a.downloadsOpen.Set(false)
	if a.update.notesOffer != u {
		a.update.notesExpanded.Set(false)
	}
	a.loadUpdateNotes(cx, u)
	a.update.detailOpen.Set(true)
}

func (a *App) updateNotesTextViewStyle(part textview.Part) core.Style {
	p := a.roles()
	switch part {
	case textview.PartRoot:
		return core.Style{
			FlexGrow:       1,
			MinWidth:       core.Pt(0),
			FontSize:       uiPt(13),
			LineHeight:     uiPt(19),
			Color:          p.Text,
			Gap:            uiPt(6),
			SelectionColor: p.Selection,
		}
	case textview.PartHeading:
		return core.Style{FontWeight: core.FontWeightBold, Color: p.Text, Margin: core.Edges{Top: uiPt(4)}}
	case textview.PartHeading1, textview.PartHeading2:
		return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(19), FontWeight: core.FontWeightBold}
	case textview.PartHeading3, textview.PartHeading4, textview.PartHeading5, textview.PartHeading6:
		return core.Style{FontSize: uiPt(13), LineHeight: uiPt(18), FontWeight: core.FontWeightSemibold, Color: p.TextSecondary}
	case textview.PartList:
		return core.Style{Gap: uiPt(4)}
	default:
		return a.messageTextViewStyle(part, nil, 0.93)
	}
}

// updateDetailsDialog shows what an update brings: the new version first, then its metadata and notes.
func (a *App) updateDetailsDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.update.detailOpen.Set(false) }
	offer := func() updater.Update {
		if u := a.update.offer.Get(); u != nil {
			return *u
		}
		return updater.Update{}
	}
	type parsedNotes struct {
		full      textview.Document
		short     textview.Document
		truncated bool
	}
	notesDoc := core.NewMemoFunc(cx, func() parsedNotes {
		md := a.update.notesMarkdown.Get()
		if md == "" {
			return parsedNotes{}
		}
		full := rewriteDocumentLinks(textview.ParseWith(md, textview.Options{NoHTML: true}))
		short, truncated := truncateNotesDocument(full, updateNotesShown)
		return parsedNotes{full: full, short: short, truncated: truncated}
	}, func(a, b parsedNotes) bool { return false })

	metaLine := func() string {
		u := offer()
		parts := []string{locales.UpdateDetailsCurrent(cx, crychic.Version)}
		if u.Size > 0 {
			parts = append(parts, formatByteSize(u.Size))
		}
		if !u.Published.IsZero() {
			parts = append(parts, locales.DateYearMonthDay(cx, u.Published.Local()))
		}
		return strings.Join(parts, " · ")
	}

	hoveredLink := core.NewSignal(cx, "")
	notesHighlighter := highlight.New(cx)

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.update.detailOpen.Get() && a.update.offer.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if a.updatePhase(cx) == updater.PhaseReady {
				return locales.UpdateReadyTitle(cx)
			}
			return locales.UpdateDetailsTitle(cx)
		},
		Width: uiPt(440),
		Body: []core.Node{
			// Pinned version hero
			core.View{
				Style: core.Style{
					Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(14),
					Padding:    core.Edges{Left: uiPt(20), Top: uiPt(16), Right: uiPt(20), Bottom: uiPt(14)},
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.SVGView{
						SVG:   assets.AppLogo(),
						Style: core.Style{Width: core.Pt(uiPt(48)), Height: core.Pt(uiPt(48)), FlexShrink: core.NoShrink},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(4)},
						Children: []core.Node{
							core.Text{
								ContentFunc:   func() string { return offer().Version },
								MaxLines:      2,
								EllipsizeMode: core.EllipsizeTail,
								Selectable:    core.SelectableOn,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(16.5), FontWeight: core.FontWeightBold, Color: a.roles().Text}
								},
							},
							core.Text{
								ContentFunc: metaLine,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted, FontVariant: core.FontTabularNums}
								},
							},
						},
					},
				},
			},
			// Release notes card (scrollable when expanded)
			core.Show{
				When: func() bool { return a.update.notesLoading.Get() || a.update.notesMarkdown.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Edges{Left: uiPt(20), Right: uiPt(20), Bottom: uiPt(16)}, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Background:   p.Card,
										BorderWidth:  1,
										BorderColor:  p.Border,
										CornerRadius: uiPt(10),
										Overflow:     core.Hidden,
										MinHeight:    core.Pt(uiPt(56)),
									}
								},
								Children: []core.Node{
									core.Show{
										When: a.update.notesLoading.Get,
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{
													Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
													Gap: uiPt(8), MinHeight: core.Pt(uiPt(56)), Padding: edgesXY(uiPt(14), uiPt(12)),
												},
												Children: []core.Node{
													nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }},
													core.Text{
														ContentFunc: func() string { return locales.ModalLoading(cx) },
														StyleFunc:   func() core.Style { return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted} },
													},
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Scroll{
												Style: core.Style{MaxHeight: core.Pt(uiPt(280))},
												Children: []core.Node{
													core.View{
														Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(12)), Gap: uiPt(8)},
														Children: []core.Node{
															a.adwLinkContextMenu(cx, textview.TextView{
																DocumentFunc: func() textview.Document {
																	pn := notesDoc.Get()
																	if !a.update.notesExpanded.Get() && pn.truncated {
																		return pn.short
																	}
																	return pn.full
																},
																CustomSpan: func(c textview.Custom) core.Span {
																	return a.linkCustomSpan(cx, c, nil, hoveredLink)
																},
																Selectable:        true,
																OpenLinks:         true,
																Highlighter:       notesHighlighter,
																CodeBlockMaxLines: 8,
																StyleOf:           a.updateNotesTextViewStyle,
															}, hoveredLink),
															core.Show{
																When: func() bool {
																	return !a.update.notesExpanded.Get() && notesDoc.Get().truncated
																},
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style: core.Style{AlignItems: core.AlignStart},
																		Children: []core.Node{
																			base.Button{
																				LabelFunc: func() string { return locales.UpdateShowAll(cx) },
																				OnPress:   func(core.PressEvent) { a.update.notesExpanded.Set(true) },
																				StyleFunc: func() core.Style {
																					return core.Style{
																						Padding:      edgesXY(0, uiPt(2)),
																						CornerRadius: uiPt(4),
																						Cursor:       core.CursorPointer,
																						FocusVisible: nsui.FocusRing(uiPt(2)),
																					}
																				},
																				Children: []core.Node{
																					core.Text{
																						ContentFunc: func() string { return locales.UpdateShowAll(cx) },
																						StyleFunc: func() core.Style {
																							return core.Style{
																								FontSize:   uiPt(12.5),
																								FontWeight: core.FontWeightSemibold,
																								Color:      a.roles().Accent,
																								Hover:      &core.Style{TextDecoration: core.TextDecorationUnderline},
																							}
																						},
																					},
																				},
																			},
																		},
																	}
																},
															},
														},
													},
												},
											}
										},
									},
								},
							},
						},
					}
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.UpdateLater(cx) }, adwButtonRegular, closeDialog),
			core.Show{
				When: func() bool {
					p := a.updatePhase(cx)
					return p == updater.PhaseReady || p == updater.PhaseInstalling
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButtonBusy(cx, func() string { return locales.UpdateRestartNow(cx) }, adwButtonSuggested,
						func() bool { return a.updatePhase(cx) == updater.PhaseInstalling },
						func() bool { return a.updatePhase(cx) == updater.PhaseInstalling },
						func() { a.restartToUpdate(cx) })
				},
				Else: func(cx *core.Scope) core.Node {
					return a.adwCompactButtonBusy(cx, func() string { return locales.UpdateDownload(cx) }, adwButtonSuggested,
						func() bool {
							if a.updatePhase(cx) == updater.PhaseDownloading {
								return true
							}
							u := offer()
							return u.Size <= 0 && u.Page == ""
						},
						func() bool { return a.updatePhase(cx) == updater.PhaseDownloading },
						func() {
							u := a.update.offer.GetUntracked()
							if u == nil {
								return
							}
							closeDialog()
							if u.Size > 0 {
								a.downloadUpdate(cx)
								a.downloadsOpen.Set(true)
							} else if u.Page != "" {
								cx.OpenURL(u.Page, nil)
							}
						})
				},
			},
		},
	})
}

// installUpdateOnQuit leaves the downloaded update to install as Crychic quits.
func (a *App) installUpdateOnQuit(cx *core.Scope) {
	a.update.restartAsk.Set(false)
	updater.InstallOnQuit(cx)
}

func (a *App) restartToUpdate(cx *core.Scope) {
	if a.updatePhase(cx) == updater.PhaseInstalling {
		return
	}
	updater.Install(cx, func(err error) {
		if err != nil {
			a.showToast(locales.UpdateInstallFailed(cx))
			return
		}
		a.update.restartAsk.Set(false)
		a.update.detailOpen.Set(false)
	})
}

// updateRestartDialog asks to restart once the update downloaded; a call in progress defers it until it ends.
func (a *App) updateRestartDialog(cx *core.Scope) core.Node {
	installing := func() bool { return a.updatePhase(cx) == updater.PhaseInstalling }
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.update.restartAsk.Get() && !a.activeCall.Get().Active() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && !installing() {
				a.update.restartAsk.Set(false)
			}
		},
		TitleFunc: func() string { return locales.UpdateReadyTitle(cx) },
		Width:     uiPt(400),
		Body: []core.Node{
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(14),
					Padding:    core.Edges{Left: uiPt(20), Top: uiPt(16), Right: uiPt(20), Bottom: uiPt(16)},
				},
				Children: []core.Node{
					core.SVGView{
						SVG:   assets.AppLogo(),
						Style: core.Style{Width: core.Pt(uiPt(44)), Height: core.Pt(uiPt(44)), FlexShrink: core.NoShrink},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(4)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.updateVersion(cx) != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc:   func() string { return a.updateVersion(cx) },
										MaxLines:      2,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(15), FontWeight: core.FontWeightBold, Color: a.roles().Text}
										},
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.UpdateReadyBody(cx) },
								StyleFunc: func() core.Style {
									p := a.roles()
									c := p.Text
									if a.updateVersion(cx) != "" {
										c = p.TextSecondary
									}
									return core.Style{FontSize: uiPt(13), LineHeight: uiPt(19), Color: c}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButtonDisabled(cx, func() string { return locales.UpdateInstallOnQuit(cx) }, adwButtonRegular, installing, func() { a.installUpdateOnQuit(cx) }),
			a.adwCompactButtonBusy(cx, func() string { return locales.UpdateRestartNow(cx) }, adwButtonSuggested, installing, installing, func() { a.restartToUpdate(cx) }),
		},
	})
}
