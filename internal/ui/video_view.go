// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/rs/zerolog/log"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/media"
	"crychic/internal/theme"
)

const (
	videoControlsHideDelay = 3 * time.Second
	videoScrubRailHeight   = float32(4)
	videoScrubBarHeight    = core.Points(24)
	videoScrubDragThresh   = float32(3)
)

// formatMediaDuration writes d as a player does: m:ss, or h:mm:ss from an
// hour on.
func formatMediaDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d.Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// videoBadges marks a video's thumbnail with a play button in its middle
// and, when known, its length in a corner. Presses reach the thumbnail.
// The thumbnail's box must be positioned.
func (a *App) videoBadges(duration func() time.Duration, playSize core.Points) core.Node {
	return core.Group{
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:       core.Absolute,
				Top:            core.Pt(0),
				Left:           core.Pt(0),
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(playSize),
							Height:         core.Pt(playSize),
							CornerRadius:   uiPt(999),
							Background:     a.roles().Popover,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.Play(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: playSize * 0.45, Color: a.roles().Text}
							},
						},
					},
				},
			},
		},
		core.Show{
			When: func() bool { return duration() > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{
					PointerEvents: core.PointerEventsNone,
					StyleFunc: func() core.Style {
						return core.Style{
							Position:     core.Absolute,
							Right:        core.Pt(uiPt(6)),
							Bottom:       core.Pt(uiPt(6)),
							Padding:      edgesXY(uiPt(6), uiPt(2)),
							CornerRadius: uiPt(6),
							Background:   a.roles().Popover,
						}
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return formatMediaDuration(duration()) },
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:    uiPt(11.5),
									FontWeight:  core.FontWeightMedium,
									FontVariant: core.FontTabularNums,
									Color:       a.roles().Text,
								}
							},
						},
					},
				}
			},
		},
	}
}

// videoSource is where the player opens a video: its local copy, or a
// chunk-cached HTTP range stream from the homeserver.
type videoSource struct {
	mxc    id.ContentURIString
	mime   string
	path   string
	stream *media.StreamReader
}

// videoLoad is a video to open and whether it may stream.
type videoLoad struct {
	ref    media.FileRef
	stream bool
}

// videoDownload is how much of a video's local copy has arrived.
type videoDownload struct {
	mxc        id.ContentURIString
	downloaded int64
	total      int64
}

// videoStageControl bridges videoStage loading state and manual refresh to
// the surrounding lightbox chrome.
type videoStageControl struct {
	loading *core.Signal[bool]
	refresh func()
}

type videoScrubState struct {
	active bool
	frac   float64
}

