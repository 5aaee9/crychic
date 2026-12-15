// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// storageUsageStatus is how far the media cache breakdown got.
type storageUsageStatus uint8

const (
	storageCalculating storageUsageStatus = iota
	storageUnavailable
	storageReady
)

// storageUsage is the media cache breakdown the Storage page shows.
type storageUsage struct {
	status storageUsageStatus
	usage  matrix.MediaCacheUsage
	// allAccountsBytes is the cache size of every account together, set
	// when more than one is signed in.
	allAccountsBytes int64
	accountCount     int
}

// historyStorageUsage is the message history breakdown the Storage page shows.
type historyStorageUsage struct {
	status           storageUsageStatus
	usage            matrix.HistoryCacheUsage
	allAccountsBytes int64
	accountCount     int
}

// storageState holds the Storage page's breakdowns and clears in progress.
type storageState struct {
	usage *core.Signal[storageUsage]
	// clearing names what is being cleared: storageClearAll, a kind's key
	// or a room ID. One clear runs at a time.
	clearing *core.Signal[string]
	// A refresh asked for while one loads marks that load stale, and it
	// loads again instead of showing what it read.
	loading, stale bool

	history               *core.Signal[historyStorageUsage]
	clearingHistory       *core.Signal[string]
	loadingHistory        bool
	staleHistory          bool
	lastHistoryRefreshRev uint64
}

const storageClearAll = "all"

func newStorageState(cx *core.Scope) *storageState {
	return &storageState{
		usage:           core.NewSignalFunc(cx, storageUsage{}, nil),
		clearing:        core.NewSignal(cx, ""),
		history:         core.NewSignalFunc(cx, historyStorageUsage{}, nil),
		clearingHistory: core.NewSignal(cx, ""),
	}
}

// storageKind is one kind of cached media on the Storage page, with the
// color that marks it in the usage bar and on its row.
type storageKind struct {
	kind  matrix.CachedMediaKind
	key   string
	label func(*core.Scope) string
	color func(theme.Roles) core.Color
}

var storageKinds = []storageKind{
	{matrix.CachedPhotos, "kind-photos", locales.SettingsStorageKindPhotos, func(p theme.Roles) core.Color { return p.Identity[0] }},
	{matrix.CachedVideos, "kind-videos", locales.SettingsStorageKindVideos, func(p theme.Roles) core.Color { return p.Identity[7] }},
	{matrix.CachedAudio, "kind-audio", locales.SettingsStorageKindAudio, func(p theme.Roles) core.Color { return p.Identity[4] }},
	{matrix.CachedFiles, "kind-files", locales.SettingsStorageKindFiles, func(p theme.Roles) core.Color { return p.Identity[3] }},
	{matrix.CachedStickers, "kind-stickers", locales.SettingsStorageKindStickers, func(p theme.Roles) core.Color { return p.Identity[9] }},
	{matrix.CachedAvatars, "kind-avatars", locales.SettingsStorageKindAvatars, func(p theme.Roles) core.Color { return p.Identity[2] }},
	{matrix.CachedOther, "kind-other", locales.SettingsStorageKindOther, func(p theme.Roles) core.Color { return p.TextSubtle }},
}

// resetStorageUsage forgets the breakdowns as Settings opens, so old sizes
// never show, and reloads them when the Storage page is up.
func (s *settingsState) resetStorageUsage() {
	s.storage.usage.Set(storageUsage{})
	s.storage.history.Set(historyStorageUsage{})
	if s.activeSection() == "storage" {
		s.refreshStats()
		s.refreshHistoryStats()
	}
}

// refreshHistoryStats reloads the message history breakdown in the background.
func (s *settingsState) refreshHistoryStats() {
	st := s.storage
	svc := s.app.matrix
	if svc == nil {
		st.history.Set(historyStorageUsage{status: storageUnavailable})
		return
	}
	if st.loadingHistory {
		st.staleHistory = true
		return
	}
	st.loadingHistory = true
	mgr := s.app.accounts
	go func() {
		ctx := context.Background()
		next := historyStorageUsage{status: storageUnavailable}
		if usage, err := svc.HistoryCacheUsage(ctx); err == nil {
			next = historyStorageUsage{status: storageReady, usage: usage, accountCount: 1}
			if mgr != nil {
				if n := mgr.AccountCount(); n > 1 {
					next.accountCount = n
					next.allAccountsBytes = usage.Total.Bytes
					if total, err := mgr.TotalHistoryStats(ctx); err == nil {
						next.allAccountsBytes = total.Bytes
					}
				}
			}
		}
		s.cx.Post(func() {
			st.loadingHistory = false
			if st.staleHistory {
				st.staleHistory = false
				s.refreshHistoryStats()
				return
			}
			st.history.Set(next)
		})
	}()
}

