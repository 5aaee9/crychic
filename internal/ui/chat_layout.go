// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

const (
	messageAvatarGap = core.Points(12)

	// Adaptive horizontal insets for chat timelines: tight on narrow/mobile
	// viewports, smoothly ramping on medium desktop widths, and centering a
	// comfortable reading column on wide viewports (AdwClamp style). The right
	// inset carries a slight optical bias (+4pt narrow -> +16pt wide) to
	// balance the 48pt avatar+gap gutter on the left.
	chatPadLeftMin    = core.Points(12)
	chatPadRightMin   = core.Points(16)
	chatPadXRampStart = core.Points(440)
	chatPadXRampEnd   = core.Points(960)
	chatPadLeftMax    = core.Points(20)
	chatPadRightMax   = core.Points(36)
	chatMaxContentW   = chatPadXRampEnd - chatPadLeftMax - chatPadRightMax // 904pt (continuous at ramp end)
	// chatPadTop is the fixed height of the top-of-history status header
	// ("Loading earlier messages…" / "No earlier messages") above topSpacer.
	chatPadTop = core.Points(44)
	// chatTypingStripHeight is the height of the typing indicator overlay at the
	// bottom of the timeline. chatPadBottom reserves this space inside the scroll
	// content so the newest message stays clear of the typing bar when at bottom,
	// while the band stays transparent and click-through when nobody is typing.
	chatTypingStripHeight   = core.Points(18)
	chatPadBottom           = core.Points(10) + chatTypingStripHeight
	chatOverscanScreens     = core.Points(1.5)
	chatRefillScreens       = core.Points(0.5)
	chatLoadMoreScreens     = core.Points(1.5)
	chatWidthResetDelta     = core.Points(2)
	chatHeightEpsilon       = core.Points(0.5)
	chatMinCompactHeight    = core.Points(24)
	chatUnreadDividerHeight = core.Points(32)
	chatDayDividerHeight    = core.Points(32)
	// chatPageFraction matches GTK's page_increment: a page step keeps the
	// previous screen's last tenth in view as reading context.
	chatPageFraction = core.Points(0.9)
	// chatMaxAnimatedScreens caps programmatic animated jumps so long cross-window
	// jumps commit in one step instead of churning rows every animation frame.
	chatMaxAnimatedScreens = core.Points(2)
	// chatAvatarStickyInset is how far a group's avatar pins below the viewport top.
	chatAvatarStickyInset = core.Points(8)
)

// chatWindowGroup describes one mounted group box inside the virtual window.
type chatWindowGroup struct {
	Key        string
	HeadIdx    int   // index in chatTimelineModel.Rows, or -1 for status/status-group rows
	RowIndices []int // row indices in chatTimelineModel.Rows mounted inside this box
}

// chatWindow is the layout engine's materialized virtual window for one scroll offset.
type chatWindow struct {
	TopSpacer    core.Points
	BottomSpacer core.Points
	First        int
	Last         int
	Groups       []chatWindowGroup
}

// chatLayout owns row heights, O(log N) prefix offsets via a Fenwick tree,
// virtual-window hysteresis, and stable group-box key retention. It has no
// locking or signal side effects; its owning chatView serializes all access.
type chatLayout struct {
	textScale, imageScale float32
	messageGroupGap       core.Points
	contentEpoch          uint64
	model                 *chatTimelineModel
	viewportW             core.Points
	viewportH             core.Points
	heights               map[string]core.Points
	rowCompact            map[string]bool
	rowGroup              map[string]string

	rowH   []core.Points
	bit    []float64 // 1-based Fenwick tree of rowH in float64 to avoid float32 drift
	totalH core.Points

	winFirst int
	winLast  int

	// peekLinkPreview reports a cached homeserver preview for a link, so
	// unmeasured rows reserve the card's height. Nil in local-only mode.
	peekLinkPreview func(url string) bool
}

func newChatLayout() *chatLayout {
	return &chatLayout{
		textScale:       1,
		imageScale:      1,
		messageGroupGap: uiPt(core.Points(config.DefaultChatMessageGroupGap)),
		heights:         make(map[string]core.Points),
		rowCompact:      make(map[string]bool),
		rowGroup:        make(map[string]string),
		winFirst:        -1,
		winLast:         -1,
	}
}