// videoStage plays the media viewer's video. An unencrypted video streams via
// chunk-cached HTTP range requests when the homeserver supports byte ranges;
// otherwise, or when streaming fails, it plays from a local copy in the media
// cache, with its thumbnail and download progress shown until ready.
// openExternally hands the video to another app when it cannot play.
func (a *App) videoStage(cx *core.Scope, onLayout func(core.Bounds), openExternally func(), ctrl *videoStageControl) core.Node {
	target := func() *lightboxTarget {
		if t := a.lightbox.Get(); t != nil && t.IsVideo && t.MXC != "" {
			return t
		}
		return nil
	}
	download := core.NewSignal(cx, videoDownload{})
	// streamFailed names the video the player could not stream, and
	// playFailed the one it refused to play from its local copy.
	streamFailed := core.NewSignal[id.ContentURIString](cx, "")
	playFailed := core.NewSignal[id.ContentURIString](cx, "")
	cx.Effect(func() {
		if target() == nil {
			streamFailed.Set("")
			playFailed.Set("")
		}
	})

	var lastStream *media.StreamReader
	closeLastStream := func(keep *media.StreamReader) {
		if lastStream != nil && lastStream != keep {
			_ = lastStream.Close()
		}
		lastStream = keep
	}
	cx.Cleanup(func() {
		closeLastStream(nil)
	})

	fileRes := core.NewResource(
		cx,
		func() (videoLoad, bool) {
			t := target()
			if t == nil || (a.matrix == nil && a.videoFileFn == nil) {
				return videoLoad{}, false
			}
			return videoLoad{
				ref:    media.FileRef{MXC: t.MXC, File: t.EncFile, Name: t.Filename, MIME: t.MIME, Size: t.Size},
				stream: a.videoFileFn == nil && streamFailed.Get() != t.MXC,
			}, true
		},
		func(ctx context.Context, load videoLoad, info core.ResourceInfo) (videoSource, error) {
			mxc := load.ref.MXC
			if a.videoFileFn != nil {
				path, err := a.videoFileFn(ctx, load.ref)
				return videoSource{mxc: mxc, mime: load.ref.MIME, path: path}, err
			}
			mgr := a.matrix.Media()
			if info.Refetching {
				mgr.InvalidateMediaFile(ctx, mxc, load.ref.File)
			}
			if path, ok := mgr.CachedMediaFile(ctx, load.ref); ok {
				return videoSource{mxc: mxc, mime: load.ref.MIME, path: path}, nil
			}
			if load.stream {
				if sr, ok := mgr.OpenStream(ctx, load.ref); ok {
					return videoSource{mxc: mxc, mime: load.ref.MIME, stream: sr}, nil
				}
			}
			path, err := mgr.MediaFile(ctx, load.ref, func(downloaded, total int64) {
				cx.Post(func() { download.Set(videoDownload{mxc: mxc, downloaded: downloaded, total: total}) })
			})
			return videoSource{mxc: mxc, mime: load.ref.MIME, path: path}, err
		},
	)
	source := func() (videoSource, bool) {
		t := target()
		if src, ok := fileRes.Get(); ok && t != nil && src.mxc == t.MXC && (src.path != "" || src.stream != nil) {
			return src, true
		}
		return videoSource{}, false
	}
	cx.Effect(func() {
		src, ok := source()
		if ok && src.stream != nil {
			closeLastStream(src.stream)
		} else {
			closeLastStream(nil)
		}
	})

	downloadErr := func() error {
		if target() == nil || fileRes.Loading() {
			return nil
		}
		return fileRes.Err()
	}
	failed := func() bool {
		t := target()
		return t != nil && (playFailed.Get() == t.MXC || downloadErr() != nil)
	}
	progress := func() (float32, bool) {
		t := target()
		d := download.Get()
		if t == nil || d.mxc != t.MXC || d.total <= 0 {
			return 0, false
		}
		return min(float32(d.downloaded)*100/float32(d.total), 100), true
	}
	refreshVideo := func() {
		if target() == nil || fileRes.Loading() {
			return
		}
		cx.Batch(func() {
			streamFailed.Set("")
			playFailed.Set("")
			download.Set(videoDownload{})
			fileRes.Mutate(videoSource{})
			fileRes.Refetch()
		})
	}
	if ctrl != nil {
		if ctrl.loading != nil {
			cx.Effect(func() { ctrl.loading.Set(fileRes.Loading()) })
		}
		ctrl.refresh = refreshVideo
		cx.Cleanup(func() {
			if ctrl.loading != nil {
				ctrl.loading.Set(false)
			}
			ctrl.refresh = nil
		})
	}

	thumb := a.trackMedia(cx, func() media.Ref {
		if t := target(); t != nil {
			return t.Thumb
		}
		return media.Ref{}
	}, nil)

	return core.View{
		OnLayout: onLayout,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				Position:       core.Relative,
				Overflow:       core.Hidden,
				Background:     a.roles().Rail,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_, ok := source()
					return ok && !failed() && !fileRes.Loading()
				},
				Then: func(playerCx *core.Scope) core.Node {
					src, _ := source()
					return a.videoPlayerView(
						playerCx,
						src,
						func() {
							if t := target(); t != nil {
								streamFailed.Set(t.MXC)
							}
						},
						func() {
							if t := target(); t != nil {
								playFailed.Set(t.MXC)
							}
						},
					)
				},
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: failed,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(12), Padding: core.All(uiPt(24))},
								Children: []core.Node{
									a.adwStatusPageFunc(cx, lucide.VideoOff, func() string { return locales.ModalVideoFailed(cx) }, func() string {
										return formatMatrixError(locales.For(cx), downloadErr())
									}),
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)},
										Children: []core.Node{
											a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, refreshVideo),
											a.adwCompactButton(cx, func() string { return locales.AttachOpenInAppLower(cx) }, adwButtonRegular, openExternally),
										},
									},
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.Group{
								thumb.View(mediaViewSpec{
									Fit:   core.Contain,
									Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), Opacity: core.Alpha(0.5)},
								}),
								core.View{
									PointerEvents: core.PointerEventsNone,
									Style: core.Style{
										Position:       core.Absolute,
										Top:            core.Pt(0),
										Left:           core.Pt(0),
										Width:          core.Pct(100),
										Height:         core.Pct(100),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									Children: []core.Node{
										nsui.ProgressRing{
											Value:         func() float32 { pct, _ := progress(); return pct },
											Indeterminate: func() bool { _, known := progress(); return !known },
											Size:          uiPt(36),
											LineWidth:     uiPt(3),
											Tint:          func() core.Color { return a.roles().Accent },
										},
									},
								},
							}
						},
					}
				},
			},
		},
	}
}