// clearHistory runs one history clear in the background, then reloads the
// history breakdown and announces what was freed.
func (s *settingsState) clearHistory(key string, clear func(context.Context, *matrix.Service) (int64, error)) {
	st := s.storage
	svc := s.app.matrix
	if svc == nil || st.clearingHistory.GetUntracked() != "" {
		return
	}
	st.clearingHistory.Set(key)
	go func() {
		freed, err := clear(context.Background(), svc)
		s.cx.Post(func() {
			st.clearingHistory.Set("")
			s.refreshHistoryStats()
			switch {
			case err != nil:
				s.app.showToast(locales.SettingsStorageHistoryClearFailed(s.cx))
			case key == storageClearAll:
				s.app.showToast(locales.SettingsStorageHistoryCleared(s.cx))
			default:
				s.app.showToast(locales.SettingsStorageFreed(s.cx, storageSize(freed)))
			}
		})
	}()
}

// refreshStats reloads the media cache breakdown in the background. The
// sizes on screen stay until the new ones arrive.
func (s *settingsState) refreshStats() {
	st := s.storage
	svc := s.app.matrix
	if svc == nil {
		st.usage.Set(storageUsage{status: storageUnavailable})
		return
	}
	if st.loading {
		st.stale = true
		return
	}
	st.loading = true
	mgr := s.app.accounts
	go func() {
		ctx := context.Background()
		next := storageUsage{status: storageUnavailable}
		if usage, err := svc.MediaCacheUsage(ctx); err == nil {
			next = storageUsage{status: storageReady, usage: usage, accountCount: 1}
			if mgr != nil {
				if n := mgr.AccountCount(); n > 1 {
					next.accountCount = n
					next.allAccountsBytes = usage.Total.Bytes
					if total, err := mgr.TotalMediaCacheStats(ctx); err == nil {
						next.allAccountsBytes = total.MediaBytes
					}
				}
			}
		}
		s.cx.Post(func() {
			st.loading = false
			if st.stale {
				st.stale = false
				s.refreshStats()
				return
			}
			st.usage.Set(next)
		})
	}()
}

// clearStorage runs one clear in the background, then reloads the
// breakdown and says how much it freed.
func (s *settingsState) clearStorage(key string, clear func(context.Context, *matrix.Service) (int64, error)) {
	st := s.storage
	svc := s.app.matrix
	if svc == nil || st.clearing.GetUntracked() != "" {
		return
	}
	st.clearing.Set(key)
	go func() {
		freed, err := clear(context.Background(), svc)
		s.cx.Post(func() {
			st.clearing.Set("")
			s.refreshStats()
			switch {
			case err != nil:
				s.app.showToast(locales.SettingsStorageClearFailed(s.cx))
			case key == storageClearAll:
				s.app.showToast(locales.SettingsStorageCacheCleared(s.cx))
			default:
				s.app.showToast(locales.SettingsStorageFreed(s.cx, storageSize(freed)))
			}
		})
	}()
}

// storageSize formats a byte count, as 0 B for nothing.
func storageSize(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	return formatByteSize(n)
}

// storageUsageLine is a row's subtitle: its size and item count, or how
// far the breakdown got while there is none.
func (s *settingsState) storageUsageLine(cx *core.Scope, u matrix.MediaUsage) string {
	switch s.storage.usage.Get().status {
	case storageCalculating:
		return locales.CommonCalculating(cx)
	case storageUnavailable:
		return locales.CommonUnavailable(cx)
	}
	if u.Count == 0 {
		return locales.SettingsStorageNoItems(cx)
	}
	return locales.SettingsStorageUsage(cx, storageSize(u.Bytes), u.Count)
}

// mediaCacheLimits are the stops of the cache limit slider, in MB. Each
// limit doubles the last, so the slider moves evenly across them.
var mediaCacheLimits = []int{256, 512, 1024, 2048, 4096, 8192, config.MediaCacheUnlimited}

// mediaCacheLimitSettle is how long the cache limit slider rests before its
// limit applies, so dragging past a low stop evicts nothing.
const mediaCacheLimitSettle = 500 * time.Millisecond

// mediaCacheLimitStop is the slider stop for mb, the highest stop not
// above it when mb is no stop.
func mediaCacheLimitStop(mb int) int {
	if mb == config.MediaCacheUnlimited {
		return len(mediaCacheLimits) - 1
	}
	i := 0
	for i+2 < len(mediaCacheLimits) && mediaCacheLimits[i+1] <= mb {
		i++
	}
	return i
}