// layoutCacheKey identifies the geometry and typography parameters under which
// cached row heights remain valid across room switches.
type layoutCacheKey struct {
	viewportW       core.Points
	textScale       float32
	imageScale      float32
	messageGroupGap core.Points
	contentEpoch    uint64
}

func (a layoutCacheKey) matches(b layoutCacheKey) bool {
	if a.viewportW <= 0 || b.viewportW <= 0 {
		return false
	}
	return math.Abs(float64(a.viewportW-b.viewportW)) <= float64(uiPt(chatWidthResetDelta)) &&
		a.textScale == b.textScale &&
		a.imageScale == b.imageScale &&
		a.messageGroupGap == b.messageGroupGap &&
		a.contentEpoch == b.contentEpoch
}

func (l *chatLayout) cacheKey() layoutCacheKey {
	return layoutCacheKey{
		viewportW:       l.viewportW,
		textScale:       l.textScale,
		imageScale:      l.imageScale,
		messageGroupGap: l.messageGroupGap,
		contentEpoch:    l.contentEpoch,
	}
}

func (l *chatLayout) ExportHeights() (layoutCacheKey, map[string]core.Points) {
	if len(l.heights) == 0 || l.viewportW <= 0 {
		return layoutCacheKey{}, nil
	}
	return l.cacheKey(), maps.Clone(l.heights)
}

func (l *chatLayout) ImportHeights(key layoutCacheKey, heights map[string]core.Points) {
	if len(heights) == 0 || !l.cacheKey().matches(key) {
		return
	}
	l.heights = maps.Clone(heights)
}

// Reset clears per-room cached heights, window bounds, and group boxes while
// preserving viewport dimensions.
func (l *chatLayout) Reset() {
	l.model = nil
	l.heights = make(map[string]core.Points)
	l.rowCompact = make(map[string]bool)
	l.rowGroup = make(map[string]string)
	l.rowH = l.rowH[:0]
	l.bit = l.bit[:0]
	l.totalH = 0
	l.winFirst, l.winLast = -1, -1
}

func (l *chatLayout) SetScales(textScale, imageScale float32) bool {
	if l.textScale == textScale && l.imageScale == imageScale {
		return false
	}
	l.textScale, l.imageScale = textScale, imageScale
	l.InvalidateUnmountedHeights()
	return true
}

func (l *chatLayout) SetMessageGroupGap(gap core.Points) bool {
	if l.messageGroupGap == gap {
		return false
	}
	l.messageGroupGap = gap
	l.InvalidateUnmountedHeights()
	return true
}

type chatRowBox struct {
	marginL, marginR core.Points
	padL, padR       core.Points
	radius           core.Points
}

// chatTimelinePad returns the adaptive left/right content insets for a chat
// timeline of width viewport. Zero/negative widths fall back to messageRowPadLeft.
func chatTimelinePad(viewport core.Points) (left, right core.Points) {
	if viewport <= 0 {
		p := uiPt(messageRowPadLeft)
		return p, p
	}
	switch {
	case viewport <= uiPt(chatPadXRampStart):
		return uiPt(chatPadLeftMin), uiPt(chatPadRightMin)
	case viewport <= uiPt(chatPadXRampEnd):
		t := (viewport - uiPt(chatPadXRampStart)) / uiPt(chatPadXRampEnd-chatPadXRampStart)
		l := core.Points(math.Round(float64(uiPt(chatPadLeftMin) + uiPt(chatPadLeftMax-chatPadLeftMin)*t)))
		r := core.Points(math.Round(float64(uiPt(chatPadRightMin) + uiPt(chatPadRightMax-chatPadRightMin)*t)))
		return l, r
	default:
		extra := core.Points(math.Round(float64((viewport - uiPt(chatMaxContentW) - uiPt(chatPadLeftMax+chatPadRightMax)) / 2)))
		return uiPt(chatPadLeftMax) + extra, uiPt(chatPadRightMax) + extra
	}
}

// chatRowBoxLayout splits chatTimelinePad into the message row's outer margin,
// inner padding, and corner radius. While messages span the full pane width
// (<= chatPadXRampEnd), rows stay full-bleed with square corners; once clamped
// into a centered column on wide screens, the hover/selection surface is
// symmetrically centered (matching the composer) with extra inner right padding
// to balance the left avatar gutter.
func chatRowBoxLayout(viewport core.Points) chatRowBox {
	padL, padR := chatTimelinePad(viewport)
	if viewport <= uiPt(chatPadXRampEnd) {
		return chatRowBox{padL: padL, padR: padR}
	}
	margin := core.Points(math.Round(float64((padL+padR)/2))) - uiPt(20)
	return chatRowBox{
		marginL: margin,
		marginR: margin,
		padL:    padL - margin,
		padR:    padR - margin,
		radius:  uiPt(8),
	}
}

