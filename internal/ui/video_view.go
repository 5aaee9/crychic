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

func videoOverlayStyle(radius core.Points) core.Style {
	return core.Style{
		CornerRadius: radius,
		Background:   theme.ColorPopover,
		BorderWidth:  1,
		BorderColor:  theme.ColorBorder,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(10), Color: theme.ColorShadow}},
	}
}

func videoCenteredOverlay() core.Style {
	return core.Style{
		Position:       core.Absolute,
		Top:            core.Pt(0),
		Left:           core.Pt(0),
		Width:          core.Pct(100),
		Height:         core.Pct(100),
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
	}
}

// videoBadges marks a video's thumbnail with a play button in its middle
// and, when known, its length in a corner. Presses reach the thumbnail.
// The thumbnail's box must be positioned.
func (a *App) videoBadges(duration func() time.Duration, playSize core.Points) core.Node {
	play := videoOverlayStyle(uiPt(999))
	play.Width = core.Pt(playSize)
	play.Height = core.Pt(playSize)
	play.AlignItems = core.AlignCenter
	play.JustifyContent = core.JustifyCenter
	return core.Group{
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style:         videoCenteredOverlay(),
			Children: []core.Node{
				core.View{
					Style: play,
					Children: []core.Node{
						core.Icon{
							SVG: lucide.Play(),
							Style: core.Style{
								FontSize: playSize * 0.44,
								Color:    theme.ColorText,
								// Optical centering for the right-pointing play triangle.
								Margin: core.Edges{Left: playSize * 0.06},
							},
						},
					},
				},
			},
		},
		core.Show{
			When: func() bool { return duration() > 0 },
			Then: func(*core.Scope) core.Node {
				badge := videoOverlayStyle(uiPt(6))
				badge.Position = core.Absolute
				badge.Right = core.Pt(uiPt(6))
				badge.Bottom = core.Pt(uiPt(6))
				badge.Padding = edgesXY(uiPt(6), uiPt(2.5))
				return core.View{
					PointerEvents: core.PointerEventsNone,
					Style:         badge,
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return formatMediaDuration(duration()) },
							Style: core.Style{
								FontSize:    uiPt(11.5),
								FontWeight:  core.FontWeightMedium,
								FontVariant: core.FontTabularNums,
								Color:       theme.ColorText,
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
	request lightboxRequest
	path    string
	stream  *media.StreamReader
}

// videoLoad is a video to open and whether it may stream.
type videoLoad struct {
	request lightboxRequest
	ref     media.FileRef
	stream  bool
}

// videoStageControl bridges videoStage state, chrome visibility, fullscreen
// toggling, and manual refresh to the surrounding lightbox chrome.
type videoStageControl struct {
	loading          *core.Signal[bool]
	controlsVisible  *core.Signal[*core.Memo[bool]]
	fullscreenMedia  func() bool
	toggleFullscreen func()
	refresh          func()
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
	return volumeFeedbackIcon(vol, muted || !hasAudio).svg()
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
func (a *App) videoStage(cx *core.Scope, viewer *lightboxSession, stageBox func() core.Size, openExternally func(), ctrl *videoStageControl) core.View {
	request := func() lightboxRequest {
		r := viewer.request(a)
		if t := r.target; t != nil && t.IsVideo && t.MXC != "" {
			return r
		}
		return lightboxRequest{}
	}
	download := core.NewSignal(cx, mediaProgress{})
	// streamFailed names the video the player could not stream, and
	// playFailed the one it refused to play from its local copy.
	streamFailed := core.NewSignal(cx, lightboxRequest{})
	playFailed := core.NewSignal(cx, lightboxRequest{})
	cx.Effect(func() {
		_ = request()
		download.Set(mediaProgress{})
		streamFailed.Set(lightboxRequest{})
		playFailed.Set(lightboxRequest{})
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

	videoFile := a.videoFileFn
	fileRes := core.NewResource(
		cx,
		func() (videoLoad, bool) {
			r := request()
			t := r.target
			if t == nil || (r.mgr == nil && videoFile == nil) {
				return videoLoad{}, false
			}
			return videoLoad{
				request: r,
				ref:     media.FileRef{MXC: t.MXC, File: t.EncFile, Name: t.Filename, MIME: t.MIME, Size: t.Size},
				stream:  videoFile == nil && streamFailed.Get() != r,
			}, true
		},
		func(ctx context.Context, load videoLoad, info core.ResourceInfo) (videoSource, error) {
			if videoFile != nil {
				path, err := videoFile(ctx, load.ref)
				return videoSource{request: load.request, path: path}, err
			}
			mgr := load.request.mgr
			if info.Refetching {
				mgr.InvalidateMediaFile(ctx, load.ref.MXC, load.ref.File)
			}
			if path, ok := mgr.CachedMediaFile(ctx, load.ref); ok {
				return videoSource{request: load.request, path: path}, nil
			}
			if load.stream {
				if sr, ok := mgr.OpenStream(ctx, load.ref); ok {
					return videoSource{request: load.request, stream: sr}, nil
				}
			}
			path, err := mgr.MediaFile(ctx, load.ref, func(downloaded, total int64) {
				cx.Post(func() {
					if ctx.Err() == nil && request() == load.request {
						download.Set(mediaProgress{downloaded, total})
					}
				})
			})
			return videoSource{request: load.request, path: path}, err
		},
	)
	source := func() (videoSource, bool) {
		if src, ok := fileRes.Get(); ok && src.request == request() && (src.path != "" || src.stream != nil) {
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
		if request().target == nil || fileRes.Loading() {
			return nil
		}
		return fileRes.Err()
	}
	failed := func() bool {
		r := request()
		return r.target != nil && (playFailed.Get() == r || downloadErr() != nil)
	}
	progress := func() (float32, bool) {
		d := download.Get()
		if d.total <= 0 {
			return 0, false
		}
		return min(float32(d.done)*100/float32(d.total), 100), true
	}
	refreshVideo := func() {
		if request().target == nil || fileRes.Loading() {
			return
		}
		cx.Batch(func() {
			streamFailed.Set(lightboxRequest{})
			playFailed.Set(lightboxRequest{})
			download.Set(mediaProgress{})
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
		if t := request().target; t != nil {
			return t.Thumb
		}
		return media.Ref{}
	}, nil)

	return core.View{
		Style: core.Style{
			Width:          core.Pct(100),
			Height:         core.Pct(100),
			Position:       core.Relative,
			Overflow:       core.Hidden,
			Background:     theme.ColorRail,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_, ok := source()
					return ok && !failed() && !fileRes.Loading()
				},
				Then: func(playerCx *core.Scope) core.Node {
					src, _ := source()
					session := a.openVideoSession(playerCx, src, streamFailed, playFailed)
					return a.videoPlayerView(playerCx, session, stageBox, ctrl)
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
									Style:         videoCenteredOverlay(),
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

type videoTracks struct {
	audio, subtitles []player.Track
}

func classifyVideoTracks(info *player.Info) *videoTracks {
	if info == nil {
		return nil
	}
	tracks := &videoTracks{}
	for _, track := range info.Tracks {
		switch track.Kind {
		case player.Audio:
			tracks.audio = append(tracks.audio, track)
		case player.Subtitle:
			tracks.subtitles = append(tracks.subtitles, track)
		}
	}
	return tracks
}

type videoPlaybackSettings struct {
	tracks                    *videoTracks
	audioTrack, subtitleTrack int
	rate, volume              float64
	loop, muted               bool
}

func (settings videoPlaybackSettings) hasAudio() bool {
	return settings.tracks == nil || len(settings.tracks.audio) > 0
}

type videoPlayback struct {
	playbackState
	videoPlaybackSettings
	buffered time.Duration
}

type videoSession struct {
	player     *player.Player
	snapshot   *core.Signal[videoPlayback]
	saveVolume func(float64, bool)
}

func (a *App) openVideoSession(cx *core.Scope, src videoSource, streamFailed, playFailed *core.Signal[lightboxRequest]) *videoSession {
	// The player's sound goes through an nsgo output on the calls' output
	// device; without one it plays on the system's default.
	var device string
	if a.callPrefs != nil {
		_, device = a.deviceChoice(a.callPrefs.GetUntracked())
	}
	var opts []player.Option
	var p *player.Player
	output, err := openMediaOutput(cx, a.audioOutputFn, device, func(error) {
		if p != nil {
			p.Pause()
		}
	})
	if err != nil {
		log.Warn().Err(err).Msg("Failed to open video audio output; using the system's default")
	} else {
		opts = append(opts, output.option())
	}
	p = player.New(cx, opts...)
	cx.Cleanup(func() {
		// Unblock range reads before Close joins the decoder goroutines.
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

	volume, muted := a.initialVideoVolume()
	p.SetVolume(volume)
	p.SetMuted(muted)
	failed := playFailed
	if src.stream != nil {
		failed = streamFailed // Reload the full file before showing a playback error.
		p.OpenStream(io.NewSectionReader(src.stream, 0, src.stream.Size()))
	} else {
		p.Open(src.path)
	}
	p.Play()

	tracks := core.NewMemo(cx, func() *videoTracks { return classifyVideoTracks(p.Info()) })
	snapshot := core.NewSignal(cx, videoPlayback{
		videoPlaybackSettings: videoPlaybackSettings{volume: volume, muted: muted, rate: 1},
	})
	var reported bool
	cx.Effect(func() {
		st := playbackStateOf(p)
		if st.Err != nil {
			if !reported {
				reported = true
				log.Warn().Err(st.Err).Msg("Video playback error")
				cx.Post(func() { failed.Set(src.request) })
			}
			return
		}
		snapshot.Set(videoPlayback{
			playbackState: st,
			buffered:      p.Buffered(),
			videoPlaybackSettings: videoPlaybackSettings{
				tracks:        tracks.Get(),
				audioTrack:    p.AudioTrack(),
				subtitleTrack: p.SubtitleTrack(),
				rate:          p.Rate(),
				volume:        p.Volume(),
				loop:          p.Loop(),
				muted:         p.Muted(),
			},
		})
	})
	return &videoSession{player: p, snapshot: snapshot, saveVolume: a.saveVideoVolume}
}

func (session *videoSession) togglePlayback() {
	st := session.snapshot.GetUntracked()
	if st.Playing {
		session.player.Pause()
		return
	}
	if st.Ended {
		session.player.Seek(0, player.Exact)
	}
	session.player.Play()
}

func (session *videoSession) setVolume(volume float64, muted bool) {
	session.player.SetVolume(volume)
	session.player.SetMuted(muted)
	session.saveVolume(volume, muted)
}

type videoHUD struct {
	app      *App
	cx       *core.Scope
	session  *videoSession
	settings func() videoPlaybackSettings
	scrubber *mediaScrubBar

	visible, hovered, volumeOpen, menuOpen *core.Signal[bool]
	pinned, shown                          func() bool
	hideTimer, feedbackTimer               *scopeTimer
	feedback                               *core.Signal[videoFeedback]
}

func (a *App) videoPlayerView(cx *core.Scope, session *videoSession, stageBox func() core.Size, ctrl *videoStageControl) core.Node {
	hud := &videoHUD{
		app:           a,
		cx:            cx,
		session:       session,
		scrubber:      newMediaScrubBar(cx, "video-scrubber", nil),
		visible:       core.NewSignal(cx, true),
		hovered:       core.NewSignal(cx, false),
		volumeOpen:    core.NewSignal(cx, false),
		menuOpen:      core.NewSignal(cx, false),
		feedback:      core.NewSignal(cx, videoFeedback{}),
		hideTimer:     newScopeTimer(cx),
		feedbackTimer: newScopeTimer(cx),
	}
	// Keep position updates out of the menus and the auto-hide timer.
	hud.settings = core.NewMemo(cx, func() videoPlaybackSettings { return session.snapshot.Get().videoPlaybackSettings }).Get
	hud.bindVisibility(ctrl)
	hud.bindShortcuts()
	hud.bindScrubber()

	surface := core.View{
		Style:   fillBox,
		OnPress: hud.surfacePress(ctrl),
		Children: []core.Node{
			player.View{Player: session.player, Fit: player.Contain, Style: fillBox, TestID: "video-surface"},
			videoSubtitles(session.player, stageBox, hud.shown),
			hud.bufferingOverlay(),
			hud.feedbackBadge(),
			hud.bottomScrim(),
			hud.controls(ctrl),
		},
	}
	return core.View{
		Style:       fillBox,
		OnMouseMove: func(core.MouseEvent) { hud.show() },
		Children:    []core.Node{surface},
	}
}

func (hud *videoHUD) bindVisibility(ctrl *videoStageControl) {
	cx := hud.cx
	playing := core.NewMemo(cx, func() bool { return hud.session.snapshot.Get().Playing }).Get
	hud.pinned = core.NewMemo(cx, func() bool {
		return (!playing() && !touchInput(cx)) || hud.scrubber.drag.Get().active || hud.hovered.Get() || hud.volumeOpen.Get() || hud.menuOpen.Get()
	}).Get
	shown := core.NewMemo(cx, func() bool { return hud.pinned() || hud.visible.Get() })
	hud.shown = shown.Get
	if ctrl != nil && ctrl.controlsVisible != nil {
		ctrl.controlsVisible.Set(shown)
		cx.Cleanup(func() { ctrl.controlsVisible.Set(nil) })
	}
	cx.Effect(func() {
		if !playing() || hud.pinned() {
			hud.hideTimer.Cancel()
			if !playing() {
				hud.visible.Set(true)
			}
		} else if hud.visible.GetUntracked() {
			hud.scheduleHide()
		}
	})
}

func (hud *videoHUD) scheduleHide() {
	if hud.cx.Disposed() {
		return
	}
	if core.Untracked(hud.cx, hud.pinned) {
		hud.hideTimer.Cancel()
		hud.visible.Set(true)
		return
	}
	hud.hideTimer.After(videoControlsHideDelay, func() {
		if !core.Untracked(hud.cx, hud.pinned) {
			hud.visible.Set(false)
		}
	})
}

func (hud *videoHUD) show() {
	if !hud.cx.Disposed() {
		hud.visible.Set(true)
		hud.scheduleHide()
	}
}

func (hud *videoHUD) flash(icon videoFeedbackIcon, text string) {
	if hud.cx.Disposed() {
		return
	}
	hud.feedback.Set(videoFeedback{visible: true, icon: icon, text: text})
	hud.feedbackTimer.After(videoFeedbackDuration, func() {
		hud.feedback.Update(func(f videoFeedback) videoFeedback {
			f.visible = false
			return f
		})
	})
}

func (st videoPlayback) playIcon() videoFeedbackIcon {
	if st.Playing {
		return fbIconPause
	}
	if st.Ended {
		return fbIconReplay
	}
	return fbIconPlay
}

func (hud *videoHUD) togglePlayPause(withFeedback bool) {
	if withFeedback {
		hud.flash(hud.session.snapshot.GetUntracked().playIcon(), "")
	}
	hud.session.togglePlayback()
	hud.show()
}

func (hud *videoHUD) setVolume(volume float64, withFeedback bool) {
	if !hud.session.snapshot.GetUntracked().hasAudio() {
		return
	}
	volume = min(max(volume, 0), 1)
	muted := volume <= 0.001
	hud.session.setVolume(volume, muted)
	if withFeedback {
		hud.flash(volumeFeedbackIcon(volume, muted), fmt.Sprintf("%d%%", int(math.Round(volume*100))))
	}
	hud.show()
}

func (hud *videoHUD) toggleMute(withFeedback bool) {
	st := hud.session.snapshot.GetUntracked()
	if !st.hasAudio() {
		return
	}
	volume, muted := st.volume, !st.muted
	if !muted && volume <= 0.001 {
		volume = 0.5
	}
	hud.session.setVolume(volume, muted)
	if withFeedback {
		label := ""
		if !muted {
			label = fmt.Sprintf("%d%%", int(math.Round(volume*100)))
		}
		hud.flash(volumeFeedbackIcon(volume, muted), label)
	}
	hud.show()
}

func (hud *videoHUD) seekBy(delta time.Duration) {
	st := hud.session.snapshot.GetUntracked()
	if st.Duration <= 0 {
		return
	}
	hud.session.player.Seek(min(max(st.Position+delta, 0), st.Duration), player.Exact)
	hud.show()
	hud.flash(fbIconNone, fmt.Sprintf("%+ds", int(delta/time.Second)))
}

func (hud *videoHUD) bindShortcuts() {
	cx := hud.cx
	step := func(move func()) {
		if !hud.session.snapshot.GetUntracked().Playing {
			move()
			hud.show()
		}
	}
	adjustVolume := func(delta float64) {
		hud.setVolume(hud.session.snapshot.GetUntracked().volume+delta, true)
	}
	cx.OnKey("space", func() { hud.togglePlayPause(true) })
	cx.OnKey("m", func() { hud.toggleMute(true) })
	cx.OnKeyWith("left", core.KeyOptions{Repeat: true}, func() { hud.seekBy(-videoSeekStep) })
	cx.OnKeyWith("right", core.KeyOptions{Repeat: true}, func() { hud.seekBy(videoSeekStep) })
	cx.OnKeyWith("up", core.KeyOptions{Repeat: true}, func() { adjustVolume(videoVolumeStep) })
	cx.OnKeyWith("down", core.KeyOptions{Repeat: true}, func() { adjustVolume(-videoVolumeStep) })
	cx.OnKey(",", func() { step(hud.session.player.StepBackward) })
	cx.OnKey(".", func() { step(hud.session.player.StepForward) })
}

func (hud *videoHUD) surfacePress(ctrl *videoStageControl) func(core.PressEvent) {
	var lastSurfaceClick time.Time
	return func(ev core.PressEvent) {
		if ev.Pointer == core.PointerTouch || touchInput(hud.cx) {
			if hud.shown() && !core.Untracked(hud.cx, hud.pinned) {
				hud.hideTimer.Cancel()
				hud.visible.Set(false)
			} else {
				hud.show()
			}
			return
		}
		if ev.Clicks >= 2 && ctrl != nil && ctrl.toggleFullscreen != nil {
			if time.Since(lastSurfaceClick) < 500*time.Millisecond {
				lastSurfaceClick = time.Time{}
				hud.feedbackTimer.Cancel()
				hud.feedback.Set(videoFeedback{})
				hud.togglePlayPause(false)
			}
			ctrl.toggleFullscreen()
			hud.show()
			return
		}
		lastSurfaceClick = time.Now()
		hud.togglePlayPause(true)
	}
}

func (hud *videoHUD) bufferingOverlay() core.Node {
	return core.Show{
		When: func() bool {
			st := hud.session.snapshot.Get()
			return st.Buffering && st.Playing
		},
		Then: func(*core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				Style:         videoCenteredOverlay(),
				Children: []core.Node{
					hud.app.mediaProgressBadge(nil, func() bool { return true }),
				},
			}
		},
	}
}

func (hud *videoHUD) feedbackBadge() core.Node {
	feedback := hud.feedback
	return core.View{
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
			st := videoCenteredOverlay()
			st.Opacity = op
			st.Transform = core.Transform{Scale: scale}
			st.Transition = motionTransitionMedia(core.TransitionOpacity | core.TransitionTransform)
			return st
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
							st := videoOverlayStyle(uiPt(999))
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
											st := core.Style{FontSize: uiPt(22), Color: theme.ColorText}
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
										Style: core.Style{
											FontSize:    uiPt(14),
											FontWeight:  core.FontWeightSemibold,
											FontVariant: core.FontTabularNums,
											Color:       theme.ColorText,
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
}

func videoSubtitles(p *player.Player, stageBox func() core.Size, hudShown func() bool) core.Node {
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
			nodes = append(nodes, videoSubtitleText(joined, hudShown))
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
}

func videoSubtitleText(joined string, hudShown func() bool) core.Node {
	bubble := videoOverlayStyle(uiPt(8))
	bubble.MaxWidth = core.Pct(85)
	bubble.Padding = edgesXY(uiPt(12), uiPt(6))
	return core.View{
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
				Transition:     motionTransitionMedia(core.TransitionLayout),
			}
		},
		Children: []core.Node{
			core.View{
				Style: bubble,
				Children: []core.Node{
					core.Text{
						Content: joined,
						Style: core.Style{
							FontSize:   uiPt(15),
							FontWeight: core.FontWeightMedium,
							TextAlign:  core.TextAlignCenter,
							Color:      theme.ColorText,
						},
					},
				},
			},
		},
	}
}

func (hud *videoHUD) bindScrubber() {
	scrubber := hud.scrubber
	snapshot := hud.session.snapshot
	var lastScrubSeekAt time.Time
	seekToFrac := func(frac float64, mode player.SeekMode) {
		duration := snapshot.GetUntracked().Duration
		if duration > 0 {
			at := time.Duration(float64(duration) * min(max(frac, 0), 1))
			hud.session.player.Seek(min(max(at, 0), duration), mode)
			hud.show()
		}
	}
	scrubber.style = func() core.Style {
		return core.Style{FlexGrow: 1, MinWidth: core.Pt(uiPt(64)), Height: core.Pt(uiPt(videoScrubBarHeight))}
	}
	scrubber.canStart = func() bool { return snapshot.Get().Duration > 0 }
	scrubber.onHover = hud.show
	scrubber.onStart = hud.show
	scrubber.onMove = func(frac float64) {
		if time.Since(lastScrubSeekAt) >= videoScrubSeekInterval {
			lastScrubSeekAt = time.Now()
			seekToFrac(frac, player.Fast)
		}
	}
	scrubber.onCommit = func(frac float64, _ bool) { seekToFrac(frac, player.Exact) }
	scrubber.onCancel = hud.scheduleHide
	scrubber.rail = func() mediaScrubRailSpec {
		st := snapshot.Get()
		rail := mediaScrubRailSpec{ShowThumb: true, Roles: hud.app.roles()}
		if st.Duration > 0 {
			rail.PlayedFrac = float32(float64(st.Position) / float64(st.Duration))
			rail.BufferedFrac = float32(float64(st.buffered) / float64(st.Duration))
		}
		return rail
	}
	scrubber.overlay = func(box core.LayoutBox, previewFrac func() float64) core.Node {
		return core.View{
			TestID:        "video-scrub-preview",
			PointerEvents: core.PointerEventsNone,
			StyleFunc: func() core.Style {
				bw := float32(box.Width())
				const estBubbleW = float32(50)
				centerX := float32(previewFrac()) * bw
				left := min(max(centerX-estBubbleW/2, 0), max(bw-estBubbleW, 0))
				st := videoOverlayStyle(uiPt(6))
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
						dur := snapshot.Get().Duration
						return formatMediaDuration(time.Duration(float64(dur) * previewFrac()))
					},
					Style: core.Style{
						FontSize:    uiPt(11.5),
						FontWeight:  core.FontWeightMedium,
						FontVariant: core.FontTabularNums,
						Color:       theme.ColorText,
					},
				},
			},
		}
	}
}

func videoHUDButtonStyle(disabled, active bool) core.Style {
	st := mediaIconButtonStyle(30, 6)
	st.FlexShrink = core.NoShrink
	if active {
		st.Background = theme.ColorActive
	}
	if !disabled {
		st.Cursor = core.CursorPointer
		st.Hover = &core.Style{Background: theme.ColorHover}
		st.Active = &core.Style{Background: theme.ColorActive}
	}
	return st
}

func (hud *videoHUD) playToggle() core.Node {
	cx := hud.cx
	icon := core.NewMemo(cx, func() videoFeedbackIcon { return hud.session.snapshot.Get().playIcon() }).Get
	label := func() string {
		switch icon() {
		case fbIconPause:
			return locales.ModalVideoPause(cx)
		case fbIconReplay:
			return locales.ModalVideoReplay(cx)
		default:
			return locales.AttachPlayVideoLabel(cx)
		}
	}
	return base.Button{
		TestID:    "video-play-toggle",
		LabelFunc: label,
		Tooltip:   hud.app.tooltipFunc(label),
		OnPress:   func(core.PressEvent) { hud.togglePlayPause(false) },
		Style:     videoHUDButtonStyle(false, false),
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG { return icon().svg() },
				StyleFunc: func() core.Style {
					st := core.Style{FontSize: uiPt(16), Color: theme.ColorText}
					if icon() == fbIconPlay {
						// Optical centering for the right-pointing play triangle.
						st.Margin = core.Edges{Left: uiPt(1.5)}
					}
					return st
				},
			},
		},
	}
}

func (hud *videoHUD) volumeControl() core.Node {
	cx := hud.cx
	label := func() string {
		st := hud.settings()
		if !st.hasAudio() {
			return locales.ModalVideoNoAudio(cx)
		}
		if st.muted || st.volume <= 0.001 {
			return locales.CallUnmute(cx)
		}
		return locales.CallMute(cx)
	}
	open := func() bool { return hud.volumeOpen.Get() && hud.settings().hasAudio() }
	trigger := base.Button{
		TestID:    "video-mute-toggle",
		LabelFunc: label,
		Tooltip:   hud.app.tooltipFunc(label),
		Disabled:  func() bool { return !hud.settings().hasAudio() },
		OnPress:   func(core.PressEvent) { hud.toggleMute(false) },
		StyleFunc: func() core.Style { return videoHUDButtonStyle(!hud.settings().hasAudio(), open()) },
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					st := hud.settings()
					return videoVolumeIcon(st.volume, st.muted, st.hasAudio())
				},
				StyleFunc: func() core.Style {
					color := theme.ColorText
					if !hud.settings().hasAudio() {
						color = theme.ColorTextFaint
					}
					return core.Style{FontSize: uiPt(16), Color: color}
				},
			},
		},
	}
	percent := func() float64 {
		st := hud.settings()
		if st.muted {
			return 0
		}
		return math.Round(st.volume * 100)
	}
	percentText := func(v float64) string { return fmt.Sprintf("%d%%", int(math.Round(v))) }
	popup := videoOverlayStyle(uiPt(10))
	popup.Padding = core.All(uiPt(10))
	popup.Gap = uiPt(6)
	popup.AlignItems = core.AlignCenter
	popup.Transition = motionTransitionPopover()
	return base.HoverCard{
		Open: open,
		OnOpenChange: func(open bool, _ base.Reason) {
			if open && !hud.settings().hasAudio() {
				return
			}
			hud.volumeOpen.Set(open)
			if open {
				hud.show()
			}
		},
		OpenDelay:     160 * time.Millisecond,
		CloseDelay:    240 * time.Millisecond,
		Placement:     core.PlaceTop,
		Align:         core.AlignCenter,
		Offset:        uiPt(8),
		Margin:        uiPt(8),
		StartingStyle: menuEnterStyle(motionFromBelow),
		EndingStyle:   menuExitStyle(),
		PopupStyle:    popup,
		Trigger:       trigger,
		Children: []core.Node{
			core.Text{
				TestID:      "video-volume-percent",
				ContentFunc: func() string { return percentText(percent()) },
				Style: core.Style{
					FontSize:    uiPt(11),
					FontWeight:  core.FontWeightMedium,
					FontVariant: core.FontTabularNums,
					Color:       theme.ColorTextSecondary,
				},
			},
			nsui.Slider{
				TestID:    "video-volume-slider",
				Axis:      base.Vertical,
				Min:       0,
				Max:       100,
				Step:      5,
				LabelFunc: func() string { return locales.ModalVideoVolume(cx) },
				ValueText: percentText,
				Value:     percent,
				OnChange:  func(v float64) { hud.setVolume(v/100, false) },
				Style:     core.Style{Height: core.Pt(uiPt(96))},
			},
		},
	}
}

func (hud *videoHUD) trackOptions(tracks *videoTracks) []dropdownItem {
	if tracks == nil {
		return nil
	}
	cx := hud.cx
	var groups []dropdownItem
	addGroup := func(list []player.Track, heading, off func() string, selected func() int, choose func(int) error) {
		group := dropdownItem{label: heading}
		addItem := func(trackID int, label func() string) {
			group.submenu = append(group.submenu, radioChoice(label, func() bool {
				if trackID < 0 {
					return selected() < 0
				}
				return selected() == trackID
			}, func() {
				_ = choose(trackID)
				hud.show()
			}))
		}
		if off != nil {
			addItem(-1, off)
		}
		for index, track := range list {
			addItem(track.ID, func() string { return formatMediaTrackLabel(cx, track, index) })
		}
		groups = append(groups, group)
	}
	if len(tracks.audio) > 1 {
		addGroup(tracks.audio, func() string { return locales.ModalVideoAudioTrack(cx) }, nil,
			func() int { return hud.settings().audioTrack }, hud.session.player.SelectAudio)
	}
	if len(tracks.subtitles) > 0 {
		addGroup(tracks.subtitles, func() string { return locales.ModalVideoSubtitles(cx) },
			func() string { return locales.ModalVideoSubtitlesOff(cx) },
			func() int { return hud.settings().subtitleTrack }, hud.session.player.SelectSubtitle)
	}
	return groups
}

func (hud *videoHUD) playbackOptions() []dropdownItem {
	var items []dropdownItem
	for _, rate := range videoPlaybackRates {
		items = append(items, radioChoice(
			func() string { return formatPlaybackRate(rate) },
			func() bool { return math.Abs(hud.settings().rate-rate) < 0.01 },
			func() {
				hud.session.player.SetRate(rate)
				hud.show()
			},
		))
	}
	return append(items, dropdownItem{separator: true}, dropdownItem{
		checkbox: true,
		label:    func() string { return locales.ModalVideoLoop(hud.cx) },
		checked:  func() bool { return hud.settings().loop },
		onSelect: func() {
			hud.session.player.SetLoop(!hud.settings().loop)
			hud.show()
		},
	})
}

func (hud *videoHUD) optionsTrigger() core.Node {
	showRate := func() bool { return math.Abs(hud.settings().rate-1) >= 0.01 }
	return core.View{
		StyleFunc: func() core.Style {
			st := videoHUDButtonStyle(false, hud.menuOpen.Get())
			if showRate() {
				st.Width = core.Length{}
				st.Padding = edgesXY(uiPt(8), 0)
				st.Direction = core.Row
				st.Gap = uiPt(4)
				if !hud.menuOpen.Get() {
					st.Background = theme.ColorFill
				}
			}
			return st
		},
		Children: []core.Node{
			core.Show{
				When: showRate,
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return formatPlaybackRate(hud.settings().rate) },
						Style: core.Style{
							FontSize:    uiPt(11.5),
							FontWeight:  core.FontWeightMedium,
							FontVariant: core.FontTabularNums,
							Color:       theme.ColorText,
						},
					}
				},
			},
			core.Icon{
				SVG:   lucide.Ellipsis(),
				Style: core.Style{FontSize: uiPt(16), Color: theme.ColorText},
			},
		},
	}
}

func (hud *videoHUD) optionsMenu() core.Node {
	const testID = "video-options-toggle"
	a, cx := hud.app, hud.cx
	label := func() string { return locales.ModalVideoOptions(cx) }
	offset := uiPt(8)
	setOpen := func(open bool) {
		hud.menuOpen.Set(open)
		if open {
			hud.show()
		}
	}
	return core.Show{
		// iOS does not report menu dismissal, so it cannot release the HUD.
		When: func() bool { return useNativeMenu(cx) && cx.Env().OS() != core.OSIOS },
		Then: func(cx *core.Scope) core.Node {
			ref := &core.Ref{}
			return base.Button{
				Ref: ref, TestID: testID, LabelFunc: label, Tooltip: a.tooltipFunc(label),
				Style: core.Style{Cursor: core.CursorPointer}, Expanded: hud.menuOpen.Get,
				Children: []core.Node{hud.optionsTrigger()},
				OnPress: func(core.PressEvent) {
					box, ok := ref.Bounds()
					if !ok || hud.menuOpen.Get() {
						return
					}
					items := hud.playbackOptions()
					if groups := hud.trackOptions(hud.settings().tracks); len(groups) > 0 {
						items = append(items, dropdownItem{separator: true})
						items = append(items, groups...)
					}
					box.Origin.Y -= offset
					box.Size.Height += 2 * offset
					setOpen(true)
					cx.PopupMenuBelow(nativeMenuItems(items), box, func() {
						if !hud.cx.Disposed() {
							setOpen(false)
						}
					})
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			tracks := core.NewMemo(cx, func() *videoTracks { return hud.settings().tracks })
			items := []core.Node{a.adwContextMenuHeading(func() string { return locales.MediaPlaybackSpeed(cx) })}
			items = append(items, a.adwMenuRows(cx, hud.playbackOptions())...)
			items = append(items, core.Dynamic(func(cx *core.Scope) core.Node {
				var rows core.Group
				for _, group := range hud.trackOptions(tracks.Get()) {
					rows = append(rows, a.adwContextMenuSeparator(), a.adwContextMenuHeading(group.label))
					rows = append(rows, a.adwMenuRows(cx, group.submenu)...)
				}
				return rows
			}))
			menu := a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, testID, hud.optionsTrigger(), items...)
			menu.Placement = core.PlaceTop
			menu.Offset = offset
			menu.Open = hud.menuOpen.Get
			menu.Tooltip = a.tooltipFunc(label)
			menu.OnOpenChange = func(open bool, _ base.Reason) { setOpen(open) }
			return menu
		},
	}
}

func (hud *videoHUD) bottomScrim() core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			op := core.Alpha(0)
			if hud.shown() {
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
						{Color: nsui.Alpha(hud.app.roles().Shadow, 0.55)},
					},
				}},
				Transition: motionTransitionMedia(core.TransitionOpacity),
			}
		},
	}
}