func (a *App) videoPlayerView(cx *core.Scope, src videoSource, onStreamFailed, onPlayFailed func()) core.Node {
	muted := core.NewSignal(cx, false)
	scrub := core.NewSignal(cx, videoScrubState{})
	hover := core.NewSignal(cx, videoScrubState{})
	controlsVisible := core.NewSignal(cx, true)

	var (
		disposed      bool
		reportedFail  bool
		stopHideTimer func() bool
	)

	reportFailure := func() {
		if disposed || reportedFail {
			return
		}
		reportedFail = true
		if src.stream != nil {
			onStreamFailed()
		} else {
			onPlayFailed()
		}
	}

	// The player's sound goes through an nsgo output on the calls' output
	// device; without one it plays on the system's default.
	var device string
	if a.callPrefs != nil {
		device = a.callPrefs.GetUntracked().OutputDevice
	}
	var opts []player.Option
	var output *mediaOutput
	var p *player.Player
	out, err := openMediaOutput(cx, a.audioOutputFn, device, func(error) {
		if p != nil {
			p.Pause()
		}
	})
	if err != nil {
		log.Warn().Err(err).Msg("Failed to open video audio output; using the system's default")
	} else {
		output = out
		opts = append(opts, out.option())
	}
	p = player.New(cx, opts...)
	if src.stream != nil {
		p.OpenStream(io.NewSectionReader(src.stream, 0, src.stream.Size()))
	} else {
		p.Open(src.path)
	}
	p.Play()

	playState := core.NewSignal(cx, playbackState{})
	cx.Effect(func() {
		st := playbackStateOf(p)
		if st.Err != nil {
			log.Warn().Err(st.Err).Msg("Video playback error")
			cx.Post(reportFailure)
			return
		}
		prev := playState.GetUntracked()
		playState.Set(st)
		if prev.Playing && !st.Playing {
			controlsVisible.Set(true)
		}
	})

	cancelHideTimer := func() {
		if stopHideTimer != nil {
			stopHideTimer()
			stopHideTimer = nil
		}
	}

	scheduleControlsHide := func() {
		cancelHideTimer()
		if disposed || cx.Disposed() {
			return
		}
		st := playState.GetUntracked()
		if !st.Playing || scrub.GetUntracked().active {
			controlsVisible.Set(true)
			return
		}
		cx.Run(func() {
			stopHideTimer = cx.AfterFunc(videoControlsHideDelay, func() {
				stopHideTimer = nil
				if disposed || cx.Disposed() {
					return
				}
				if playState.GetUntracked().Playing && !scrub.GetUntracked().active {
					controlsVisible.Set(false)
				}
			})
		})
	}
	scheduleControlsHide()

	showControls := func() {
		if disposed || cx.Disposed() {
			return
		}
		controlsVisible.Set(true)
		scheduleControlsHide()
	}

	cx.Cleanup(func() {
		disposed = true
		cancelHideTimer()
		if src.stream != nil {
			src.stream.Cancel()
		}
		p.Close()
		if output != nil {
			output.close()
		}
		if src.stream != nil {
			_ = src.stream.Close()
		}
	})

	togglePlayPause := func() {
		if playState.GetUntracked().Playing {
			p.Pause()
		} else {
			p.Play()
		}
		showControls()
	}

	toggleMute := func() {
		next := !muted.GetUntracked()
		muted.Set(next)
		p.SetMuted(next)
		showControls()
	}

	seekToFrac := func(frac float64) {
		dur := playState.GetUntracked().Duration
		if dur <= 0 {
			return
		}
		p.Seek(time.Duration(float64(dur)*min(max(frac, 0), 1)), player.Exact)
		showControls()
	}

	onSurfacePress := func(core.PressEvent) {
		togglePlayPause()
	}

	bufferingOverlay := core.Show{
		When: func() bool {
			st := playState.Get()
			return st.Buffering && st.Playing
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Left:           core.Pt(0),
					Width:          core.Pct(100),
					Height:         core.Pct(100),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					nsui.ProgressRing{
						Indeterminate: func() bool { return true },
						Size:          uiPt(36),
						LineWidth:     uiPt(3),
						Tint:          func() core.Color { return a.roles().Accent },
					},
				},
			}
		},
	}

	var barWidth float32
	var dragStartX float32
	var dragActive bool
	fracAtX := func(x float32) float64 {
		if barWidth <= 0 {
			return 0
		}
		return min(max(float64(x)/float64(barWidth), 0), 1)
	}

	scrubber := core.View{
		TestID: "video-scrubber",
		OnLayout: func(b core.Bounds) {
			barWidth = float32(b.Size.Width)
		},
		OnMouseMove: func(e core.MouseEvent) {
			showControls()
			if barWidth <= 0 {
				return
			}
			hover.Set(videoScrubState{active: true, frac: fracAtX(float32(e.Position.X))})
		},
		OnMouseLeave: func(core.MouseEvent) {
			hover.Set(videoScrubState{})
		},
		Responder: &core.Responder{
			Keep: true,
			Claims: []core.TouchClaim{{Ask: func(core.ResponderEvent) bool {
				return playState.GetUntracked().Duration > 0
			}}},
			OnGrant: func(e core.ResponderEvent) {
				dragActive = true
				dragStartX = float32(e.Position.X)
				scrub.Set(videoScrubState{active: true, frac: fracAtX(dragStartX)})
				showControls()
			},
			OnMove: func(e core.ResponderEvent) {
				if !dragActive {
					return
				}
				dx := float32(e.Gesture.Delta.X)
				scrub.Set(videoScrubState{active: true, frac: fracAtX(dragStartX + dx)})
			},
			OnRelease: func(e core.ResponderEvent) {
				if !dragActive {
					return
				}
				dragActive = false
				dx := float32(e.Gesture.Delta.X)
				frac := fracAtX(dragStartX + dx)
				scrub.Set(videoScrubState{})
				seekToFrac(frac)
			},
			OnTerminate: func(core.ResponderEvent) {
				dragActive = false
				scrub.Set(videoScrubState{})
				scheduleControlsHide()
			},
		},
		Style: core.Style{
			FlexGrow: 1,
			Height:   core.Pt(uiPt(videoScrubBarHeight)),
			Cursor:   core.CursorPointer,
		},
		Children: []core.Node{
			core.Canvas{
				Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					st := playState.Get()
					sc := scrub.Get()
					hv := hover.Get()
					var playedFrac float32
					switch {
					case sc.active:
						playedFrac = float32(sc.frac)
					case st.Duration > 0:
						playedFrac = float32(float64(st.Position) / float64(st.Duration))
					}
					hoverFrac := float32(-1)
					if hv.active && !sc.active {
						hoverFrac = float32(hv.frac)
					}
					drawVideoScrubber(d, float32(size.Width), float32(size.Height), playedFrac, hoverFrac, sc.active, a.roles())
				},
			},
		},
	}

	controlsOverlay := core.Show{
		When: func() bool {
			return !playState.Get().Playing || scrub.Get().active || controlsVisible.Get()
		},
		Then: func(ctrlCx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Position:       core.Absolute,
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					Bottom:         core.Pt(0),
					Padding:        core.All(uiPt(12)),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyEnd,
				},
				Children: []core.Node{
					core.View{
						OnPress: func(core.PressEvent) { showControls() },
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Width:        core.Pct(100),
								MaxWidth:     core.Pt(uiPt(640)),
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          uiPt(8),
								Padding:      edgesXY(uiPt(10), uiPt(6)),
								CornerRadius: uiPt(10),
								Background:   p.Popover,
								BorderWidth:  1,
								BorderColor:  p.Hairline,
							}
						},
						Children: []core.Node{
							core.View{
								TestID: "video-play-toggle",
								LabelFunc: func() string {
									if playState.Get().Playing {
										return locales.ModalVideoPause(ctrlCx)
									}
									return locales.AttachPlayVideoLabel(ctrlCx)
								},
								Tooltip: a.tooltipFunc(func() string {
									if playState.Get().Playing {
										return locales.ModalVideoPause(ctrlCx)
									}
									return locales.AttachPlayVideoLabel(ctrlCx)
								}),
								OnPress: func(core.PressEvent) { togglePlayPause() },
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Width:          core.Pt(uiPt(30)),
										Height:         core.Pt(uiPt(30)),
										CornerRadius:   uiPt(6),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.Hover},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if playState.Get().Playing {
												return lucide.Pause()
											}
											return lucide.Play()
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().Text}
										},
									},
								},
							},
							core.Text{
								ContentFunc: func() string {
									st := playState.Get()
									pos := st.Position
									if sc := scrub.Get(); sc.active && st.Duration > 0 {
										pos = time.Duration(float64(st.Duration) * sc.frac)
									}
									return formatMediaDuration(pos)
								},
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:    uiPt(12),
										FontVariant: core.FontTabularNums,
										Color:       a.roles().Text,
									}
								},
							},
							scrubber,
							core.Text{
								ContentFunc: func() string {
									return formatMediaDuration(playState.Get().Duration)
								},
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:    uiPt(12),
										FontVariant: core.FontTabularNums,
										Color:       a.roles().TextSecondary,
									}
								},
							},
							core.View{
								TestID: "video-mute-toggle",
								LabelFunc: func() string {
									if muted.Get() {
										return locales.CallUnmute(ctrlCx)
									}
									return locales.CallMute(ctrlCx)
								},
								Tooltip: a.tooltipFunc(func() string {
									if muted.Get() {
										return locales.CallUnmute(ctrlCx)
									}
									return locales.CallMute(ctrlCx)
								}),
								OnPress: func(core.PressEvent) { toggleMute() },
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Width:          core.Pt(uiPt(30)),
										Height:         core.Pt(uiPt(30)),
										CornerRadius:   uiPt(6),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.Hover},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if muted.Get() {
												return lucide.VolumeX()
											}
											return lucide.Volume2()
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().Text}
										},
									},
								},
							},
						},
					},
				},
			}
		},
	}

	surface := core.View{
		Style:   fillBox,
		OnPress: onSurfacePress,
		Children: []core.Node{
			player.View{Player: p, Fit: player.Contain, Style: fillBox, TestID: "video-surface"},
			bufferingOverlay,
			controlsOverlay,
		},
	}

	return core.View{
		Style: fillBox,
		OnMouseMove: func(core.MouseEvent) {
			showControls()
		},
		Children: []core.Node{surface},
	}
}