// cacheLimitRow sets the media cache limit with a slider.
func (s *settingsState) cacheLimitRow(cx *core.Scope) core.Node {
	a := s.app
	title := func() string { return locales.SettingsStorageCacheLimit(cx) }
	pending := a.mediaCacheMB.GetUntracked()
	shown := core.NewSignal(cx, pending)
	commit := func() bool {
		if pending == a.mediaCacheMB.GetUntracked() {
			return false
		}
		a.setMediaCacheMB(pending)
		return true
	}
	// Leaving the page mid-drag still keeps the last stop.
	cx.Cleanup(func() { commit() })
	stopTimer := func() bool { return false }
	label := func(v float64) string { return s.formatCacheLimit(mediaCacheLimits[int(math.Round(v))]) }
	return a.settingsAnchor(cx, title, core.View{
		Style: core.Style{Padding: edgesXY(14, 8)},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				core.Text{ContentFunc: title, StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.roles().Text}
				}},
				core.Text{
					ContentFunc: func() string { return s.formatCacheLimit(shown.Get()) },
					StyleFunc: func() core.Style {
						return core.Style{TextAlign: core.TextAlignRight, FontSize: 13.5, FontVariant: core.FontTabularNums, Color: a.roles().TextSecondary}
					},
				},
			}},
			nsui.Slider{
				TestID:    "storage-cache-limit",
				Min:       0,
				Max:       float64(len(mediaCacheLimits) - 1),
				Step:      1,
				LabelFunc: title,
				ValueText: label,
				Value:     func() float64 { return float64(mediaCacheLimitStop(shown.Get())) },
				OnChange: func(v float64) {
					mb := mediaCacheLimits[int(math.Round(v))]
					if mb == pending {
						return
					}
					pending = mb
					shown.Set(mb)
					stopTimer()
					stopTimer = cx.AfterFunc(mediaCacheLimitSettle, func() {
						if commit() {
							// A lower limit evicts in the background.
							s.refreshStats()
							s.cx.AfterFunc(time.Second, s.refreshStats)
						}
					})
				},
			},
		},
	}, true)
}

var mediaCacheMaxAges = []int{7, 30, 90, 365, config.MediaCacheAgeUnlimited}

func formatCacheRetention(cx *core.Scope, days int) string {
	if days == config.MediaCacheAgeUnlimited {
		return locales.SettingsStorageRetentionForever(cx)
	}
	return locales.SettingsStorageRetentionDays(cx, days)
}

func (s *settingsState) cacheRetentionRow(cx *core.Scope) core.Node {
	a := s.app
	items := make([]core.Node, 0, len(mediaCacheMaxAges))
	for _, days := range mediaCacheMaxAges {
		d := days
		items = append(items, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return formatCacheRetention(cx, d) },
			func() bool { return a.mediaCacheMaxAgeDays.Get() == d },
			func() {
				if a.mediaCacheMaxAgeDays.GetUntracked() == d {
					return
				}
				a.setMediaCacheMaxAgeDays(d)
				// A shorter retention evicts in the background.
				s.refreshStats()
				s.cx.AfterFunc(time.Second, s.refreshStats)
			},
		))
	}
	return a.adwComboRowFunc(
		cx,
		func() string { return locales.SettingsStorageCacheRetention(cx) },
		func() string { return formatCacheRetention(cx, a.mediaCacheMaxAgeDays.Get()) },
		nil,
		"storage-cache-retention",
		items...,
	)
}

