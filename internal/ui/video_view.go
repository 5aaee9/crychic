// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/base"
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
	videoScrubBarHeight    = core.Points(24)
	videoFeedbackDuration  = 650 * time.Millisecond
	videoSeekStep          = 5 * time.Second
	videoVolumeStep        = 0.1
	videoScrubSeekInterval = 80 * time.Millisecond
)

var videoPlaybackRates = []float64{0.5, 0.75, 1, 1.25, 1.5, 2}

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
						st := a.mediaOverlaySurfaceStyle(uiPt(999))
						st.Width = core.Pt(playSize)
						st.Height = core.Pt(playSize)
						st.AlignItems = core.AlignCenter
						st.JustifyContent = core.JustifyCenter
						return st
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.Play(),
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize: playSize * 0.44,
									Color:    a.roles().Text,
									// Optical centering for the right-pointing play triangle.
									Margin: core.Edges{Left: playSize * 0.06},
								}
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
						st := a.mediaOverlaySurfaceStyle(uiPt(6))
						st.Position = core.Absolute
						st.Right = core.Pt(uiPt(6))
						st.Bottom = core.Pt(uiPt(6))
						st.Padding = edgesXY(uiPt(6), uiPt(2.5))
						return st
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

// videoStageControl bridges videoStage state, chrome visibility, fullscreen
// toggling, and manual refresh to the surrounding lightbox chrome.
type videoStageControl struct {
	loading          *core.Signal[bool]
	controlsVisible  *core.Signal[bool]
	chromeHovered    *core.Signal[bool]
	toggleFullscreen func()
	refresh          func()
}

type videoScrubState struct {
	active bool
	frac   float64
}

type videoFeedbackIcon uint8

const (
	fbIconNone videoFeedbackIcon = iota
	fbIconPlay
	fbIconPause
	fbIconReplay
	fbIconVolumeX
	fbIconVolume1
	fbIconVolume2
)

func (k videoFeedbackIcon) svg() *core.SVG {
	switch k {
	case fbIconPlay:
		return lucide.Play()
	case fbIconPause:
		return lucide.Pause()
	case fbIconReplay:
		return lucide.RotateCcw()
	case fbIconVolumeX:
		return lucide.VolumeX()
	case fbIconVolume1:
		return lucide.Volume1()
	case fbIconVolume2:
		return lucide.Volume2()
	default:
		return nil
	}
}

func volumeFeedbackIcon(vol float64, muted bool) videoFeedbackIcon {
	if muted || vol <= 0.001 {
		return fbIconVolumeX
	}
	if vol < 0.5 {
		return fbIconVolume1
	}
	return fbIconVolume2
}

type videoFeedback struct {
	visible bool
	icon    videoFeedbackIcon
	text    string
}

func (a *App) initialVideoVolume() (float64, bool) {
	vol := 1.0
	if a.videoVolumeSet {
		vol = min(max(a.videoVolume, 0), 1)
	}
	return vol, a.videoMuted
}

func (a *App) saveVideoVolume(vol float64, muted bool) {
	a.videoVolume = min(max(vol, 0), 1)
	a.videoVolumeSet = true
	a.videoMuted = muted
}

func videoVolumeIcon(vol float64, muted, hasAudio bool) *core.SVG {
	if !hasAudio || muted || vol <= 0.001 {
		return lucide.VolumeX()
	}
	if vol < 0.5 {
		return lucide.Volume1()
	}
	return lucide.Volume2()
}