func (hud *videoHUD) controls(ctrl *videoStageControl) core.Node {
	bar := hud.controlBar(ctrl)
	return core.View{
		TestID:    "video-controls-overlay",
		InertFunc: func() bool { return !hud.shown() },
		StyleFunc: func() core.Style {
			op := core.Alpha(0)
			ty := uiPt(8)
			if hud.shown() {
				op = core.Alpha(1)
				ty = 0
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
				PointerEvents:  core.PointerEventsBoxNone,
				Transition:     motionTransitionMedia(core.TransitionOpacity | core.TransitionTransform),
			}
		},
		Children: []core.Node{
			retainedPresence(hud.shown, motionQuick, func(*core.Scope) core.Node { return bar }),
		},
	}
}

func (hud *videoHUD) controlBar(ctrl *videoStageControl) core.Node {
	bar := videoOverlayStyle(uiPt(12))
	bar.Width = core.Pct(100)
	bar.MaxWidth = core.Pt(uiPt(680))
	bar.Direction = core.Row
	bar.AlignItems = core.AlignCenter
	bar.Gap = uiPt(6)
	bar.Padding = edgesXY(uiPt(10), uiPt(6))
	timeStyle := core.Style{
		FlexShrink:  core.NoShrink,
		FontSize:    uiPt(12),
		FontVariant: core.FontTabularNums,
		Color:       theme.ColorText,
		Margin:      core.Edges{Left: uiPt(2), Right: uiPt(2)},
	}
	durationStyle := timeStyle
	durationStyle.Color = theme.ColorTextSecondary
	return core.View{
		TestID:  "video-controls-bar",
		OnPress: func(core.PressEvent) { hud.show() },
		OnMouseEnter: func(core.MouseEvent) {
			hud.hovered.Set(true)
			hud.show()
		},
		OnMouseLeave: func(core.MouseEvent) {
			hud.hovered.Set(false)
		},
		StyleFunc: func() core.Style {
			if ctrl != nil && ctrl.fullscreenMedia != nil && ctrl.fullscreenMedia() {
				return hud.app.floatingToolbarStyle(hud.cx, bar)
			}
			return bar
		},
		Children: []core.Node{
			hud.playToggle(),
			core.Text{
				TestID: "video-current-time",
				ContentFunc: func() string {
					st := hud.session.snapshot.Get()
					pos := st.Position
					if sc := hud.scrubber.drag.Get(); sc.active && st.Duration > 0 {
						pos = time.Duration(float64(st.Duration) * sc.frac)
					}
					return formatMediaDuration(pos)
				},
				Style: timeStyle,
			},
			hud.scrubber,
			core.Text{
				TestID: "video-duration",
				ContentFunc: func() string {
					return formatMediaDuration(hud.session.snapshot.Get().Duration)
				},
				Style: durationStyle,
			},
			hud.volumeControl(),
			hud.optionsMenu(),
		},
	}
}