func (s *settingsState) storagePage(cx *core.Scope) core.Node {
	cx.Untrack(func() {
		s.refreshStats()
		s.refreshHistoryStats()
	})
	cx.Effect(func() {
		rev := s.app.historyStatsRev.Get()
		if rev != s.storage.lastHistoryRefreshRev {
			s.storage.lastHistoryRefreshRev = rev
			cx.Untrack(s.refreshHistoryStats)
		}
	})
	kindRows := make([]core.Node, 0, len(storageKinds))
	for _, k := range storageKinds {
		kindRows = append(kindRows, s.storageKindRow(cx, k))
	}

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsStorageGroupCache(cx) }, nil,
				s.storageOverviewRow(cx),
				s.cacheLimitRow(cx),
				s.cacheRetentionRow(cx),
				s.app.adwSwitchRowFunc(cx, func() string { return locales.SettingsStorageKeepSentMedia(cx) }, nil,
					s.app.keepSentMedia.Get, nil, s.app.setKeepSentMedia),
			),
			s.app.adwPreferencesGroupFunc(cx, nil, nil, kindRows...),
			s.app.adwPreferencesGroupFunc(cx, nil, nil,
				withTestID(s.app.adwActionRowFunc(
					cx,
					func() string { return locales.SettingsStorageChats(cx) },
					func() string {
						usage := s.storage.usage.Get()
						switch {
						case usage.status != storageReady:
							return s.storageUsageLine(cx, matrix.MediaUsage{})
						case len(usage.usage.Rooms) == 0:
							return locales.SettingsStorageNoItems(cx)
						}
						return locales.SettingsStorageChatCount(cx, len(usage.usage.Rooms))
					},
					s.app.adwChevronIcon(),
					func() { s.pushSubpage("storage-chats") },
				), "storage-chats-row"),
			),
			s.historyStorageGroup(cx),
			s.translationCacheGroup(cx),
			s.app.proxySettingsForm(cx, nil, true),
		},
	}
}

// storageOverviewRow shows the account's media cache against its limit,
// as one bar split by kind, with a button that clears all of it.
func (s *settingsState) storageOverviewRow(cx *core.Scope) core.Node {
	st := s.storage
	title := func() string { return locales.SettingsStorageCachedMedia(cx) }
	summary := func() string {
		usage := st.usage.Get()
		if usage.status != storageReady {
			return s.storageUsageLine(cx, matrix.MediaUsage{})
		}
		size := storageSize(usage.usage.Total.Bytes)
		mb := s.app.mediaCacheMB.Get()
		if mb == config.MediaCacheUnlimited {
			if usage.accountCount > 1 {
				return locales.SettingsStorageUsedAllAccounts(cx, size, storageSize(usage.allAccountsBytes))
			}
			return locales.SettingsStorageUsed(cx, size)
		}
		limit := s.formatCacheLimit(mb)
		if usage.accountCount > 1 {
			return locales.SettingsStorageOfLimitAllAccounts(cx, size, limit, storageSize(usage.allAccountsBytes))
		}
		return locales.SettingsStorageOfLimit(cx, size, limit)
	}
	clearAll := s.app.adwCompactButtonBusy(cx,
		func() string { return locales.SettingsStorageClearAll(cx) },
		adwButtonDestructive,
		func() bool {
			usage := st.usage.Get()
			busy := st.clearing.Get()
			return busy != "" && busy != storageClearAll ||
				usage.status == storageReady && usage.usage.Total.Count == 0
		},
		func() bool { return st.clearing.Get() == storageClearAll },
		func() {
			s.clearStorage(storageClearAll, func(ctx context.Context, svc *matrix.Service) (int64, error) {
				return 0, svc.ClearMediaCache(ctx)
			})
		},
	)
	return s.app.settingsAnchor(cx, title, core.View{
		LabelFunc: title,
		Style:     core.Style{Padding: core.Edges{Left: 14, Top: 10, Right: 14, Bottom: 14}, Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(32), Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.Text{
								ContentFunc: title,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: s.app.roles().Text}
								},
							},
							core.Text{
								TestID:      "storage-summary",
								ContentFunc: summary,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, Color: s.app.roles().TextMuted}
								},
							},
						},
					},
					withTestID(clearAll, "storage-clear-all"),
				},
			},
			s.storageUsageBar(),
		},
	}, true)
}

// storageUsageBar draws the cache as parts of its limit, one segment per
// kind in that kind's color, over a track for the room left.
func (s *settingsState) storageUsageBar() core.Node {
	usage := func() (matrix.MediaCacheUsage, int64) {
		u := s.storage.usage.Get()
		scale := config.MediaCacheBytes(s.app.mediaCacheMB.Get())
		if u.status != storageReady {
			return matrix.MediaCacheUsage{}, scale
		}
		// Eviction lags a lowered limit; the bar then fills to the total, as
		// it always does without a limit.
		return u.usage, max(scale, u.usage.Total.Bytes)
	}
	grow := func(bytes, scale int64) float32 {
		if scale <= 0 || bytes <= 0 {
			return 0
		}
		return float32(float64(bytes) / float64(scale) * 1000)
	}
	transition := core.Transition{Duration: 240 * time.Millisecond, Easing: snappyCurve, Properties: core.TransitionLayout}
	segments := make([]core.Node, 0, len(storageKinds)+1)
	for _, k := range storageKinds {
		segments = append(segments, core.View{
			StyleFunc: func() core.Style {
				u, scale := usage()
				bytes := u.Kinds[k.kind].Bytes
				st := core.Style{
					FlexGrow:   grow(bytes, scale),
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(3),
					Background: k.color(s.app.roles()),
					Transition: transition,
				}
				if bytes <= 0 {
					st.Display = core.DisplayNone
				}
				return st
			},
		})
	}
	// The room left grows with the segments, so they keep their scale.
	segments = append(segments, core.View{
		StyleFunc: func() core.Style {
			u, scale := usage()
			return core.Style{FlexGrow: grow(scale-u.Total.Bytes, scale), FlexBasis: core.Pt(0), Transition: transition}
		},
	})
	return core.View{
		TestID: "storage-usage-bar",
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				Height:       core.Pt(6),
				Gap:          2,
				CornerRadius: 3,
				Overflow:     core.Hidden,
				Background:   s.app.roles().Fill,
			}
		},
		Children: segments,
	}
}