func drawVideoScrubber(d *core.Drawing, w, h, playedFrac, hoverFrac float32, scrubbing bool, pr theme.Roles) {
	if w <= 0 || h <= 0 {
		return
	}
	playedFrac = min(max(playedFrac, 0), 1)
	playedX := playedFrac * w
	hovering := hoverFrac >= 0 && !scrubbing
	var hoverX float32
	if hovering {
		hoverX = min(max(hoverFrac, 0), 1) * w
	}

	railY := (h - videoScrubRailHeight) / 2
	railR := videoScrubRailHeight / 2
	unplayed := pr.FillStrong
	played := pr.Accent

	d.SetFillColor(unplayed).BeginPath().RoundRect(0, railY, w, videoScrubRailHeight, railR).Fill()

	if hovering && hoverX > playedX {
		d.Save()
		d.BeginPath().Rect(playedX, 0, hoverX-playedX, h).Clip()
		d.SetFillColor(nsui.Mix(unplayed, played, 0.36)).BeginPath().RoundRect(0, railY, w, videoScrubRailHeight, railR).Fill()
		d.Restore()
	}
	if playedX > 0 {
		d.Save()
		d.BeginPath().Rect(0, 0, playedX, h).Clip()
		d.SetFillColor(played).BeginPath().RoundRect(0, railY, w, videoScrubRailHeight, railR).Fill()
		d.Restore()
	}

	r := float32(5)
	if scrubbing {
		r = 6.5
	}
	cx := min(max(playedX, r), max(w-r, r))
	cy := h / 2
	d.SetFillColor(pr.Popover).BeginPath().Arc(cx, cy, r+1.5, 0, 2*math.Pi, false).Fill()
	d.SetFillColor(played).BeginPath().Arc(cx, cy, r, 0, 2*math.Pi, false).Fill()
}