func (a *App) chatViewportW() core.Points {
	if a.chatView == nil || a.chatView.viewportWidth == nil {
		return 0
	}
	return a.chatView.viewportWidth.Get()
}

func (a *App) chatTimelinePadLeft() core.Points {
	left, _ := chatTimelinePad(a.chatViewportW())
	return left
}

func (a *App) chatComposerSideInset() core.Points {
	w := a.chatViewportW()
	if w <= 0 {
		return uiPt(composerSideInset)
	}
	if box := chatRowBoxLayout(w); box.marginL > 0 || box.marginR > 0 {
		return core.Points(math.Round(float64((box.marginL + box.marginR) / 2)))
	}
	padL, padR := chatTimelinePad(w)
	return core.Points(math.Round(float64((padL + padR) / 2)))
}

func messageContentWidth(viewport core.Points) core.Points {
	padL, padR := chatTimelinePad(viewport)
	return max(0, viewport-padL-padR-uiPt(messageAvatarSize+messageAvatarGap))
}

func reactionHeight(textScale float32) core.Points {
	return max(uiPt(24), scalePt(uiPt(18), textScale)+uiPt(6))
}

func previewRowHeight(textScale float32) core.Points {
	return scalePt(uiPt(linkPreviewCardHeight), textScale) + uiPt(linkPreviewMarginTop) + uiPt(linkPreviewMarginBelow)
}

// estimateChatRowHeight estimates the layout height of a compiled row before
// native layout reports its measured height.
func (l *chatLayout) estimateChatRowHeight(r chatRow) core.Points {
	width := l.viewportW
	avail := messageContentWidth(width)
	pt := func(base core.Points) core.Points { return scalePt(base, l.textScale) }
	switch r.Kind {
	case chatRowStatusGroup:
		return pt(uiPt(36))
	case chatRowIgnored:
		return uiPt(14) + pt(uiPt(20))
	case chatRowUnreadDivider:
		return pt(uiPt(chatUnreadDividerHeight))
	case chatRowDayDivider:
		return pt(uiPt(chatDayDividerHeight))
	}
	minH := l.messageGroupGap + uiPt(messageRowPadBottom) + max(uiPt(core.Points(34)), pt(uiPt(34)))
	baseH := l.messageGroupGap + uiPt(messageRowPadBottom) + pt(uiPt(22))
	m := r.Msg
	switch {
	case r.Compact:
		minH = pt(uiPt(chatMinCompactHeight))
		baseH = uiPt(4)
	case emoteReplacesHeader(m):
		baseH = l.messageGroupGap + uiPt(messageRowPadBottom)
	}
	if m == nil {
		return minH
	}
	if r.Kind == chatRowStatus {
		charsPerLine := max(1, int(max(uiPt(core.Points(180)), width-uiPt(64))/pt(uiPt(7.0))))
		estRunes := utf8.RuneCountInString(m.Body)
		if estRunes == 0 {
			estRunes = 32 + utf8.RuneCountInString(m.SenderName) + utf8.RuneCountInString(m.StatusTargetName) +
				utf8.RuneCountInString(m.StatusValue) + utf8.RuneCountInString(m.StatusPrevValue) + utf8.RuneCountInString(m.StatusReason)
		}
		lines := max(1, (estRunes+charsPerLine-1)/charsPerLine)
		return uiPt(14) + core.Points(lines)*pt(uiPt(20))
	}
	h := baseH
	if m.ReplyTo != nil {
		h += pt(uiPt(26))
	}
	if m.Forward != nil {
		h += pt(uiPt(forwardRowHeight))
	}
	if len(m.Gallery) > 0 {
		h += galleryHeight(m.Gallery, galleryLayoutMetrics(l.imageScale, l.textScale, avail))
	} else if isImageMessage(m) || isVideoMessage(m) {
		_, imgH := inlineImageBoxSizeScaled(m.MediaWidth, m.MediaHeight, m.IsSticker, l.imageScale, avail)
		h += imgH + uiPt(8)
	} else if isAudioFileMessage(m) {
		h += max(uiPt(104), pt(uiPt(104)))
	} else if isAttachmentMessage(m) {
		h += max(uiPt(64), pt(uiPt(64)))
	} else if isPollMessage(m) {
		h += pollCardHeight(m.Poll, width, l.textScale)
	} else if isLocationMessage(m) {
		h += max(uiPt(64), pt(uiPt(64)))
		if m.Location.ThumbMXC != "" {
			_, thumbH := inlineImageBoxSizeScaled(m.Location.ThumbWidth, m.Location.ThumbHeight, false, l.imageScale, avail)
			h += thumbH + uiPt(6)
		}
	}
	if n := m.ServerNotice; n != nil && !m.IsRedacted {
		hasLimit, hasContact := n.Type == state.ServerNoticeUsageLimitReached, isSafeExternalURL(n.AdminContact)
		if hasLimit || hasContact {
			h += uiPt(10)
		}
		if hasLimit {
			h += pt(uiPt(34))
		}
		if hasContact {
			h += pt(uiPt(34))
		}
	}
	if showMessageBodyText(m) {
		h += cautionsHeight(m, l.textScale)
	}
	if showMessageBodyText(m) && (m.Body != "" || m.DecryptionError != "" || m.UnsupportedType != "" || m.Unrenderable) {
		charsPerLine := max(1, int(max(uiPt(core.Points(180)), width-uiPt(96))/pt(uiPt(7.5))))
		// Count each paragraph's wrapped lines in place: this runs for every
		// unmeasured row on every timeline update, so it must not allocate.
		lines := 0
		body := m.Body
		if m.Unrenderable {
			// One line of placeholder, whatever the body says.
			body = ""
		}
		for {
			para, rest, more := strings.Cut(body, "\n")
			lines += max(1, (estimatedTextColumns(para)+charsPerLine-1)/charsPerLine)
			if !more {
				break
			}
			body = rest
		}
		h += core.Points(max(1, lines)) * pt(uiPt(21))
	}
	if canRerequestKey(m) {
		h += uiPt(28)
	}
	if linkPreviewOf(m) != nil {
		h += previewRowHeight(l.textScale)
	}
	if len(m.Reactions) > 0 {
		h += reactionHeight(l.textScale) + uiPt(6)
	}
	if r.Thread != nil {
		h += pt(uiPt(threadSummaryRowHeight))
	}
	return max(h, minH)
}