// storageKindRow shows one kind's color, size and item count, with a
// button that clears it.
func (s *settingsState) storageKindRow(cx *core.Scope, k storageKind) core.Node {
	st := s.storage
	title := func() string { return k.label(cx) }
	used := func() matrix.MediaUsage {
		u := st.usage.Get()
		if u.status != storageReady {
			return matrix.MediaUsage{}
		}
		return u.usage.Kinds[k.kind]
	}
	dot := core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Width:        core.Pt(10),
				Height:       core.Pt(10),
				CornerRadius: 5,
				FlexShrink:   core.NoShrink,
				Background:   k.color(s.app.roles()),
			}
		},
	}
	clear := s.storageClearButton(cx,
		func() string { return locales.SettingsStorageClearItem(cx, k.label(cx)) },
		func() string { return k.key },
		func() bool { return used().Count == 0 },
		func() {
			s.clearStorage(k.key, func(ctx context.Context, svc *matrix.Service) (int64, error) {
				return svc.ClearCachedMediaKind(ctx, k.kind)
			})
		},
	)
	return s.app.adwActionRowWithPrefixFunc(cx, dot, title,
		func() string { return s.storageUsageLine(cx, used()) },
		withTestID(clear, "storage-clear-"+k.key),
		nil,
	)
}

// storageClearButton is a row's trash button. While the clear named by
// key runs, a spinner takes its place; it is off while the breakdown is
// not ready, another clear runs, or empty says there is nothing to clear.
func (s *settingsState) storageClearButton(cx *core.Scope, tip, key func() string, empty func() bool, onPress func()) core.Node {
	st := s.storage
	return core.Show{
		When: func() bool { return st.clearing.Get() == key() },
		Then: func(cx *core.Scope) core.Node {
			return adwRowTrailingIcon(nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return s.app.roles().Accent }})
		},
		Else: func(cx *core.Scope) core.Node {
			btn := s.app.adwIconButtonFunc(cx, lucide.Trash, tip, nil, onPress)
			btn.Disabled = func() bool {
				return st.usage.Get().status != storageReady || st.clearing.Get() != "" || empty()
			}
			return btn
		},
	}
}

func (s *settingsState) showStorageChats() bool {
	return s.activeSection() == "storage" && s.currentSubpage() == "storage-chats"
}

// storageRoom is a room with cached media as the chats page shows it.
type storageRoom struct {
	usage matrix.RoomMediaUsage
	name  string
	abbr  string
	mxc   id.ContentURIString
	color int
}

func (s *settingsState) storageRooms() []storageRoom {
	_ = s.app.rev.Get()
	usage := s.storage.usage.Get()
	if usage.status != storageReady {
		return nil
	}
	out := make([]storageRoom, 0, len(usage.usage.Rooms))
	s.app.store.WithRLock(func(store *state.Store) {
		for _, ru := range usage.usage.Rooms {
			r := storageRoom{usage: ru, name: string(ru.RoomID)}
			if room := store.TimelineRoomLocked(ru.RoomID); room != nil && room.Name != "" {
				r.name, r.abbr, r.mxc, r.color = room.Name, room.Abbr, room.AvatarMXC, room.ColorIndex
			}
			if r.abbr == "" {
				r.abbr, r.color = state.AbbrFor(r.name), state.ColorIndexFor(string(ru.RoomID))
			}
			out = append(out, r)
		}
	})
	return out
}