func formatMediaTrackLabel(cx *core.Scope, t player.Track, index int) string {
	title := strings.TrimSpace(t.Title)
	lang := strings.TrimSpace(t.Language)
	if strings.EqualFold(lang, "und") {
		lang = ""
	}
	switch {
	case title != "" && lang != "" && !strings.EqualFold(title, lang):
		return title + " (" + lang + ")"
	case title != "":
		return title
	case lang != "":
		return lang
	default:
		return locales.ModalVideoTrackNumber(cx, strconv.Itoa(index+1))
	}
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
			if ctrl.controlsVisible != nil {
				ctrl.controlsVisible.Set(true)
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

	stageBox := core.NewSignal(cx, core.Size{})
	handleLayout := func(b core.Bounds) {
		if b.Size != stageBox.GetUntracked() {
			stageBox.Set(b.Size)
		}
		if onLayout != nil {
			onLayout(b)
		}
	}

	return core.View{
		OnLayout: handleLayout,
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
						stageBox.Get,
						ctrl,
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
					if ctrl != nil && ctrl.controlsVisible != nil {
						ctrl.controlsVisible.Set(true)
					}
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
										a.mediaProgressBadge(
											func() float32 { pct, _ := progress(); return pct },
											func() bool { _, known := progress(); return !known },
										),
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

func (a *App) videoPlayerView(
	cx *core.Scope,
	src videoSource,
	stageBox func() core.Size,
	ctrl *videoStageControl,
	onStreamFailed, onPlayFailed func(),
) core.Node {
	initVol, initMuted := a.initialVideoVolume()
	volume := core.NewSignal(cx, initVol)
	muted := core.NewSignal(cx, initMuted)
	scrub := core.NewSignal(cx, videoScrubState{})
	hover := core.NewSignal(cx, videoScrubState{})
	controlsVisible := core.NewSignal(cx, true)
	controlsHovered := core.NewSignal(cx, false)
	volumeOpen := core.NewSignal(cx, false)
	menuOpen := core.NewSignal(cx, false)
	feedback := core.NewSignal(cx, videoFeedback{})

	var (
		disposed          bool
		reportedFail      bool
		stopHideTimer     func() bool
		stopFeedbackTimer func() bool
		lastScrubSeekAt   time.Time
		lastSurfaceClick  time.Time
		lastClickToggled  bool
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
	p.SetVolume(initVol)
	p.SetMuted(initMuted)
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

	hasAudio := core.NewMemo(cx, func() bool {
		info := p.Info()
		if info == nil {
			return true
		}
		for _, tr := range info.Tracks {
			if tr.Kind == player.Audio {
				return true
			}
		}
		return false
	}).Get

	audioTracks := func() []player.Track {
		info := p.Info()
		if info == nil {
			return nil
		}
		var out []player.Track
		for _, tr := range info.Tracks {
			if tr.Kind == player.Audio {
				out = append(out, tr)
			}
		}
		return out
	}

	subtitleTracks := func() []player.Track {
		info := p.Info()
		if info == nil {
			return nil
		}
		var out []player.Track
		for _, tr := range info.Tracks {
			if tr.Kind == player.Subtitle {
				out = append(out, tr)
			}
		}
		return out
	}

	isPlaying := core.NewMemo(cx, func() bool { return playState.Get().Playing }).Get
	hudPinned := core.NewMemo(cx, func() bool {
		if !isPlaying() || scrub.Get().active || controlsHovered.Get() || volumeOpen.Get() || menuOpen.Get() {
			return true
		}
		if ctrl != nil && ctrl.chromeHovered != nil && ctrl.chromeHovered.Get() {
			return true
		}
		return false
	}).Get
	hudPinnedUntracked := func() bool {
		if !playState.GetUntracked().Playing || scrub.GetUntracked().active || controlsHovered.GetUntracked() || volumeOpen.GetUntracked() || menuOpen.GetUntracked() {
			return true
		}
		if ctrl != nil && ctrl.chromeHovered != nil && ctrl.chromeHovered.GetUntracked() {
			return true
		}
		return false
	}
	hudShown := core.NewMemo(cx, func() bool {
		return hudPinned() || controlsVisible.Get()
	}).Get

	if ctrl != nil && ctrl.controlsVisible != nil {
		cx.Effect(func() {
			ctrl.controlsVisible.Set(hudShown())
		})
	}

	cancelHideTimer := func() {
		if stopHideTimer != nil {
			stopHideTimer()
			stopHideTimer = nil
		}
	}
	cancelFeedbackTimer := func() {
		if stopFeedbackTimer != nil {
			stopFeedbackTimer()
			stopFeedbackTimer = nil
		}
	}

	scheduleControlsHide := func() {
		cancelHideTimer()
		if disposed || cx.Disposed() {
			return
		}
		if hudPinnedUntracked() {
			controlsVisible.Set(true)
			return
		}
		cx.Run(func() {
			stopHideTimer = cx.AfterFunc(videoControlsHideDelay, func() {
				stopHideTimer = nil
				if disposed || cx.Disposed() {
					return
				}
				if !hudPinnedUntracked() {
					controlsVisible.Set(false)
				}
			})
		})
	}
	scheduleControlsHide()

	// Reschedule auto-hide whenever interactive overlays close or hover leaves.
	cx.Effect(func() {
		pinned := hudPinned()
		if pinned {
			cancelHideTimer()
		} else if controlsVisible.GetUntracked() {
			scheduleControlsHide()
		}
	})

	showControls := func() {
		if disposed || cx.Disposed() {
			return
		}
		controlsVisible.Set(true)
		scheduleControlsHide()
	}

	flashFeedback := func(icon videoFeedbackIcon, text string) {
		if disposed || cx.Disposed() {
			return
		}
		cancelFeedbackTimer()
		feedback.Set(videoFeedback{visible: true, icon: icon, text: text})
		cx.Run(func() {
			stopFeedbackTimer = cx.AfterFunc(videoFeedbackDuration, func() {
				stopFeedbackTimer = nil
				if disposed || cx.Disposed() {
					return
				}
				feedback.Update(func(f videoFeedback) videoFeedback {
					f.visible = false
					return f
				})
			})
		})
	}

	cx.Cleanup(func() {
		disposed = true
		cancelHideTimer()
		cancelFeedbackTimer()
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

	togglePlayPause := func(withFeedback bool) {
		st := playState.GetUntracked()
		switch {
		case st.Playing:
			p.Pause()
			if withFeedback {
				flashFeedback(fbIconPause, "")
			}
		case st.Ended:
			p.Seek(0, player.Exact)
			p.Play()
			if withFeedback {
				flashFeedback(fbIconReplay, "")
			}
		default:
			p.Play()
			if withFeedback {
				flashFeedback(fbIconPlay, "")
			}
		}
		showControls()
	}

	setVolume := func(v float64, withFeedback bool) {
		if !hasAudio() {
			return
		}
		v = min(max(v, 0), 1)
		m := v <= 0.001
		volume.Set(v)
		muted.Set(m)
		p.SetVolume(v)
		p.SetMuted(m)
		a.saveVideoVolume(v, m)
		if withFeedback {
			pct := fmt.Sprintf("%d%%", int(math.Round(v*100)))
			flashFeedback(volumeFeedbackIcon(v, m), pct)
		}
		showControls()
	}

	toggleMute := func(withFeedback bool) {
		if !hasAudio() {
			return
		}
		next := !muted.GetUntracked()
		vol := volume.GetUntracked()
		if !next && vol <= 0.001 {
			vol = 0.5
			volume.Set(vol)
			p.SetVolume(vol)
		}
		muted.Set(next)
		p.SetMuted(next)
		a.saveVideoVolume(vol, next)
		if withFeedback {
			label := ""
			if !next {
				label = fmt.Sprintf("%d%%", int(math.Round(vol*100)))
			}
			flashFeedback(volumeFeedbackIcon(vol, next), label)
		}
		showControls()
	}

	seekTo := func(at time.Duration, mode player.SeekMode) {
		dur := playState.GetUntracked().Duration
		if dur <= 0 {
			return
		}
		clamped := min(max(at, 0), dur)
		p.Seek(clamped, mode)
		showControls()
	}

	seekToFrac := func(frac float64, mode player.SeekMode) {
		dur := playState.GetUntracked().Duration
		if dur <= 0 {
			return
		}
		seekTo(time.Duration(float64(dur)*min(max(frac, 0), 1)), mode)
	}

	seekBy := func(delta time.Duration) {
		st := playState.GetUntracked()
		if st.Duration <= 0 {
			return
		}
		seekTo(st.Position+delta, player.Exact)
		secs := int(delta / time.Second)
		if secs >= 0 {
			flashFeedback(fbIconNone, fmt.Sprintf("+%ds", secs))
		} else {
			flashFeedback(fbIconNone, fmt.Sprintf("%ds", secs))
		}
	}

	// Keyboard shortcuts scoped to the mounted video player.
	cx.OnKey("space", func() { togglePlayPause(true) })
	cx.OnKey("m", func() { toggleMute(true) })
	cx.OnKeyWith("left", core.KeyOptions{Repeat: true}, func() { seekBy(-videoSeekStep) })
	cx.OnKeyWith("right", core.KeyOptions{Repeat: true}, func() { seekBy(videoSeekStep) })
	cx.OnKeyWith("up", core.KeyOptions{Repeat: true}, func() { setVolume(volume.GetUntracked()+videoVolumeStep, true) })
	cx.OnKeyWith("down", core.KeyOptions{Repeat: true}, func() { setVolume(volume.GetUntracked()-videoVolumeStep, true) })
	cx.OnKey(",", func() {
		if !playState.GetUntracked().Playing {
			p.StepBackward()
			showControls()
		}
	})
	cx.OnKey(".", func() {
		if !playState.GetUntracked().Playing {
			p.StepForward()
			showControls()
		}
	})

	onSurfacePress := func(ev core.PressEvent) {
		if isMobilePlatform(cx) {
			if hudShown() && !hudPinnedUntracked() {
				cancelHideTimer()
				controlsVisible.Set(false)
			} else {
				showControls()
			}
			return
		}
		if ev.Clicks >= 2 && ctrl != nil && ctrl.toggleFullscreen != nil {
			if lastClickToggled && time.Since(lastSurfaceClick) < 500*time.Millisecond {
				lastClickToggled = false
				cancelFeedbackTimer()
				feedback.Set(videoFeedback{})
				togglePlayPause(false)
			}
			ctrl.toggleFullscreen()
			showControls()
			return
		}
		lastSurfaceClick = time.Now()
		lastClickToggled = true
		togglePlayPause(true)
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
					a.mediaProgressBadge(nil, func() bool { return true }),
				},
			}
		},
	}

	// Center transient status feedback badge (play/pause/seek/volume).
	feedbackOverlay := core.View{
		TestID:        "video-feedback-badge",
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			fb := feedback.Get()
			op := core.Alpha(0)
			scale := float32(0.88)
			if fb.visible && (fb.icon != fbIconNone || fb.text != "") {
				op = core.Alpha(1)
				scale = 1
			}
			return core.Style{
				Position:       core.Absolute,
				Top:            core.Pt(0),
				Left:           core.Pt(0),
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Opacity:        op,
				Transform:      core.Transform{Scale: scale},
				Transition: core.Transition{
					Duration:   150 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					fb := feedback.Get()
					return fb.icon != fbIconNone || fb.text != ""
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							fb := feedback.Get()
							st := a.mediaOverlaySurfaceStyle(uiPt(999))
							st.Direction = core.Row
							st.AlignItems = core.AlignCenter
							st.JustifyContent = core.JustifyCenter
							st.Gap = uiPt(6)
							if fb.text != "" {
								st.Height = core.Pt(uiPt(42))
								st.Padding = edgesXY(uiPt(16), 0)
							} else {
								st.Width = core.Pt(uiPt(52))
								st.Height = core.Pt(uiPt(52))
							}
							return st
						},
						Children: []core.Node{
							core.Show{
								When: func() bool { return feedback.Get().icon != fbIconNone },
								Then: func(*core.Scope) core.Node {
									return core.Icon{
										SVGFunc: func() *core.SVG {
											return feedback.Get().icon.svg()
										},
										StyleFunc: func() core.Style {
											fb := feedback.Get()
											st := core.Style{FontSize: uiPt(22), Color: a.roles().Text}
											if fb.text != "" {
												st.FontSize = uiPt(18)
											} else if fb.icon == fbIconPlay {
												st.Margin = core.Edges{Left: uiPt(2.5)}
											}
											return st
										},
									}
								},
							},
							core.Show{
								When: func() bool { return feedback.Get().text != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return feedback.Get().text },
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:    uiPt(14),
												FontWeight:  core.FontWeightSemibold,
												FontVariant: core.FontTabularNums,
												Color:       a.roles().Text,
											}
										},
									}
								},
							},
						},
					}
				},
			},
		},
	}

	// Subtitle overlay (text cues and bitmap cues placed inside PictureBounds).
	subtitleOverlay := core.Show{
		When: func() bool { return len(p.Cues()) > 0 },
		Then: func(*core.Scope) core.Node {
			return core.Dynamic(func(*core.Scope) core.Node {
				cues := p.Cues()
				if len(cues) == 0 {
					return nil
				}
				box := stageBox()
				pic := p.PictureBounds(box, player.Contain)
				var nodes []core.Node
				var textLines []string
				for _, cue := range cues {
					if t := strings.TrimSpace(cue.Text); t != "" {
						textLines = append(textLines, t)
					}
					for _, bm := range cue.Bitmaps {
						if bm.Image == nil {
							continue
						}
						r := cue.Place(bm, pic)
						if r.Size.Width <= 0 || r.Size.Height <= 0 {
							continue
						}
						nodes = append(nodes, core.Image{
							Source:     core.ImageSource{Pixels: bm.Image, Version: cue.Generation + 1},
							ResizeMode: core.Stretch,
							Style: core.Style{
								Position: core.Absolute,
								Left:     core.Pt(r.Origin.X),
								Top:      core.Pt(r.Origin.Y),
								Width:    core.Pt(r.Size.Width),
								Height:   core.Pt(r.Size.Height),
							},
						})
					}
				}
				if len(textLines) > 0 {
					joined := strings.Join(textLines, "\n")
					nodes = append(nodes, core.View{
						TestID:        "video-subtitle-text",
						PointerEvents: core.PointerEventsNone,
						StyleFunc: func() core.Style {
							bottomInset := uiPt(22)
							if hudShown() {
								bottomInset = uiPt(72)
							}
							return core.Style{
								Position:       core.Absolute,
								Left:           core.Pt(uiPt(20)),
								Right:          core.Pt(uiPt(20)),
								Bottom:         core.Pt(bottomInset),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyEnd,
								Transition: core.Transition{
									Duration:   180 * time.Millisecond,
									Easing:     snappyCurve,
									Properties: core.TransitionLayout,
								},
							}
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									st := a.mediaOverlaySurfaceStyle(uiPt(8))
									st.MaxWidth = core.Pct(85)
									st.Padding = edgesXY(uiPt(12), uiPt(6))
									return st
								},
								Children: []core.Node{
									core.Text{
										Content: joined,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(15),
												FontWeight: core.FontWeightMedium,
												TextAlign:  core.TextAlignCenter,
												Color:      a.roles().Text,
											}
										},
									},
								},
							},
						},
					})
				}
				if len(nodes) == 0 {
					return nil
				}
				return core.View{
					PointerEvents: core.PointerEventsNone,
					Style: core.Style{
						Position: core.Absolute,
						Top:      core.Pt(0),
						Left:     core.Pt(0),
						Width:    core.Pct(100),
						Height:   core.Pct(100),
					},
					Children: nodes,
				}
			})
		},
	}

	barWidthSig := core.NewSignal[float32](cx, 0)
	var dragStartX float32
	var dragActive bool
	fracAtX := func(x float32) float64 {
		bw := barWidthSig.GetUntracked()
		if bw <= 0 {
			return 0
		}
		return min(max(float64(x)/float64(bw), 0), 1)
	}

	scrubber := core.View{
		TestID: "video-scrubber",
		OnLayout: func(b core.Bounds) {
			w := float32(b.Size.Width)
			if w != barWidthSig.GetUntracked() {
				barWidthSig.Set(w)
			}
		},
		OnMouseMove: func(e core.MouseEvent) {
			showControls()
			if barWidthSig.GetUntracked() <= 0 {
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
				frac := fracAtX(dragStartX)
				scrub.Set(videoScrubState{active: true, frac: frac})
				showControls()
			},
			OnMove: func(e core.ResponderEvent) {
				if !dragActive {
					return
				}
				dx := float32(e.Gesture.Delta.X)
				frac := fracAtX(dragStartX + dx)
				scrub.Set(videoScrubState{active: true, frac: frac})
				if time.Since(lastScrubSeekAt) >= videoScrubSeekInterval {
					lastScrubSeekAt = time.Now()
					seekToFrac(frac, player.Fast)
				}
			},
			OnRelease: func(e core.ResponderEvent) {
				if !dragActive {
					return
				}
				dragActive = false
				dx := float32(e.Gesture.Delta.X)
				frac := fracAtX(dragStartX + dx)
				scrub.Set(videoScrubState{})
				seekToFrac(frac, player.Exact)
			},
			OnTerminate: func(core.ResponderEvent) {
				dragActive = false
				scrub.Set(videoScrubState{})
				scheduleControlsHide()
			},
		},
		Style: core.Style{
			FlexGrow: 1,
			MinWidth: core.Pt(uiPt(64)),
			Height:   core.Pt(uiPt(videoScrubBarHeight)),
			Position: core.Relative,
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
					var bufferedFrac float32
					if st.Duration > 0 {
						bufferedFrac = float32(float64(p.Buffered()) / float64(st.Duration))
					}
					drawVideoScrubber(d, float32(size.Width), float32(size.Height), playedFrac, bufferedFrac, hoverFrac, sc.active, a.roles())
				},
			},
			// Hover / drag timestamp preview bubble above the rail.
			core.Show{
				When: func() bool {
					if playState.Get().Duration <= 0 || barWidthSig.Get() <= 0 {
						return false
					}
					return scrub.Get().active || hover.Get().active
				},
				Then: func(*core.Scope) core.Node {
					previewFrac := func() float64 {
						if sc := scrub.Get(); sc.active {
							return sc.frac
						}
						return hover.Get().frac
					}
					return core.View{
						TestID:        "video-scrub-preview",
						PointerEvents: core.PointerEventsNone,
						StyleFunc: func() core.Style {
							bw := barWidthSig.Get()
							const estBubbleW = float32(50)
							centerX := float32(previewFrac()) * bw
							left := min(max(centerX-estBubbleW/2, 0), max(bw-estBubbleW, 0))
							st := a.mediaOverlaySurfaceStyle(uiPt(6))
							st.Position = core.Absolute
							st.Left = core.Pt(core.Points(left))
							st.Bottom = core.Pt(uiPt(28))
							st.MinWidth = core.Pt(core.Points(estBubbleW))
							st.Padding = edgesXY(uiPt(7), uiPt(3))
							st.AlignItems = core.AlignCenter
							st.JustifyContent = core.JustifyCenter
							return st
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									dur := playState.Get().Duration
									return formatMediaDuration(time.Duration(float64(dur) * previewFrac()))
								},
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
		},
	}

	hudIconBtnStyle := func(disabled, active bool) core.Style {
		p := a.roles()
		st := core.Style{
			Width:          core.Pt(uiPt(30)),
			Height:         core.Pt(uiPt(30)),
			FlexShrink:     core.NoShrink,
			CornerRadius:   uiPt(6),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Transition: core.Transition{
				Duration:   120 * time.Millisecond,
				Easing:     snappyCurve,
				Properties: core.TransitionBackground,
			},
		}
		if active {
			st.Background = p.Active
		}
		if !disabled {
			st.Cursor = core.CursorPointer
			st.Hover = &core.Style{Background: p.Hover}
			st.Active = &core.Style{Background: p.Active}
		}
		return st
	}

	playToggle := core.View{
		TestID: "video-play-toggle",
		Role:   core.RoleButton,
		LabelFunc: func() string {
			st := playState.Get()
			if st.Playing {
				return locales.ModalVideoPause(cx)
			}
			if st.Ended {
				return locales.ModalVideoReplay(cx)
			}
			return locales.AttachPlayVideoLabel(cx)
		},
		Tooltip: a.tooltipFunc(func() string {
			st := playState.Get()
			if st.Playing {
				return locales.ModalVideoPause(cx)
			}
			if st.Ended {
				return locales.ModalVideoReplay(cx)
			}
			return locales.AttachPlayVideoLabel(cx)
		}),
		OnPress: func(core.PressEvent) { togglePlayPause(false) },
		StyleFunc: func() core.Style {
			return hudIconBtnStyle(false, false)
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					st := playState.Get()
					if st.Playing {
						return lucide.Pause()
					}
					if st.Ended {
						return lucide.RotateCcw()
					}
					return lucide.Play()
				},
				StyleFunc: func() core.Style {
					st := playState.Get()
					s := core.Style{FontSize: uiPt(16), Color: a.roles().Text}
					if !st.Playing && !st.Ended {
						// Optical centering for the right-pointing play triangle.
						s.Margin = core.Edges{Left: uiPt(1.5)}
					}
					return s
				},
			},
		},
	}

	volumeTrigger := core.View{
		TestID: "video-mute-toggle",
		Role:   core.RoleButton,
		LabelFunc: func() string {
			if !hasAudio() {
				return locales.ModalVideoNoAudio(cx)
			}
			if muted.Get() || volume.Get() <= 0.001 {
				return locales.CallUnmute(cx)
			}
			return locales.CallMute(cx)
		},
		Tooltip: a.tooltipFunc(func() string {
			if !hasAudio() {
				return locales.ModalVideoNoAudio(cx)
			}
			if muted.Get() || volume.Get() <= 0.001 {
				return locales.CallUnmute(cx)
			}
			return locales.CallMute(cx)
		}),
		OnPress: func(core.PressEvent) { toggleMute(false) },
		StyleFunc: func() core.Style {
			return hudIconBtnStyle(!hasAudio(), volumeOpen.Get() && hasAudio())
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					return videoVolumeIcon(volume.Get(), muted.Get(), hasAudio())
				},
				StyleFunc: func() core.Style {
					c := a.roles().Text
					if !hasAudio() {
						c = a.roles().TextFaint
					}
					return core.Style{FontSize: uiPt(16), Color: c}
				},
			},
		},
	}

	volumeControl := base.HoverCard{
		Open: func() bool { return volumeOpen.Get() && hasAudio() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if open && !hasAudio() {
				return
			}
			volumeOpen.Set(open)
			if open {
				showControls()
			}
		},
		OpenDelay:     160 * time.Millisecond,
		CloseDelay:    240 * time.Millisecond,
		Placement:     core.PlaceTop,
		Align:         core.AlignCenter,
		Offset:        uiPt(8),
		Margin:        uiPt(8),
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: uiPt(4)}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: func() core.Style {
			st := a.mediaOverlaySurfaceStyle(uiPt(10))
			st.Padding = edgesXY(uiPt(10), uiPt(10))
			st.Gap = uiPt(6)
			st.AlignItems = core.AlignCenter
			st.Transition = core.Transition{
				Duration:   140 * time.Millisecond,
				Easing:     snappyCurve,
				Properties: core.TransitionOpacity | core.TransitionTransform,
			}
			return st
		},
		Trigger: volumeTrigger,
		Children: []core.Node{
			core.Text{
				TestID: "video-volume-percent",
				ContentFunc: func() string {
					if muted.Get() {
						return "0%"
					}
					return fmt.Sprintf("%d%%", int(math.Round(volume.Get()*100)))
				},
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:    uiPt(11),
						FontWeight:  core.FontWeightMedium,
						FontVariant: core.FontTabularNums,
						Color:       a.roles().TextSecondary,
					}
				},
			},
			nsui.Slider{
				TestID:    "video-volume-slider",
				Axis:      base.Vertical,
				Min:       0,
				Max:       100,
				Step:      5,
				LabelFunc: func() string { return locales.ModalVideoVolume(cx) },
				ValueText: func(v float64) string { return fmt.Sprintf("%d%%", int(math.Round(v))) },
				Value: func() float64 {
					if muted.Get() {
						return 0
					}
					return math.Round(volume.Get() * 100)
				},
				OnChange: func(v float64) {
					setVolume(v/100, false)
				},
				Style: core.Style{Height: core.Pt(uiPt(96))},
			},
		},
	}

	buildOptionsItems := func() []core.Node {
		items := make([]core.Node, 0, len(videoPlaybackRates)+8)
		items = append(items, a.adwContextMenuHeading(func() string { return locales.MediaPlaybackSpeed(cx) }))
		for _, r := range videoPlaybackRates {
			rate := r
			items = append(items, a.adwContextMenuRadioItemFunc(
				nil,
				func() string { return formatPlaybackRate(rate) },
				func() bool { return math.Abs(p.Rate()-rate) < 0.01 },
				func() {
					p.SetRate(rate)
					showControls()
				},
			))
		}
		items = append(items,
			a.adwContextMenuSeparator(),
			a.adwContextMenuCheckItemFunc(
				func() string { return locales.ModalVideoLoop(cx) },
				p.Loop,
				func() {
					p.SetLoop(!p.Loop())
					showControls()
				},
			),
			core.Show{
				When: func() bool { return len(audioTracks()) > 1 },
				Then: func(trCx *core.Scope) core.Node {
					return core.Dynamic(func(dynCx *core.Scope) core.Node {
						tracks := audioTracks()
						if len(tracks) <= 1 {
							return nil
						}
						nodes := make([]core.Node, 0, len(tracks)+2)
						nodes = append(nodes,
							a.adwContextMenuSeparator(),
							a.adwContextMenuHeading(func() string { return locales.ModalVideoAudioTrack(dynCx) }),
						)
						for i, tr := range tracks {
							track := tr
							idx := i
							nodes = append(nodes, a.adwContextMenuRadioItemFunc(
								nil,
								func() string { return formatMediaTrackLabel(dynCx, track, idx) },
								func() bool { return p.AudioTrack() == track.ID },
								func() {
									_ = p.SelectAudio(track.ID)
									showControls()
								},
							))
						}
						return core.Group(nodes)
					})
				},
			},
			core.Show{
				When: func() bool { return len(subtitleTracks()) > 0 },
				Then: func(trCx *core.Scope) core.Node {
					return core.Dynamic(func(dynCx *core.Scope) core.Node {
						tracks := subtitleTracks()
						if len(tracks) == 0 {
							return nil
						}
						nodes := make([]core.Node, 0, len(tracks)+3)
						nodes = append(nodes,
							a.adwContextMenuSeparator(),
							a.adwContextMenuHeading(func() string { return locales.ModalVideoSubtitles(dynCx) }),
							a.adwContextMenuRadioItemFunc(
								nil,
								func() string { return locales.ModalVideoSubtitlesOff(dynCx) },
								func() bool { return p.SubtitleTrack() < 0 },
								func() {
									_ = p.SelectSubtitle(-1)
									showControls()
								},
							),
						)
						for i, tr := range tracks {
							track := tr
							idx := i
							nodes = append(nodes, a.adwContextMenuRadioItemFunc(
								nil,
								func() string { return formatMediaTrackLabel(dynCx, track, idx) },
								func() bool { return p.SubtitleTrack() == track.ID },
								func() {
									_ = p.SelectSubtitle(track.ID)
									showControls()
								},
							))
						}
						return core.Group(nodes)
					})
				},
			},
		)
		return items
	}

	optionsMenu := a.adwDropdownMenu(
		core.Style{},
		core.AlignEnd,
		func() string { return locales.ModalVideoOptions(cx) },
		"video-options-toggle",
		core.View{
			StyleFunc: func() core.Style {
				pRole := a.roles()
				rateNonDefault := math.Abs(p.Rate()-1) >= 0.01
				st := hudIconBtnStyle(false, menuOpen.Get())
				if rateNonDefault {
					st.Width = core.Length{}
					st.Padding = edgesXY(uiPt(8), 0)
					st.Direction = core.Row
					st.Gap = uiPt(4)
					if !menuOpen.Get() {
						st.Background = pRole.Fill
					}
				}
				return st
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return math.Abs(p.Rate()-1) >= 0.01 },
					Then: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc: func() string { return formatPlaybackRate(p.Rate()) },
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:    uiPt(11.5),
									FontWeight:  core.FontWeightMedium,
									FontVariant: core.FontTabularNums,
									Color:       a.roles().Text,
								}
							},
						}
					},
				},
				core.Icon{
					SVG: lucide.Ellipsis(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(16), Color: a.roles().Text}
					},
				},
			},
		},
		buildOptionsItems()...,
	)
	optionsMenu.Placement = core.PlaceTop
	optionsMenu.Offset = uiPt(8)
	optionsMenu.Open = menuOpen.Get
	optionsMenu.Tooltip = a.tooltipFunc(func() string { return locales.ModalVideoOptions(cx) })
	optionsMenu.OnOpenChange = func(open bool, _ base.Reason) {
		menuOpen.Set(open)
		if open {
			showControls()
		}
	}

	// Subtle bottom gradient scrim behind the floating HUD capsule.
	bottomScrim := core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			op := core.Alpha(0)
			if hudShown() {
				op = core.Alpha(1)
			}
			return core.Style{
				Position: core.Absolute,
				Left:     core.Pt(0),
				Right:    core.Pt(0),
				Bottom:   core.Pt(0),
				Height:   core.Pt(uiPt(96)),
				Opacity:  op,
				Gradients: []core.Gradient{{
					Angle: 180,
					Stops: []core.ColorStop{
						{Color: core.Transparent},
						{Color: nsui.Alpha(a.roles().Shadow, 0.55)},
					},
				}},
				Transition: core.Transition{
					Duration:   200 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity,
				},
			}
		},
	}

	controlsOverlay := core.View{
		TestID: "video-controls-overlay",
		StyleFunc: func() core.Style {
			visible := hudShown()
			op := core.Alpha(0)
			ty := uiPt(8)
			pe := core.PointerEventsNone
			if visible {
				op = core.Alpha(1)
				ty = 0
				pe = core.PointerEventsBoxNone
			}
			return core.Style{
				Position:       core.Absolute,
				Left:           core.Pt(0),
				Right:          core.Pt(0),
				Bottom:         core.Pt(0),
				Padding:        core.All(uiPt(12)),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyEnd,
				Opacity:        op,
				Transform:      core.Transform{TranslateY: ty},
				PointerEvents:  pe,
				Transition: core.Transition{
					Duration:   180 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Children: []core.Node{
			core.View{
				OnPress: func(core.PressEvent) { showControls() },
				OnMouseEnter: func(core.MouseEvent) {
					controlsHovered.Set(true)
					showControls()
				},
				OnMouseLeave: func(core.MouseEvent) {
					controlsHovered.Set(false)
				},
				StyleFunc: func() core.Style {
					st := a.mediaOverlaySurfaceStyle(uiPt(12))
					st.Width = core.Pct(100)
					st.MaxWidth = core.Pt(uiPt(680))
					st.Direction = core.Row
					st.AlignItems = core.AlignCenter
					st.Gap = uiPt(6)
					st.Padding = edgesXY(uiPt(10), uiPt(6))
					return st
				},
				Children: []core.Node{
					playToggle,
					core.Text{
						TestID: "video-current-time",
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
								FlexShrink:  core.NoShrink,
								FontSize:    uiPt(12),
								FontVariant: core.FontTabularNums,
								Color:       a.roles().Text,
								Margin:      core.Edges{Left: uiPt(2), Right: uiPt(2)},
							}
						},
					},
					scrubber,
					core.Text{
						TestID: "video-duration",
						ContentFunc: func() string {
							return formatMediaDuration(playState.Get().Duration)
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink:  core.NoShrink,
								FontSize:    uiPt(12),
								FontVariant: core.FontTabularNums,
								Color:       a.roles().TextSecondary,
								Margin:      core.Edges{Left: uiPt(2), Right: uiPt(2)},
							}
						},
					},
					volumeControl,
					optionsMenu,
				},
			},
		},
	}

	surface := core.View{
		Style:   fillBox,
		OnPress: onSurfacePress,
		Children: []core.Node{
			player.View{Player: p, Fit: player.Contain, Style: fillBox, TestID: "video-surface"},
			subtitleOverlay,
			bufferingOverlay,
			feedbackOverlay,
			bottomScrim,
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

func drawVideoScrubber(d *core.Drawing, w, h, playedFrac, bufferedFrac, hoverFrac float32, scrubbing bool, pr theme.Roles) {
	drawMediaScrubRail(d, w, h, mediaScrubRailSpec{
		PlayedFrac:   playedFrac,
		BufferedFrac: bufferedFrac,
		HoverFrac:    hoverFrac,
		Scrubbing:    scrubbing,
		ShowThumb:    true,
		SurfaceBG:    pr.Popover,
		Roles:        pr,
	})
}