// estimatedTextColumns approximates visual column width without allocating,
// counting wide CJK, fullwidth, and emoji runes as 2 narrow columns.
func estimatedTextColumns(s string) int {
	cols := 0
	for _, r := range s {
		if isWideEstimateRune(r) {
			cols += 2
		} else {
			cols++
		}
	}
	return cols
}

func isWideEstimateRune(r rune) bool {
	return (r >= 0x1100 && r <= 0x115F) || // Hangul Jamo
		(r >= 0x2E80 && r <= 0xA4CF) || // CJK Radicals..Yi
		(r >= 0xAC00 && r <= 0xD7A3) || // Hangul Syllables
		(r >= 0xF900 && r <= 0xFAFF) || // CJK Compatibility Ideographs
		(r >= 0xFE10 && r <= 0xFE6F) || // Vertical / Small forms
		(r >= 0xFF00 && r <= 0xFF60) || // Fullwidth ASCII / punctuation
		(r >= 0xFFE0 && r <= 0xFFE6) || // Fullwidth symbols
		(r >= 0x1F000 && r <= 0x1FAFF) || // Emoji
		(r >= 0x20000 && r <= 0x3FFFD) // CJK Extensions B..I
}

func (l *chatLayout) padBottom() core.Points {
	if l.model != nil && l.model.Source.HasEndFooter {
		return uiPt(chatPadTop)
	}
	return uiPt(chatPadBottom)
}

// SetModel installs a newly compiled timeline model and rebuilds the O(N)
// Fenwick tree of row heights.
func (l *chatLayout) SetModel(m *chatTimelineModel, invalidateWindow bool) {
	oldCount := l.model.Len()
	l.model = m
	if invalidateWindow || m.Len() != oldCount {
		l.winFirst, l.winLast = -1, -1
	}
	l.rebuildTree()
}