// storageChatsPage lists the chats whose messages hold cached media,
// largest first, each with a button that clears it.
func (s *settingsState) storageChatsPage(cx *core.Scope) core.Node {
	st := s.storage
	rooms := core.NewMemoFunc(cx, s.storageRooms, slices.Equal)
	roomAt := func(i int) storageRoom {
		list := rooms.Get()
		if i < 0 || i >= len(list) {
			return storageRoom{}
		}
		return list[i]
	}

	list := core.List{
		TestID:        "storage-chats-list",
		Style:         core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
		EstimatedSize: 57,
		Count:         func() int { return len(rooms.Get()) },
		Key: func(i int) any {
			if list := rooms.GetUntracked(); i < len(list) {
				return list[i].usage.RoomID
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			item := func() storageRoom { return roomAt(row.Index()) }
			clear := s.storageClearButton(cx,
				func() string { return locales.SettingsStorageClearItem(cx, item().name) },
				func() string { return string(item().usage.RoomID) },
				func() bool { return item().usage.Count == 0 },
				func() {
					roomID := item().usage.RoomID
					if roomID == "" {
						return
					}
					s.clearStorage(string(roomID), func(ctx context.Context, svc *matrix.Service) (int64, error) {
						return svc.ClearRoomCachedMedia(ctx, roomID)
					})
				},
			)
			return core.View{
				LabelFunc: func() string { return item().name },
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							st := core.Style{Height: core.Pt(1), Background: s.app.roles().Hairline}
							if row.Index() == 0 {
								st.Display = core.DisplayNone
							}
							return st
						},
					},
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							MinHeight:  core.Pt(56),
							Padding:    edgesXY(14, 10),
							Gap:        12,
						},
						Children: []core.Node{
							s.app.adwAvatar(cx,
								func() id.ContentURIString { return item().mxc },
								func() string { return item().abbr },
								func() int { return item().color },
								32, 999, 13),
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().name },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: s.app.roles().Text}
										},
									},
									core.Text{
										ContentFunc: func() string {
											u := item().usage.MediaUsage
											return locales.SettingsStorageUsage(cx, storageSize(u.Bytes), u.Count)
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, Color: s.app.roles().TextMuted}
										},
									},
								},
							},
							clear,
						},
					},
				},
			}
		},
	}

	return core.View{
		TestID: "storage-chats-page",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(rooms.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := s.app.roles()
							return core.Style{
								FlexShrink:   core.Shrink(1),
								MinHeight:    core.Pt(0),
								Background:   p.Card,
								CornerRadius: 12,
								BorderWidth:  1,
								BorderColor:  p.Border,
								Overflow:     core.Hidden,
							}
						},
						Children: []core.Node{list},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return st.usage.Get().status == storageCalculating },
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{Size: 22, LineWidth: 2.2, Tint: func() core.Color { return s.app.roles().TextSubtle }}
								},
								Else: func(cx *core.Scope) core.Node {
									return s.app.adwStatusPageFunc(cx, lucide.HardDrive, func() string {
										if st.usage.Get().status == storageUnavailable {
											return locales.CommonUnavailable(cx)
										}
										return locales.SettingsStorageNoChats(cx)
									}, nil)
								},
							},
						},
					}
				},
			},
		},
	}
}

var historyMaxAges = []int{30, 90, 180, 365, config.HistoryAgeUnlimited}

func formatHistoryRetention(cx *core.Scope, days int) string {
	if days == config.HistoryAgeUnlimited {
		return locales.SettingsStorageRetentionForever(cx)
	}
	return locales.SettingsStorageRetentionDays(cx, days)
}

func (s *settingsState) historyUsageLine(cx *core.Scope, u matrix.HistoryUsage) string {
	switch s.storage.history.Get().status {
	case storageCalculating:
		return locales.CommonCalculating(cx)
	case storageUnavailable:
		return locales.CommonUnavailable(cx)
	}
	if u.Count == 0 {
		return locales.SettingsStorageNoMessages(cx)
	}
	return locales.SettingsStorageHistoryUsage(cx, storageSize(u.Bytes), u.Count)
}

func (s *settingsState) historyRetentionRow(cx *core.Scope) core.Node {
	a := s.app
	items := make([]core.Node, 0, len(historyMaxAges))
	for _, days := range historyMaxAges {
		d := days
		items = append(items, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return formatHistoryRetention(cx, d) },
			func() bool { return a.historyMaxAgeDays.Get() == d },
			func() {
				if a.historyMaxAgeDays.GetUntracked() == d {
					return
				}
				a.setHistoryMaxAgeDays(d)
				// A shorter retention prunes in the background.
				s.refreshHistoryStats()
				s.cx.AfterFunc(time.Second, s.refreshHistoryStats)
			},
		))
	}
	return a.adwComboRowFunc(
		cx,
		func() string { return locales.SettingsStorageHistoryRetention(cx) },
		func() string { return formatHistoryRetention(cx, a.historyMaxAgeDays.Get()) },
		nil,
		"storage-history-retention",
		items...,
	)
}