// SetViewport records viewport dimensions. When width changes beyond
// chatWidthResetDelta, only unmounted rows lose their measured heights so
// mounted rows whose frames did not change never fall back to estimates.
func (l *chatLayout) SetViewport(w, h core.Points) (widthChanged, sizeChanged bool) {
	widthChanged = l.viewportW > 0 && math.Abs(float64(w-l.viewportW)) > float64(uiPt(chatWidthResetDelta))
	sizeChanged = widthChanged || math.Abs(float64(h-l.viewportH)) >= float64(chatHeightEpsilon)
	l.viewportW, l.viewportH = w, h
	if widthChanged {
		l.dropUnmountedHeights()
	}
	if sizeChanged && l.model.Len() > 0 {
		l.rebuildTree()
	}
	return widthChanged, sizeChanged
}

// InvalidateUnmountedHeights drops cached measured heights for rows outside
// the mounted window (used after live locale changes) and rebuilds offsets.
func (l *chatLayout) InvalidateUnmountedHeights() {
	l.dropUnmountedHeights()
	l.rebuildTree()
}

func (l *chatLayout) dropUnmountedHeights() {
	if l.model == nil {
		clear(l.heights)
		return
	}
	for k := range l.heights {
		if i, ok := l.model.KeyToRow[k]; !ok || i < l.winFirst || i > l.winLast {
			delete(l.heights, k)
		}
	}
}

func (l *chatLayout) rebuildTree() {
	n := l.model.Len()
	if n == 0 {
		l.rowH = l.rowH[:0]
		l.bit = l.bit[:0]
		l.totalH = 0
		return
	}
	if cap(l.rowH) < n {
		l.rowH = make([]core.Points, n)
	} else {
		l.rowH = l.rowH[:n]
	}
	if cap(l.bit) < n+1 {
		l.bit = make([]float64, n+1)
	} else {
		l.bit = l.bit[:n+1]
	}
	l.bit[0] = 0
	var total float64
	for i, row := range l.model.Rows {
		if prevCompact, ok := l.rowCompact[row.Key]; ok && prevCompact != row.Compact {
			delete(l.heights, row.Key)
		}
		l.rowCompact[row.Key] = row.Compact

		h := l.heights[row.Key]
		if h <= 0 {
			h = l.estimateChatRowHeight(row)
			if l.reservesPeekedPreview(row) {
				h += previewRowHeight(l.textScale)
			}
		}
		l.rowH[i] = h
		l.bit[i+1] = float64(h)
		total += float64(h)
	}
	// Linear-time O(N) Fenwick tree construction.
	for i := 1; i <= n; i++ {
		if parent := i + (i & -i); parent <= n {
			l.bit[parent] += l.bit[i]
		}
	}
	l.totalH = uiPt(chatPadTop) + core.Points(total) + l.padBottom()
}

// reservesPeekedPreview reports whether row will show a cached homeserver
// preview, by the same rules the card itself follows.
func (l *chatLayout) reservesPeekedPreview(row chatRow) bool {
	if l.peekLinkPreview == nil || !l.model.Source.URLPreviews || row.Kind != chatRowMessage {
		return false
	}
	u := previewURLOf(row.Msg)
	return u != "" && l.peekLinkPreview(u)
}

// MeasureRow records a row's laid-out height and updates prefix offsets in O(log N).
func (l *chatLayout) MeasureRow(key string, h core.Points) (idx int, prevH core.Points, changed bool) {
	if l.model == nil || key == "" || h <= 0 {
		return -1, 0, false
	}
	idx = l.model.IndexByKey(key)
	if idx < 0 || idx >= len(l.rowH) {
		return -1, 0, false
	}
	prevH = l.rowH[idx]
	l.heights[key] = h
	if math.Abs(float64(h-prevH)) < float64(chatHeightEpsilon) {
		return idx, prevH, false
	}
	l.rowH[idx] = h
	delta := float64(h) - float64(prevH)
	n := len(l.rowH)
	for k := idx + 1; k <= n; k += k & -k {
		l.bit[k] += delta
	}
	l.totalH = uiPt(chatPadTop) + core.Points(l.prefixSum(n)) + l.padBottom()
	return idx, prevH, true
}

func (l *chatLayout) prefixSum(count int) float64 {
	var sum float64
	for k := count; k > 0; k -= k & -k {
		sum += l.bit[k]
	}
	return sum
}