func (s *settingsState) historyOverviewRow(cx *core.Scope) core.Node {
	st := s.storage
	title := func() string { return locales.SettingsStorageCachedMessages(cx) }
	summary := func() string {
		h := st.history.Get()
		if h.status != storageReady {
			return s.historyUsageLine(cx, matrix.HistoryUsage{})
		}
		if h.usage.Total.Count == 0 {
			return locales.SettingsStorageNoMessages(cx)
		}
		size := storageSize(h.usage.Total.Bytes)
		if h.accountCount > 1 {
			return locales.SettingsStorageHistoryUsageAllAccounts(cx, size, h.usage.Total.Count, storageSize(h.allAccountsBytes))
		}
		return locales.SettingsStorageHistoryUsage(cx, size, h.usage.Total.Count)
	}
	clearAll := s.app.adwCompactButtonBusy(cx,
		func() string { return locales.SettingsStorageClearAll(cx) },
		adwButtonDestructive,
		func() bool {
			h := st.history.Get()
			busy := st.clearingHistory.Get()
			return busy != "" && busy != storageClearAll ||
				h.status == storageReady && h.usage.Total.Count == 0
		},
		func() bool { return st.clearingHistory.Get() == storageClearAll },
		func() { s.app.clearHistoryConfirm.Set(true) },
	)
	return s.app.settingsAnchor(cx, title, core.View{
		LabelFunc: title,
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: edgesXY(14, 10), Gap: 12},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: s.app.roles().Text}
						},
					},
					core.Text{
						TestID:      "storage-history-summary",
						ContentFunc: summary,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: s.app.roles().TextMuted}
						},
					},
				},
			},
			withTestID(clearAll, "storage-history-clear-all"),
		},
	}, true)
}

func (s *settingsState) historyStorageGroup(cx *core.Scope) core.Node {
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsStorageGroupHistory(cx) }, nil,
		s.historyOverviewRow(cx),
		s.historyRetentionRow(cx),
		withTestID(s.app.adwActionRowFunc(
			cx,
			func() string { return locales.SettingsStorageChats(cx) },
			func() string {
				h := s.storage.history.Get()
				switch {
				case h.status != storageReady:
					return s.historyUsageLine(cx, matrix.HistoryUsage{})
				case len(h.usage.Rooms) == 0:
					return locales.SettingsStorageNoMessages(cx)
				}
				return locales.SettingsStorageChatCount(cx, len(h.usage.Rooms))
			},
			s.app.adwChevronIcon(),
			func() { s.pushSubpage("storage-history-chats") },
		), "storage-history-chats-row"),
	)
}

func (s *settingsState) historyClearButton(cx *core.Scope, tip, key func() string, empty func() bool, onPress func()) core.Node {
	st := s.storage
	return core.Show{
		When: func() bool { return st.clearingHistory.Get() == key() },
		Then: func(cx *core.Scope) core.Node {
			return adwRowTrailingIcon(nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return s.app.roles().Accent }})
		},
		Else: func(cx *core.Scope) core.Node {
			btn := s.app.adwIconButtonFunc(cx, lucide.Trash, tip, nil, onPress)
			btn.Disabled = func() bool {
				return st.history.Get().status != storageReady || st.clearingHistory.Get() != "" || empty()
			}
			return btn
		},
	}
}

func (s *settingsState) showStorageHistoryChats() bool {
	return s.activeSection() == "storage" && s.currentSubpage() == "storage-history-chats"
}

type historyStorageRoom struct {
	usage matrix.RoomHistoryUsage
	name  string
	abbr  string
	mxc   id.ContentURIString
	color int
}

func (s *settingsState) historyRooms() []historyStorageRoom {
	_ = s.app.rev.Get()
	h := s.storage.history.Get()
	if h.status != storageReady {
		return nil
	}
	out := make([]historyStorageRoom, 0, len(h.usage.Rooms))
	s.app.store.WithRLock(func(store *state.Store) {
		for _, ru := range h.usage.Rooms {
			r := historyStorageRoom{usage: ru, name: string(ru.RoomID)}
			if room := store.TimelineRoomLocked(ru.RoomID); room != nil && room.Name != "" {
				r.name, r.abbr, r.mxc, r.color = room.Name, room.Abbr, room.AvatarMXC, room.ColorIndex
			}
			if r.abbr == "" {
				r.abbr, r.color = state.AbbrFor(r.name), state.ColorIndexFor(string(ru.RoomID))
			}
			out = append(out, r)
		}
	})
	return out
}