// OffsetAt returns row i's Y origin in scroll content coordinates in O(log N).
func (l *chatLayout) OffsetAt(i int) core.Points {
	if i <= 0 || len(l.rowH) == 0 {
		return uiPt(chatPadTop)
	}
	if i > len(l.rowH) {
		i = len(l.rowH)
	}
	return uiPt(chatPadTop) + core.Points(l.prefixSum(i))
}

// RowHeight returns row i's current (measured or estimated) height in O(1).
func (l *chatLayout) RowHeight(i int) core.Points {
	if i < 0 || i >= len(l.rowH) {
		return 0
	}
	return l.rowH[i]
}

// TotalHeight returns the total scroll content height.
func (l *chatLayout) TotalHeight() core.Points {
	return l.totalH
}

// MaxScrollY returns the maximum valid vertical scroll offset.
func (l *chatLayout) MaxScrollY() core.Points {
	return max(core.Points(0), l.totalH-l.viewportH)
}

// ClampY clamps y to [0, MaxScrollY()].
func (l *chatLayout) ClampY(y core.Points) core.Points {
	return max(core.Points(0), min(y, l.MaxScrollY()))
}

// IndexAtY returns the first row whose bottom edge lies strictly below y, in O(log N).
func (l *chatLayout) IndexAtY(y core.Points) int {
	n := len(l.rowH)
	if n == 0 {
		return -1
	}
	if y <= uiPt(chatPadTop) {
		return 0
	}
	pos := 0
	step := 1
	for step<<1 <= n {
		step <<= 1
	}
	var acc float64
	for ; step > 0; step >>= 1 {
		if next := pos + step; next <= n && uiPt(chatPadTop)+core.Points(acc+l.bit[next]) <= y {
			acc += l.bit[next]
			pos = next
		}
	}
	if pos >= n {
		return n - 1
	}
	return pos
}

// TopAnchor snapshots the first fully-visible row (or top row) and its
// viewport-relative Y so prepends, resizes, and measurements preserve it.
func (l *chatLayout) TopAnchor(scrollY core.Points) (key string, screenY core.Points, ok bool) {
	n := l.model.Len()
	if n == 0 || l.viewportH <= 0 {
		return "", 0, false
	}
	idx := l.IndexAtY(scrollY)
	if idx < 0 || idx >= n {
		return "", 0, false
	}
	off := l.OffsetAt(idx)
	if off < scrollY && idx+1 < n {
		idx++
		off = l.OffsetAt(idx)
	}
	return l.model.Rows[idx].Key, off - scrollY, true
}

// TopPosition returns the top-visible row index, its real persistable Matrix
// EventID (empty for pending/unpersistable rows), and sub-row pixel offset.
func (l *chatLayout) TopPosition(scrollY core.Points) (index int, eventID id.EventID, offset core.Points, ok bool) {
	n := l.model.Len()
	if n == 0 || len(l.rowH) != n {
		return 0, "", 0, false
	}
	idx := l.IndexAtY(scrollY)
	if idx < 0 || idx >= n {
		return 0, "", 0, false
	}
	row := l.model.Rows[idx]
	return idx, row.AnchorEventID, scrollY - l.OffsetAt(idx), true
}

// ViewableRange returns the inclusive range of rows at least 30% inside the viewport.
func (l *chatLayout) ViewableRange(scrollY core.Points) (first, last int, ok bool) {
	n := l.model.Len()
	if n == 0 || l.viewportH <= 0 {
		return -1, -1, false
	}
	vpStart, vpEnd := scrollY, scrollY+l.viewportH
	startIdx := l.IndexAtY(vpStart)
	if startIdx < 0 {
		return -1, -1, false
	}
	first, last = -1, -1
	top := l.OffsetAt(startIdx)
	for i := startIdx; i < n; i++ {
		h := l.rowH[i]
		if top >= vpEnd {
			break
		}
		if h > 0 && (min(top+h, vpEnd)-max(top, vpStart))/h >= 0.30 {
			if first < 0 {
				first = i
			}
			last = i
		}
		top += h
	}
	return first, last, first >= 0
}

// ViewportMeasured reports whether every row overlapping [scrollY, scrollY+viewportH]
// has a measured height in l.heights.
func (l *chatLayout) ViewportMeasured(scrollY core.Points) bool {
	n := l.model.Len()
	if n == 0 || l.viewportH <= 0 {
		return false
	}
	first := l.IndexAtY(scrollY)
	last := l.IndexAtY(scrollY + l.viewportH)
	if first < 0 || last < first {
		return false
	}
	for i := first; i <= last && i < n; i++ {
		if _, ok := l.heights[l.model.Rows[i].Key]; !ok {
			return false
		}
	}
	return true
}

// windowRange resolves the mounted row bounds and spacer heights with
// 1.5/0.5-screen hysteresis without allocating group boxes.
func (l *chatLayout) windowRange(scrollY core.Points) (first, last int, topSpacer, bottomSpacer core.Points) {
	n := l.model.Len()
	if n == 0 {
		l.winFirst, l.winLast = -1, -1
		clear(l.rowGroup)
		return -1, -1, 0, 0
	}
	vpH := l.viewportH
	if vpH <= 0 {
		vpH = uiPt(600)
	}
	first, last = l.winFirst, l.winLast
	refill := vpH * chatRefillScreens
	valid := first >= 0 && last >= first && last < n &&
		(first == 0 || scrollY-l.OffsetAt(first) >= refill) &&
		(last == n-1 || (l.OffsetAt(last)+l.rowH[last])-(scrollY+vpH) >= refill)
	if !valid {
		overscan := vpH * chatOverscanScreens
		first = l.IndexAtY(max(core.Points(0), scrollY-overscan))
		last = min(n-1, l.IndexAtY(scrollY+vpH+overscan))
		if first < 0 {
			l.winFirst, l.winLast = -1, -1
			clear(l.rowGroup)
			return -1, -1, 0, 0
		}
		l.winFirst, l.winLast = first, last
	}

	topSpacer = max(core.Points(0), l.OffsetAt(first)-uiPt(chatPadTop))
	bottomSpacer = max(core.Points(0), l.totalH-(l.OffsetAt(last)+l.rowH[last]))
	return first, last, topSpacer, bottomSpacer
}

// ComputeWindow resolves the mounted row range with 1.5/0.5-screen hysteresis
// and groups mounted rows into message-group boxes with stable keys.
func (l *chatLayout) ComputeWindow(scrollY core.Points) chatWindow {
	first, last, topSpacer, bottomSpacer := l.windowRange(scrollY)
	if first < 0 {
		return chatWindow{First: -1, Last: -1}
	}
	groups := l.groupMountedRows(first, last)
	return chatWindow{
		TopSpacer:    topSpacer,
		BottomSpacer: bottomSpacer,
		First:        first,
		Last:         last,
		Groups:       groups,
	}
}

// groupMountedRows splits rows [first..last] into message-group boxes using the
// model's precomputed GroupHead indices, retaining each group's existing box
// key whenever an already-mounted row stays in it so AnchorContent never sees
// rows remounted during a prepend.
func (l *chatLayout) groupMountedRows(first, last int) []chatWindowGroup {
	m := l.model
	var groups []chatWindowGroup
	for i := first; i <= last; i++ {
		row := m.Rows[i]
		if gn := len(groups); gn > 0 && row.Kind == chatRowMessage && groups[gn-1].HeadIdx == row.GroupHead {
			groups[gn-1].RowIndices = append(groups[gn-1].RowIndices, i)
			continue
		}
		groups = append(groups, chatWindowGroup{
			HeadIdx:    row.GroupHead,
			RowIndices: []int{i},
		})
	}

	prev := l.rowGroup
	next := make(map[string]string, last-first+1)
	taken := make(map[string]bool, len(groups))
	for gi := range groups {
		g := &groups[gi]
		candidates := make([]string, 0, len(g.RowIndices)+2)
		for _, idx := range g.RowIndices {
			if k, ok := prev[m.Rows[idx].Key]; ok {
				candidates = append(candidates, k)
				break
			}
		}
		if g.HeadIdx >= 0 {
			candidates = append(candidates, m.Rows[g.HeadIdx].Key)
		}
		for _, idx := range g.RowIndices {
			candidates = append(candidates, m.Rows[idx].Key)
		}
		for _, k := range candidates {
			if k != "" && !taken[k] {
				g.Key = k
				break
			}
		}
		taken[g.Key] = true
		for _, idx := range g.RowIndices {
			next[m.Rows[idx].Key] = g.Key
		}
	}
	l.rowGroup = next
	return groups
}