func (s *settingsState) storageHistoryChatsPage(cx *core.Scope) core.Node {
	st := s.storage
	rooms := core.NewMemoFunc(cx, s.historyRooms, slices.Equal)
	roomAt := func(i int) historyStorageRoom {
		list := rooms.Get()
		if i < 0 || i >= len(list) {
			return historyStorageRoom{}
		}
		return list[i]
	}

	list := core.List{
		TestID:        "storage-history-chats-list",
		Style:         core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
		EstimatedSize: 57,
		Count:         func() int { return len(rooms.Get()) },
		Key: func(i int) any {
			if list := rooms.GetUntracked(); i < len(list) {
				return list[i].usage.RoomID
			}
			return i
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			item := func() historyStorageRoom { return roomAt(row.Index()) }
			clear := s.historyClearButton(cx,
				func() string { return locales.SettingsStorageClearItem(cx, item().name) },
				func() string { return string(item().usage.RoomID) },
				func() bool { return item().usage.Count == 0 },
				func() {
					roomID := item().usage.RoomID
					if roomID == "" {
						return
					}
					s.clearHistory(string(roomID), func(ctx context.Context, svc *matrix.Service) (int64, error) {
						return svc.ClearRoomHistory(ctx, roomID)
					})
				},
			)
			return core.View{
				LabelFunc: func() string { return item().name },
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							st := core.Style{Height: core.Pt(1), Background: s.app.roles().Hairline}
							if row.Index() == 0 {
								st.Display = core.DisplayNone
							}
							return st
						},
					},
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							MinHeight:  core.Pt(56),
							Padding:    edgesXY(14, 10),
							Gap:        12,
						},
						Children: []core.Node{
							s.app.adwAvatar(cx,
								func() id.ContentURIString { return item().mxc },
								func() string { return item().abbr },
								func() int { return item().color },
								32, 999, 13),
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().name },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, Color: s.app.roles().Text}
										},
									},
									core.Text{
										ContentFunc: func() string {
											u := item().usage.HistoryUsage
											return locales.SettingsStorageHistoryUsage(cx, storageSize(u.Bytes), u.Count)
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, Color: s.app.roles().TextMuted}
										},
									},
								},
							},
							clear,
						},
					},
				},
			}
		},
	}

	return core.View{
		TestID: "storage-history-chats-page",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(rooms.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := s.app.roles()
							return core.Style{
								FlexShrink:   core.Shrink(1),
								MinHeight:    core.Pt(0),
								Background:   p.Card,
								CornerRadius: 12,
								BorderWidth:  1,
								BorderColor:  p.Border,
								Overflow:     core.Hidden,
							}
						},
						Children: []core.Node{list},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return st.history.Get().status == storageCalculating },
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{Size: 22, LineWidth: 2.2, Tint: func() core.Color { return s.app.roles().TextSubtle }}
								},
								Else: func(cx *core.Scope) core.Node {
									return s.app.adwStatusPageFunc(cx, lucide.MessageSquare, func() string {
										if st.history.Get().status == storageUnavailable {
											return locales.CommonUnavailable(cx)
										}
										return locales.SettingsStorageNoHistoryChats(cx)
									}, nil)
								},
							},
						},
					}
				},
			},
		},
	}
}

func (a *App) clearHistoryConfirmDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.clearHistoryConfirm.Set(false)
		errText.Set("")
	}

	confirm := func() {
		svc := a.matrix
		if busy.Get() || svc == nil {
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			_, err := svc.ClearAllHistory(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(locales.SettingsStorageHistoryClearFailed(cx))
					return
				}
				a.clearHistoryConfirm.Set(false)
				a.historyStatsRev.Set(a.historyStatsRev.GetUntracked() + 1)
				a.showToast(locales.SettingsStorageHistoryCleared(cx))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.clearHistoryConfirm.Get() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.SettingsStorageHistoryClearConfirmTitle(cx) },
		Width:     400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.SettingsStorageHistoryClearConfirmBody(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, LineHeight: 20, Color: a.roles().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Text{
								ContentFunc: errText.Get,
								StyleFunc: func() core.Style {
									return core.Style{Color: a.roles().Danger, FontSize: 12.5}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(
				a.adwCompactButtonBusy(cx, func() string { return locales.SettingsStorageClearAll(cx) }, adwButtonDestructive, nil, busy.Get, confirm),
				"storage-history-confirm-clear",
			),
		},
	})
}
