// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"crychic/internal/theme"
)

func (a *App) openDetails(cx *core.Scope, roomID id.RoomID) {
	a.openDetailsPage(cx, roomID, detailsPageMain)
}

// openDetailsPage opens the details of a joined room or space on page.
func (a *App) openDetailsPage(cx *core.Scope, roomID id.RoomID, page detailsPage) {
	if roomID == "" || a.detailsRoom == nil {
		return
	}
	var details *matrix.RoomDetails
	if p := a.previewFor(roomID); p != nil {
		details = p.details.GetUntracked()
	} else if a.matrix != nil {
		details = a.matrix.GetRoomDetails(context.Background(), roomID)
	}
	a.showRoomDetails(cx, roomID, page, details)
}

func (a *App) showRoomDetails(cx *core.Scope, key id.RoomID, page detailsPage, details *matrix.RoomDetails) {
	if cx == nil {
		return
	}
	// Membership lookups must never see a new target under the previous key.
	cx.Batch(func() {
		a.detailsData.Set(details)
		a.detailsNavRoom = key
		a.setDetailsPage(page)
		a.detailsRoom.Set(key)
	})
}

func roomDetailsFromSpaceChild(ch state.SpaceChildRoom) *matrix.RoomDetails {
	target := string(ch.CanonicalAlias)
	if target == "" {
		target = string(ch.ID)
	}
	name := strings.TrimSpace(ch.Name)
	if name == "" {
		name = target
	}
	abbr := ch.Abbr
	if abbr == "" {
		abbr = state.AbbrFor(name)
	}
	colorIdx := ch.ColorIndex
	if colorIdx == 0 && target != "" {
		colorIdx = state.ColorIndexFor(target)
	}
	return &matrix.RoomDetails{
		ID:             ch.ID,
		IsSpace:        ch.IsSpace,
		Name:           name,
		Abbr:           abbr,
		Topic:          strings.TrimSpace(ch.Topic),
		AvatarMXC:      ch.AvatarMXC,
		ColorIndex:     colorIdx,
		CanonicalAlias: ch.CanonicalAlias,
		JoinedMembers:  ch.NumJoinedMembers,
		IsEncrypted:    ch.Encryption != "",
		EncryptionAlg:  ch.Encryption,
		JoinRule:       ch.JoinRule,
		RoomVersion:    ch.RoomVersion,
		Unjoined:       true,
		JoinTarget:     target,
		JoinVia:        slices.Clone(ch.Via),
		Membership:     ch.Membership,

		WorldReadable:      ch.WorldReadable,
		WorldReadableKnown: ch.WorldReadableKnown,
	}
}

// Spaces have no message timeline and open directly in details.
func (a *App) openUnjoinedRoomDetails(cx *core.Scope, ch state.SpaceChildRoom) {
	if a.detailsRoom == nil {
		return
	}
	d := roomDetailsFromSpaceChild(ch)
	if d.JoinTarget == "" {
		return
	}
	key := d.ID
	if key == "" {
		key = id.RoomID(d.JoinTarget)
	}
	a.showRoomDetails(cx, key, detailsPageMain, d)
}

// loadUnjoinedMembership fills in the user's own membership of the unjoined
// room shown under key, so a pending request to join shows as such. Space
// hierarchy metadata does not carry it.
func (a *App) loadUnjoinedMembership(op *scopedOp, key id.RoomID, d *matrix.RoomDetails) {
	if d == nil || !d.Unjoined || d.Membership != "" || !matrix.JoinRuleAllowsKnock(d.JoinRule) {
		return
	}
	get := a.roomSummaryFunc()
	if get == nil {
		return
	}
	current := a.sameMatrix(a.matrix)
	target, via := d.JoinTarget, d.JoinVia
	startScopedOp(op, 10*time.Second, func(ctx context.Context) (*state.SpaceChildRoom, error) {
		return get(ctx, target, via)
	}, func(summary *state.SpaceChildRoom, err error) {
		if !current() || err != nil || summary == nil || summary.Membership == "" {
			return
		}
		if p := a.previewFor(key); p != nil {
			if p.details.GetUntracked() != d || p.join.busy.GetUntracked() {
				return
			}
		} else if a.detailsData.GetUntracked() != d {
			return
		}
		a.setUnjoinedMembership(key, summary.ID, summary.Membership)
	})
}

// setUnjoinedMembership records the user's own membership of the unjoined
// room shown under key after they knocked on it or withdrew the request.
func (a *App) setUnjoinedMembership(key, roomID id.RoomID, membership event.Membership) {
	data := a.detailsData
	if p := a.previewFor(key); p != nil {
		data = p.details
	} else if a.detailsRoom.GetUntracked() != key {
		return
	}
	cur := data.GetUntracked()
	if cur == nil || !cur.Unjoined {
		return
	}
	next := *cur
	next.Membership = membership
	if roomID != "" {
		next.ID = roomID
	}
	data.Set(&next)
}

func (a *App) roomSummaryFunc() func(context.Context, string, []string) (*state.SpaceChildRoom, error) {
	if a.roomSummaryFn != nil {
		return a.roomSummaryFn
	}
	if a.matrix != nil {
		return a.matrix.GetRoomSummary
	}
	return nil
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// normalizeTopicBlocks flattens headings and lists into regular paragraphs per
// MSC3765 so room topics stay compact and cannot abuse oversized formatting.
func normalizeTopicBlocks(blocks []textview.Block) []textview.Block {
	if len(blocks) == 0 {
		return blocks
	}
	out := make([]textview.Block, 0, len(blocks))
	for _, blk := range blocks {
		switch b := blk.(type) {
		case textview.Heading:
			out = append(out, textview.Paragraph{Content: b.Content})
		case textview.List:
			for _, item := range b.Items {
				out = append(out, normalizeTopicBlocks(item.Children)...)
			}
		case textview.Blockquote:
			b.Children = normalizeTopicBlocks(b.Children)
			out = append(out, b)
		default:
			out = append(out, blk)
		}
	}
	return out
}

func normalizeTopicDocument(doc textview.Document) textview.Document {
	doc.Blocks = normalizeTopicBlocks(doc.Blocks)
	return doc
}

// detailsTopic renders a plain or Markdown room or space topic under the
// details header, with links and pills as in messages.
func (a *App) detailsTopic(cx *core.Scope, topic string) core.Node {
	return a.detailsRichTopic(cx, matrix.RoomTopic{Plain: topic})
}

// detailsRichTopic renders an MSC3765 room or space topic (preferring its HTML
// representation when present, falling back to Markdown/plain text).
func (a *App) detailsRichTopic(cx *core.Scope, topic matrix.RoomTopic) core.Node {
	p := a.roles()
	return a.richTextView(cx, richTextViewOptions{
		Document:        topicDocument(topic, p.View, p.Text),
		LinkContextMenu: true,
	})
}

func (a *App) detailsDialog(cx *core.Scope, onClosed func()) core.Node {
	// dialogCx outlives the body, which rebuilds whenever the shown details
	// change, so work started from the body that must outlast it posts here.
	dialogCx := cx
	rejoining := core.NewSignal(cx, false)
	dialogJoin := core.NewSignal(cx, newRoomJoin(cx))
	// shownRoom holds the last open room ID so closing the dialog does not
	// rebuild the scrolled body or reset the collapsed header bar during its
	// 200ms exit transition.
	shownRoom := core.NewSignal[id.RoomID](cx, "")
	joinState := func() *roomJoin {
		if p := a.previewFor(shownRoom.Get()); p != nil {
			return p.join
		}
		return dialogJoin.Get()
	}
	ps := newProfileScroll(cx)
	var scrollRef core.Ref

	getDetails := func() *matrix.RoomDetails {
		if p := a.previewFor(shownRoom.Get()); p != nil {
			return p.details.Get()
		}
		return a.detailsData.Get()
	}

	liveIdentity := func(d *matrix.RoomDetails) (name, abbr string, avatarMXC id.ContentURIString) {
		if d == nil {
			return "", "", ""
		}
		name, abbr, avatarMXC = d.Name, d.Abbr, d.AvatarMXC
		if d.Unjoined || d.ID == "" {
			return name, abbr, avatarMXC
		}
		withRoomListStore(a, func(st *state.Store) {
			if r := st.TimelineRoomLocked(d.ID); r != nil {
				if r.Name != "" {
					name = r.Name
				}
				if r.Abbr != "" {
					abbr = r.Abbr
				}
				avatarMXC = r.AvatarMXC
			}
		})
		return name, abbr, avatarMXC
	}

	// liveTopic follows topic changes, including the user's own edits.
	liveTopic := func(d *matrix.RoomDetails) matrix.RoomTopic {
		out := matrix.RoomTopic{
			Plain: strings.TrimSpace(d.Topic),
			HTML:  strings.TrimSpace(d.TopicHTML),
		}
		if d.Unjoined || d.ID == "" {
			return out
		}
		live := readTimelineRoom(a, d.ID, func(room *state.Room) matrix.RoomTopic {
			return matrix.RoomTopic{
				Plain: strings.TrimSpace(room.Topic),
				HTML:  strings.TrimSpace(room.TopicHTML),
			}
		})
		if live.Empty() || (live.Plain == out.Plain && live.HTML == "") {
			return out
		}
		return live
	}

	const maxMemberAvatars = 10
	type memberStack struct {
		count   int
		avatars [maxMemberAvatars]adwAvatarStackItem
	}
	// Keep the details body mounted when another room's members change.
	members := core.NewMemo(cx, func() memberStack {
		d := getDetails()
		if d == nil || d.ID == "" {
			return memberStack{}
		}
		return readMembers(a, func(st *state.Store) memberStack {
			list := st.Members[d.ID]
			stack := memberStack{count: len(list)}
			for i, m := range list[:min(len(list), maxMemberAvatars)] {
				stack.avatars[i] = adwAvatarStackItem{
					Key:        string(m.UserID),
					AvatarMXC:  m.AvatarMXC,
					Abbr:       m.Abbr,
					ColorIndex: m.ColorIndex,
				}
			}
			return stack
		})
	})

	membership := newScopedOp(cx)
	cx.Effect(func() {
		membership.Cancel()
		if key := a.detailsRoom.Get(); key != "" && a.previewFor(key) == nil {
			a.loadUnjoinedMembership(membership, key, a.detailsData.Get())
		}
	})
	cx.Effect(func() {
		rid := a.detailsRoom.Get()
		if rid == "" {
			a.detailsNavRoom = ""
			return
		}
		if a.detailsNavRoom != rid {
			a.resetDetailsNav()
		}
		a.detailsNavRoom = rid
		shownRoom.Set(rid)
		ps.reset()
		scrollRef.ScrollTo(core.Point{Y: 0}, false)
		rejoining.Set(false)
		dialogJoin.Set(newRoomJoin(cx))
	})
	cx.Effect(func() {
		if a.detailsNav == nil {
			return
		}
		page := a.currentDetailsPage()
		ps.reset()
		if page == detailsPageMain {
			scrollRef.ScrollTo(core.Point{Y: 0}, false)
		}
	})
	// Keep the banner when the room's details refresh for the same DM partner.
	type bannerKey struct {
		svc *matrix.Service
		uid id.UserID
	}
	type userBanner struct {
		key bannerKey
		mxc id.ContentURIString
	}
	dmUser := core.NewMemo(cx, func() bannerKey {
		if d := a.detailsData.Get(); d != nil && detailsUsesUserBanner(d) {
			return bannerKey{svc: a.matrix, uid: d.DMUserID}
		}
		return bannerKey{}
	})
	fetched := core.NewResource(cx, func() (bannerKey, bool) {
		key := dmUser.Get()
		return key, key.svc != nil && key.uid != ""
	}, func(ctx context.Context, key bannerKey, _ core.ResourceInfo) (userBanner, error) {
		mxc, err := getUserBanner(ctx, key.svc, key.uid)
		return userBanner{key: key, mxc: mxc}, err
	})
	dmBanner := core.NewMemo(cx, func() id.ContentURIString {
		key := dmUser.Get()
		if key.uid == "" || key.svc != a.matrix {
			return ""
		}
		if banner, ok := fetched.Get(); ok && banner.key == key {
			return banner.mxc
		}
		return a.knownUserBanner(key.uid)
	})

	refreshDetails := func() {
		if a.matrix == nil {
			return
		}
		if rid := a.detailsRoom.Get(); rid != "" {
			a.detailsData.Set(a.matrix.GetRoomDetails(context.Background(), rid))
		}
	}

	copyValue := func(toast, val string) {
		if val == "" {
			return
		}
		cx.SetClipboard(val)
		a.showToast(toast)
	}

	closePopup := func() {
		a.detailsRoom.Set("")
	}

	openLeave := func() {
		d := getDetails()
		if d == nil || d.ID == "" {
			return
		}
		rid := d.ID
		closePopup()
		a.openLeaveRoom(rid)
	}
	openForget := func() {
		d := getDetails()
		if d == nil || d.ID == "" {
			return
		}
		rid := d.ID
		closePopup()
		a.openForgetRoom(rid)
	}
	doRejoin := func() {
		d := getDetails()
		if d == nil || d.ID == "" {
			return
		}
		name, _, _ := liveIdentity(d)
		a.rejoinLeftRoom(cx, d.ID, name, d.IsSpace, rejoining, closePopup)
	}

	// Actions sit right of the avatar, below the banner.
	roomActions := []core.Node{
		core.Show{
			When: func() bool {
				d := getDetails()
				return d != nil && !d.Unjoined && !a.isLeftRoom(d.ID)
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButton(cx, func() string {
					if d := getDetails(); d != nil && d.IsSpace {
						return locales.DetailsLeaveSpace(cx)
					}
					return locales.RoomLeave(cx)
				}, adwButtonDestructive, openLeave)
			},
		},
		core.Show{
			When: func() bool {
				d := getDetails()
				return d != nil && !d.Unjoined && a.isLeftRoom(d.ID)
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButton(cx, func() string {
					if d := getDetails(); d != nil && d.IsSpace {
						return locales.SpaceForget(cx)
					}
					return locales.RoomForget(cx)
				}, adwButtonDestructive, openForget)
			},
		},
		core.Show{
			When: func() bool {
				d := getDetails()
				if d == nil || d.Unjoined {
					return false
				}
				lr, ok := a.leftRoomCopy(d.ID)
				return ok && lr.Membership != event.MembershipBan
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButtonBusy(cx, func() string { return locales.RoomRejoin(cx) }, adwButtonRegular, nil, rejoining.Get, doRejoin)
			},
		},
		core.Show{
			When: func() bool { d := getDetails(); return d != nil && d.Unjoined },
			Then: func(cx *core.Scope) core.Node { return a.roomJoinButton(cx, joinState(), getDetails) },
		},
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.detailsRoom.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		OnClosed: onClosed,
		OnBack: func() bool {
			return a.popDetailsPage()
		},
		LabelFunc:        func() string { return locales.DetailsTitle(cx) },
		Width:            uiPt(460),
		Height:           uiPt(570),
		Immersive:        true,
		MobileFullScreen: true,
		Overlay: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				d := getDetails()
				if d == nil {
					return nil
				}
				return core.Show{
					When: func() bool { return a.currentDetailsPage() == detailsPageMain },
					Then: func(cx *core.Scope) core.Node {
						return a.adwProfileBar(cx, ps.card(detailsBannerCard(d, dmBanner.Get)),
							a.adwAvatar(cx,
								func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
								func() string { _, abbr, _ := liveIdentity(d); return abbr },
								func() int { return d.ColorIndex },
								uiPt(28), barAvatarRadius(d), uiPt(11)),
							func() string { name, _, _ := liveIdentity(d); return name },
							func() { scrollRef.ScrollTo(core.Point{Y: 0}, true) })
					},
				}
			}),
		},
		Body: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				d := getDetails()
				if d == nil {
					return core.View{
						Style: core.Style{Padding: core.All(uiPt(24)), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.DetailsUnavailable(cx) },
								Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorTextMuted},
							},
						},
					}
				}

				stack := members.Get()
				memberItems := stack.avatars[:min(stack.count, maxMemberAvatars)]

				// A one-to-one DM represents the other person rather than a named
				// room, so it omits the member stack, member count, and room editing.
				memberCount := d.JoinedMembers
				if memberCount == 0 {
					memberCount = stack.count
				}
				privateChat := d.DMUserID != "" && memberCount <= 2

				isLeft := !d.Unjoined && a.isLeftRoom(d.ID)
				var rs roomSettingsSections
				if !d.Unjoined && !isLeft {
					rs = a.buildRoomSettingsSections(cx, d, privateChat, refreshDetails)
				}

				var sections []core.Node
				pages := map[detailsPage][]core.Node{}

				// 1. Hero header: avatar + name + primary subtitle + compact stats
				// Spaces keep a rounded square; rooms and DMs are circles. A DM's
				// presence lives on the status line, not as a dot on the avatar.
				avatarRadius := uiPt(profileAvatarSize / 2)
				if d.IsSpace {
					avatarRadius = uiPt(18)
				}
				avatarNode := a.adwAvatar(
					cx,
					func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
					func() string { _, abbr, _ := liveIdentity(d); return abbr },
					func() int { return d.ColorIndex },
					uiPt(profileAvatarSize), avatarRadius, uiPt(28),
				)
				qrAvatar := func() shareQRAvatar {
					_, abbr, mxc := liveIdentity(d)
					return shareQRAvatar{MXC: mxc, Abbr: abbr, ColorIndex: d.ColorIndex}
				}

				hasAliasList := len(d.AltAliases) > 0 || rs.removeAlias != nil || rs.aliasAddRow != nil
				var primarySub core.Node
				switch {
				case d.CanonicalAlias != "":
					primarySub = a.adwMatrixIDHandle(string(d.CanonicalAlias))
					if !hasAliasList {
						canonAlias := d.CanonicalAlias
						canonStr := string(canonAlias)
						roomName := d.Name
						primarySub = core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), MinWidth: core.Pt(0)},
							Children: []core.Node{
								primarySub,
								a.shareQRButton(cx, func() *shareQR { return aliasShareQR(canonAlias, roomName, qrAvatar()) }),
								a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyAddress(cx) }, nil, func() {
									copyValue(locales.RoomCopiedAddress(cx), canonStr)
								}),
							},
						}
					}
				case d.DMUserID != "":
					primarySub = a.adwMatrixIDHandle(string(d.DMUserID))
				case d.IsSpace:
					primarySub = a.adwMetaText(locales.DetailsKindSpace(cx))
				default:
					primarySub = a.adwMetaText(locales.DetailsKindRoom(cx))
				}
				if dmUser := d.DMUserID; dmUser != "" {
					primarySub = a.adwProfileAddressLine(primarySub, a.adwProfilePresence(a.userPresenceLabel(cx, dmUser), a.userPresenceDot(dmUser)))
				}

				roomIDForMembers := d.ID
				openMembers := func() {
					closePopup()
					if a.selectedRoom.Get() != roomIDForMembers {
						a.navigateRoom(roomIDForMembers)
					}
					a.openRightPane("members")
				}

				var stats []string
				if d.IsSpace {
					if d.ChildRooms > 0 {
						stats = append(stats, locales.DetailsCountRooms(cx, d.ChildRooms))
					}
					if d.ChildSpaces > 0 {
						stats = append(stats, locales.DetailsCountSubSpaces(cx, d.ChildSpaces))
					}
				}
				if len(memberItems) == 0 && d.JoinedMembers > 0 && !privateChat {
					stats = append(stats, locales.MembersCount(cx, d.JoinedMembers))
				}

				topic := core.NewMemo(cx, func() matrix.RoomTopic { return liveTopic(d) })
				heroMeta := []core.Node{
					a.adwProfileName(func() string { name, _, _ := liveIdentity(d); return name }),
					primarySub,
					// The topic reads as the room's bio, above its members.
					core.Dynamic(func(cx *core.Scope) core.Node {
						if t := topic.Get(); !t.Empty() {
							return a.profileAbout(cx, "details-topic", a.detailsRichTopic(cx, t))
						}
						return nil
					}),
				}
				var metaRowChildren []core.Node
				if len(memberItems) > 0 && !privateChat {
					metaRowChildren = append(metaRowChildren, core.View{
						TestID:    "details-hero-members",
						LabelFunc: func() string { return locales.DetailsViewMembers(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.DetailsViewMembers(cx) }),
						Role:      core.RoleButton,
						OnPress:   func(core.PressEvent) { openMembers() },
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Margin:       core.Edges{Left: uiPt(-3), Right: uiPt(-3)},
							Padding:      edgesXY(uiPt(3), uiPt(2)),
							CornerRadius: uiPt(999),
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: theme.ColorHover},
						},
						Children: []core.Node{
							a.adwAvatarStack(cx, memberItems, max(d.JoinedMembers, stack.count), maxMemberAvatars, func() core.Color {
								return a.roles().Sidebar
							}),
						},
					})
				}
				for _, stat := range stats {
					if len(metaRowChildren) > 0 {
						metaRowChildren = append(metaRowChildren, a.adwMetaSeparator())
					}
					metaRowChildren = append(metaRowChildren, a.adwMetaText(stat))
				}
				switch {
				case d.DMUserID != "":
					// DMs keep presence, status, members, and facts on one line.
					dmUser := d.DMUserID
					heroMeta = append(heroMeta, a.adwProfileStatusLine(
						func() string { return a.userStatusMessage(dmUser) },
						metaRowChildren...,
					))
				case len(metaRowChildren) > 0:
					heroMeta = append(heroMeta, core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(6),
							MinWidth:   core.Pt(0),
						},
						Children: metaRowChildren,
					})
				}

				cardSpec := detailsBannerCard(d, dmBanner.Get)
				cardSpec.Avatar = avatarNode
				cardSpec.AvatarRadius = avatarRadius
				cardSpec.Meta = heroMeta
				cardSpec.Inset = uiPt(16)
				cardSpec.OnBanner = func(has bool) {
					if has {
						name, _, _ := liveIdentity(d)
						a.openBannerViewer(cardSpec.Banner(), name)
					}
				}
				avatarMXC := core.Untracked(cx, func() id.ContentURIString {
					_, _, mxc := liveIdentity(d)
					return mxc
				})
				if avatarMXC != "" {
					cardSpec.OnAvatar = func(ref *core.Ref, inset, radius core.Points) {
						name, _, mxc := liveIdentity(d)
						a.openAvatarViewer(cx, mxc, name, ref, inset, radius)
					}
					cardSpec.AvatarTooltip = func() string { return locales.DetailsViewAvatar(cx) }
				}
				cardSpec.Trailing = slices.Clone(roomActions)
				if len(rs.editRows) > 0 {
					pages[detailsPageEdit] = []core.Node{a.adwPreferencesGroupFunc(cx, nil, nil, rs.editRows...)}
					isSpace := d.IsSpace
					cardSpec.Trailing = append(cardSpec.Trailing,
						a.profileEditButton(cx, func() string { return detailsPageEdit.title(cx, isSpace) }, func() {
							a.pushDetailsPage(detailsPageEdit)
						}),
					)
				}
				card := a.adwProfileCard(cx, ps.card(cardSpec))

				// 2. Tombstone banner (if this room/space was upgraded)
				if d.TombstoneReplacement != "" || d.TombstoneBody != "" {
					customMsg := d.TombstoneBody
					tombChildren := []core.Node{
						core.Text{
							ContentFunc: func() string {
								if customMsg != "" {
									return customMsg
								}
								return locales.DetailsRoomUpgraded(cx)
							},
							Style: core.Style{FontSize: uiPt(13), Color: theme.ColorText},
						},
					}
					if d.TombstoneReplacement != "" {
						rep := d.TombstoneReplacement
						via := slices.Clone(d.TombstoneVia)
						tombChildren = append(tombChildren, a.adwCompactButton(cx, func() string { return locales.DetailsOpenNewRoom(cx) }, adwButtonRegular, func() {
							closePopup()
							a.openUpgradeRoom(dialogCx, rep, via)
						}))
					}
					sections = append(sections, core.View{
						Style: core.Style{
							Padding:      edgesXY(uiPt(12), uiPt(10)),
							CornerRadius: uiPt(10),
							Background:   theme.ColorCard,
							BorderWidth:  1,
							BorderColor:  theme.ColorWarning,
							Gap:          uiPt(8),
							AlignItems:   core.AlignStart,
						},
						Children: tombChildren,
					})
				}

				// The room this one was upgraded from.
				if d.Predecessor != "" {
					pred := d.Predecessor
					via := slices.Clone(d.PredecessorVia)
					sections = append(sections, core.View{
						Style: core.Style{
							Padding:      edgesXY(uiPt(12), uiPt(10)),
							CornerRadius: uiPt(10),
							Background:   theme.ColorCard,
							Gap:          uiPt(8),
							AlignItems:   core.AlignStart,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.DetailsRoomContinues(cx) },
								Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorText},
							},
							a.adwCompactButton(cx, func() string { return locales.DetailsOpenPreviousRoom(cx) }, adwButtonRegular, func() {
								closePopup()
								a.openUpgradeRoom(dialogCx, pred, via)
							}),
						},
					})
				}

				// A request to join can carry a message for the moderators.
				if d.Unjoined {
					if j := joinState(); j.knockMode(d) {
						sections = append(sections, a.knockEntry(cx, j, getDetails))
					}
				}
				if !d.IsSpace && !d.Unjoined && !isLeft {
					sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsTabNotifications(cx) }, nil, a.adwRoomNotifyRows(cx, d.ID)...))
					sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsPrivacyGroupMedia(cx) }, nil, a.roomMediaPreviewRow(cx, d.ID)))
				}

				// 5. Addresses & Identity (all aliases when multiple/editable + Room/Space ID)
				type addressItem struct {
					alias     id.RoomAlias
					isPrimary bool
				}
				var allAddrs []addressItem
				if d.CanonicalAlias != "" && hasAliasList {
					allAddrs = append(allAddrs, addressItem{alias: d.CanonicalAlias, isPrimary: true})
				}
				for _, alt := range d.AltAliases {
					if alt == "" || alt == d.CanonicalAlias {
						continue
					}
					allAddrs = append(allAddrs, addressItem{alias: alt, isPrimary: false})
				}

				roomName := d.Name
				var idRows []core.Node
				for _, item := range allAddrs {
					alStr := string(item.alias)

					labelNodes := []core.Node{
						core.Text{
							Content:    alStr,
							Selectable: core.SelectableOn,
							MaxLines:   1,
							StyleFunc: func() core.Style {
								p := a.roles()
								c := p.TextSecondary
								w := core.FontWeightNormal
								if item.isPrimary {
									c = p.Text
									w = core.FontWeightSemibold
								}
								return core.Style{
									FlexShrink: core.Shrink(1),
									MinWidth:   core.Pt(0),
									FontFamily: a.effectiveMonoFontFamily(),
									FontSize:   uiPt(12.5),
									FontWeight: w,
									Color:      c,
								}
							},
						},
					}
					if item.isPrimary {
						labelNodes = append(labelNodes, core.View{
							Style: core.Style{
								Padding:      edgesXY(uiPt(6), 1),
								CornerRadius: uiPt(999),
								Background:   theme.ColorActive,
								FlexShrink:   core.NoShrink,
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return locales.DetailsPrimaryBadge(cx) },
									Style: core.Style{
										FontSize:   uiPt(10.5),
										FontWeight: core.FontWeightSemibold,
										Color:      theme.ColorTextSecondary,
									},
								},
							},
						})
					}

					actions := make([]core.Node, 0, 4)
					if !item.isPrimary && rs.setPrimaryAlias != nil {
						al := item.alias
						actions = append(actions, a.adwIconButtonFunc(cx, lucide.Star, func() string { return locales.DetailsSetPrimaryAddress(cx) }, nil, func() {
							rs.setPrimaryAlias(al)
						}))
					}
					qrAlias := item.alias
					actions = append(actions, a.shareQRButton(cx, func() *shareQR { return aliasShareQR(qrAlias, roomName, qrAvatar()) }))
					actions = append(actions, a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyAddress(cx) }, nil, func() {
						copyValue(locales.RoomCopiedAddress(cx), alStr)
					}))
					if rs.removeAlias != nil {
						al := item.alias
						actions = append(actions, a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.DetailsRemoveAddress(cx) }, nil, func() {
							rs.removeAlias(al)
						}))
					}

					idRows = append(idRows, core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							MinHeight:      core.Pt(uiPt(46)),
							Padding:        edgesXY(uiPt(14), uiPt(8)),
							Gap:            uiPt(8),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									FlexGrow:   1,
									FlexShrink: core.Shrink(1),
									FlexBasis:  core.Pt(0),
									MinWidth:   core.Pt(0),
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(8),
								},
								Children: labelNodes,
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
								Children: actions,
							},
						},
					})
				}
				if rs.aliasAddRow != nil {
					idRows = append(idRows, rs.aliasAddRow)
				}
				isSpace := d.IsSpace
				idStr := string(d.ID)
				if idStr != "" {
					idRows = append(idRows, a.adwMonoActionRowFunc(
						cx,
						func() string {
							if isSpace {
								return locales.DetailsSpaceID(cx)
							}
							return locales.DetailsRoomID(cx)
						},
						func() string { return idStr },
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), FlexShrink: core.NoShrink},
							Children: []core.Node{
								a.shareQRButton(cx, func() *shareQR { return a.roomShareQR(id.RoomID(idStr), roomName, qrAvatar()) }),
								a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyID(cx) }, nil, func() {
									copyValue(locales.DetailsCopiedID(cx), idStr)
								}),
							},
						},
						nil,
					))
				}
				if !d.IsSpace && (len(d.ParentSpaceIDs) > 0 || len(d.ParentSpaces) > 0) {
					if len(d.ParentSpaceIDs) > 0 {
						pills := make([]core.Node, 0, len(d.ParentSpaceIDs))
						for _, sid := range d.ParentSpaceIDs {
							spaceID := sid
							pills = append(pills, a.adwRoomPill(cx, adwRoomPillOptions{
								Target: func() string { return string(spaceID) },
							}))
						}
						idRows = append(idRows, a.adwActionRowFunc(
							cx,
							func() string { return locales.DetailsSpaces(cx) },
							nil,
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									Wrap:           core.Wrap,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyEnd,
									Gap:            uiPt(6),
									MaxWidth:       core.Pt(uiPt(260)),
								},
								Children: pills,
							},
							nil,
						))
					} else {
						parentText := strings.Join(d.ParentSpaces, ", ")
						idRows = append(idRows, a.adwActionRowFunc(
							cx,
							func() string { return locales.DetailsSpaces(cx) },
							func() string { return parentText },
							nil,
							nil,
						))
					}
				}
				// Inline sections: Tags, Addresses, Sticker Packs (inline or subpage row), and Technical & Membership Details.
				if d.ID != "" && !d.Unjoined && !isLeft {
					sections = append(sections, a.roomTagsGroup(cx, d.ID))
				}
				if len(idRows) > 0 {
					sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsAddresses(cx) }, nil, idRows...))
				}

				// 6. Access & Privacy (interactive controls first, deduplicated with read-only fields)
				var staticNavRows []core.Node
				hasRoomProfilePage := !d.Unjoined && !isLeft && a.hasRoomProfile(d.ID)
				if hasRoomProfilePage {
					roomID := d.ID
					staticNavRows = append(staticNavRows, a.detailsNavRow(cx, detailsPageProfile, func() string {
						a.observeAccountState()
						a.observeMembers()
						a.observeService()
						return a.ownRoomProfile(roomID).EffectiveDisplayName()
					}))
				}
				var accessRows []core.Node
				if rs.joinRuleRow != nil {
					accessRows = append(accessRows, rs.joinRuleRow)
				} else if d.JoinRule != "" {
					jr := d.JoinRule
					accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.RoomSettingsWhoCanJoin(cx) }, func() string { return formatJoinRuleLabel(locales.For(cx), jr) }, nil, nil))
				}
				if rs.directoryRow != nil {
					accessRows = append(accessRows, rs.directoryRow)
				}
				if !d.IsSpace && (!d.Unjoined || d.IsEncrypted) {
					isEnc := d.IsEncrypted
					alg := d.EncryptionAlg
					accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsEncryption(cx) }, func() string {
						if !isEnc {
							return locales.DetailsNotEncrypted(cx)
						}
						return formatEncryptionLabel(locales.For(cx), alg)
					}, nil, nil))
				}
				if d.HistoryVisibility != "" {
					hv := d.HistoryVisibility
					accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsHistoryVisibility(cx) }, func() string { return formatHistoryVisibilityLabel(locales.For(cx), hv) }, nil, nil))
				}
				if rs.guestAccessRow != nil {
					accessRows = append(accessRows, rs.guestAccessRow)
				} else if ga := d.GuestAccess; ga != "" && formatGuestAccessLabel(locales.For(cx), ga) != "" {
					accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsGuestAccess(cx) }, func() string { return formatGuestAccessLabel(locales.For(cx), ga) }, nil, nil))
				}
				if d.HasFederateFlag {
					federated := d.Federated
					accessRows = append(accessRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsFederation(cx) }, func() string {
						if !federated {
							return locales.DetailsFederationDisabled(cx)
						}
						return locales.DetailsFederationEnabled(cx)
					}, nil, nil))
				}
				if !d.Unjoined && !isLeft {
					if row := a.policyServerRow(cx, d, rs.caps.CanSetPolicyServer && !privateChat); row != nil {
						accessRows = append(accessRows, row)
					}
				}
				if len(accessRows) > 0 {
					pages[detailsPageAccess] = []core.Node{a.adwPreferencesGroupFunc(cx, nil, nil, accessRows...)}
					var subtitle func() string
					if d.JoinRule != "" {
						subtitle = func() string { return formatJoinRuleLabel(locales.For(cx), d.JoinRule) }
					}
					staticNavRows = append(staticNavRows, a.detailsNavRow(cx, detailsPageAccess, subtitle))
				}
				hasPermissionsPage := d.ID != "" && !d.Unjoined && (a.matrix != nil || (a.roomSettingsHooks != nil && a.roomSettingsHooks.getPowerLevels != nil))
				if hasPermissionsPage {
					var subtitle func() string
					if d.HasYourRole {
						pl := d.YourPowerLevel
						subtitle = func() string { return formatPowerLevelRole(locales.For(cx), pl) }
					}
					staticNavRows = append(staticNavRows, a.detailsNavRow(cx, detailsPagePermissions, subtitle))
				}

				const inlineStickerPackLimit = 5
				hasStickersSubpage := func() bool { return false }
				if a.matrix != nil && !d.Unjoined && !isLeft {
					service := a.matrix
					packList := core.NewMemoFunc(cx, func() []matrix.RoomEmotePackStatus {
						a.observeRoomList()
						a.observeService()
						return service.GetRoomEmotePacks(context.Background(), d.ID)
					}, slices.Equal)
					canWrite := core.NewMemo(cx, func() bool {
						a.observeRoomList()
						a.observeService()
						return service.CanImportImagePack(context.Background(), d.ID)
					})
					hasStickersSubpage = func() bool { return len(packList.Get()) > inlineStickerPackLimit }

					buildStickerPackGroup := func(cx *core.Scope, packs []matrix.RoomEmotePackStatus, canImport bool, title func() string) core.Node {
						if len(packs) == 0 && !canImport {
							return nil
						}
						roomID := d.ID
						packRows := make([]core.Node, 0, len(packs)+1)
						if canImport {
							importLabel := func() string { return locales.ImagePackImport(cx) }
							request := imagePackImportRequest{target: matrix.ImagePackImportTarget{RoomID: roomID}, roomName: d.Name}
							indicator := a.imagePackUploadIndicator(cx, request.target, func(*core.Scope) core.Node {
								return adwRowTrailingIcon(core.Icon{
									SVG:   lucide.Upload(),
									Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
								})
							})
							packRows = append(packRows, a.adwActionRowFunc(cx, importLabel, nil, indicator, func() { a.pickImagePackImport(cx, request) }))
						}
						for _, pk := range packs {
							pack := pk
							watched := core.NewSignal(cx, pack.Watched)
							toggling := core.NewSignal(cx, false)
							avatarMXC := pack.AvatarMXC
							preview := a.trackMedia(cx, func() media.Ref {
								return media.Ref{MXC: avatarMXC, Use: media.Inline, Size: stickerThumbMaxEdge}
							}, nil)
							packPreview := core.View{
								StyleFunc: func() core.Style {
									bg := core.Transparent
									if preview.Current() == nil {
										bg = a.roles().Hover
									}
									return core.Style{
										Width:          core.Pt(uiPt(36)),
										Height:         core.Pt(uiPt(36)),
										CornerRadius:   uiPt(8),
										Background:     bg,
										FlexShrink:     core.NoShrink,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									preview.View(mediaViewSpec{
										Fit:   core.Contain,
										Style: core.Style{Width: core.Pt(uiPt(36)), Height: core.Pt(uiPt(36))},
										Loading: func(*core.Scope) core.Node {
											return nsui.Spinner{
												Size:      uiPt(14),
												LineWidth: uiPt(1.8),
												Tint:      func() core.Color { return a.roles().TextSubtle },
											}
										},
										Failed: a.mediaFailedIcon(uiPt(18)),
										Placeholder: func(*core.Scope) core.Node {
											return core.Icon{
												SVG:   lucide.Sticker(),
												Style: core.Style{FontSize: uiPt(18), Color: theme.ColorTextMuted},
											}
										},
									}),
								},
							}
							togglePack := func() {
								next := !watched.GetUntracked()
								a.runMatrixOp(cx, matrixOp{
									Busy: toggling,
									Work: func(ctx context.Context, svc *matrix.Service) error {
										return svc.SetRoomPackWatched(ctx, roomID, pack.StateKey, next)
									},
									ErrToast: locales.DetailsPackUpdateFailed,
									OnOK: func() {
										watched.Set(next)
										if next {
											a.showToast(locales.DetailsPackLoadedToast(cx, pack.Name))
										} else {
											a.showToast(locales.DetailsPackUnloadedToast(cx, pack.Name))
										}
									},
								})
							}
							packRows = append(packRows, a.adwActionRowWithPrefix(
								cx,
								packPreview,
								pack.Name,
								func() string {
									sub := locales.DetailsPackItems(cx, pack.Count)
									if watched.Get() {
										return locales.DetailsPackItemsLoaded(cx, sub)
									}
									return sub
								},
								core.View{Style: core.Style{Direction: core.Row, Gap: uiPt(4), AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: func() []core.Node {
									controls := []core.Node{
										a.adwIconButtonFunc(cx, lucide.Download, func() string { return locales.ImagePackExportAction(cx) }, nil, func() {
											a.exportRoomImagePack(roomID, pack)
										}),
									}
									if canImport {
										replaceKey := pack.StateKey
										controls = append(controls, a.imagePackUploadIndicator(cx, matrix.ImagePackImportTarget{RoomID: roomID, ReplaceKey: &replaceKey}, func(cx *core.Scope) core.Node {
											return a.adwDropdownMenu(
												core.Style{FlexShrink: core.NoShrink},
												core.AlignEnd,
												func() string { return pack.Name },
												"",
												a.sidebarMenuTrigger(lucide.Ellipsis, nil),
												a.adwContextMenuItemFunc(lucide.Upload, func() string { return locales.ImagePackReplaceNamed(cx, pack.Name) }, func() {
													a.pickImagePackImport(cx, imagePackImportRequest{
														target:   matrix.ImagePackImportTarget{RoomID: roomID, ReplaceKey: &replaceKey},
														roomName: d.Name,
														packName: pack.Name,
													})
												}),
												a.adwContextMenuSeparator(),
												a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.ImagePackDeleteNamed(cx, pack.Name) }, func() {
													a.openImagePackActionDialog(imagePackAction{room: roomID, pack: pack})
												}),
											)
										}))
									}
									controls = append(controls, a.adwCompactButtonToggle(cx, func() string {
										if watched.Get() {
											return locales.DetailsPackUnload(cx)
										}
										return locales.DetailsPackLoad(cx)
									}, watched.Get, adwButtonDestructive, adwButtonRegular, nil, toggling.Get, togglePack))
									return controls
								}()},
								func() {
									a.openImagePackPreviewDialog(imagePackPreviewTarget{roomID: roomID, stateKey: pack.StateKey, name: pack.Name})
								},
							))
						}
						return a.adwPreferencesGroupFunc(cx, title, nil, packRows...)
					}

					sections = append(sections, core.Dynamic(func(cx *core.Scope) core.Node {
						packs, canImport := packList.Get(), canWrite.Get()
						if len(packs) > inlineStickerPackLimit {
							count := len(packs)
							return a.adwPreferencesGroupFunc(cx, nil, nil,
								a.detailsNavRow(cx, detailsPageStickers, func() string { return locales.DetailsPackCount(cx, count) }),
							)
						}
						if len(packs) == 0 && !canImport {
							return nil
						}
						return buildStickerPackGroup(cx, packs, canImport, func() string { return locales.DetailsCustomEmojiPacks(cx) })
					}))

					pages[detailsPageStickers] = []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
						return buildStickerPackGroup(cx, packList.Get(), canWrite.Get(), nil)
					})}
				}

				// 8. Technical & Membership Details (with inline Room Version upgrade when permitted)
				var metaRows []core.Node
				if d.HasYourRole && !hasPermissionsPage {
					pl := d.YourPowerLevel
					metaRows = append(metaRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsYourRole(cx) }, func() string { return formatPowerLevelRole(locales.For(cx), pl) }, nil, nil))
				}
				if d.Creator != "" {
					creatorID := d.Creator
					creatorName := d.CreatorName
					creatorMXC := d.CreatorAvatarMXC
					roomID := d.ID
					metaRows = append(metaRows, a.adwActionRowFunc(
						cx,
						func() string { return locales.DetailsCreator(cx) },
						nil,
						a.adwUserPill(cx, adwUserPillOptions{
							UserID:       func() id.UserID { return creatorID },
							RoomID:       func() id.RoomID { return roomID },
							FallbackName: func() string { return creatorName },
							FallbackMXC:  func() id.ContentURIString { return creatorMXC },
							LabelFormat:  func(name string) string { return locales.DetailsCreatorLabel(cx, name) },
							TestID:       "details-creator-pill",
						}),
						nil,
					))
				}
				if !d.CreatedAt.IsZero() {
					createdAt := d.CreatedAt.Local()
					metaRows = append(metaRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsCreated(cx) }, func() string { return locales.DateYearMonthDay(cx, createdAt) }, nil, nil))
				}
				if d.RoomVersion != "" || rs.upgradeButton != nil {
					curVer := d.RoomVersion
					metaRows = append(metaRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsRoomVersion(cx) }, func() string {
						v := curVer
						if v == "" {
							v = locales.DetailsVersionUnknown(cx)
						}
						return locales.DetailsVersionValue(cx, v)
					}, rs.upgradeButton, nil))
				}
				hasAdvancedPage := func() bool {
					return d.ID != "" && !d.Unjoined && a.developerMode.Get()
				}
				if d.ID != "" && !d.Unjoined {
					roomID := d.ID
					pages[detailsPageAdvanced] = []core.Node{a.roomSourceRows(cx, roomID)}
				}
				sections = append(sections, core.Dynamic(func(cx *core.Scope) core.Node {
					rows := make([]core.Node, 0, len(staticNavRows)+1)
					rows = append(rows, staticNavRows...)
					if hasAdvancedPage() {
						rows = append(rows, a.detailsNavRow(cx, detailsPageAdvanced, nil))
					}
					if len(rows) == 0 {
						return nil
					}
					return a.adwPreferencesGroupFunc(cx, nil, nil, rows...)
				}))
				if len(metaRows) > 0 {
					sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsTitle(cx) }, nil, metaRows...))
				}
				if d.ID != "" && !isLeft {
					roomID := d.ID
					isSpace := d.IsSpace
					sections = append(sections, a.adwPreferencesGroupFunc(cx, nil, nil, a.adwActionRowFunc(
						cx,
						func() string { return reportRoomLabel(cx, isSpace) },
						nil,
						adwRowTrailingIcon(core.Icon{
							SVG:   lucide.Flag(),
							Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextMuted},
						}),
						func() { a.openReportRoom(roomID, isSpace) },
					)))
				}

				if rid := a.detailsRoom.GetUntracked(); rid != "" && a.detailsNavRoom != rid {
					cx.Untrack(func() {
						a.resetDetailsNav()
						a.detailsNavRoom = rid
					})
				}
				hasPage := func(page detailsPage) bool {
					switch page {
					case detailsPageMain:
						return true
					case detailsPageProfile:
						return hasRoomProfilePage
					case detailsPagePermissions:
						return hasPermissionsPage
					case detailsPageStickers:
						return hasStickersSubpage()
					case detailsPageAdvanced:
						return hasAdvancedPage()
					default:
						_, ok := pages[page]
						return ok
					}
				}
				pruneInvalidRoutes := func() {
					if a.detailsNav == nil {
						return
					}
					routes := a.detailsNav.Routes()
					invalid := false
					for _, r := range routes {
						if !hasPage(r) {
							invalid = true
							break
						}
					}
					if !invalid {
						return
					}
					cx.Untrack(func() {
						a.detailsNav.Remove(func(r detailsPage) bool {
							return !hasPage(r)
						})
						if len(a.detailsNav.Routes()) == 0 {
							a.detailsNav.SetRoutes(detailsPageMain)
						}
					})
				}
				cx.Untrack(pruneInvalidRoutes)
				cx.Effect(pruneInvalidRoutes)

				renderPage := func(pageCx *core.Scope, route detailsPage) core.Node {
					switch route {
					case detailsPageMain:
						return core.Scroll{
							TestID:   "room-details-scroll",
							Ref:      &scrollRef,
							Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							OnScroll: ps.onScroll,
							Bar:      appScrollbarMaker(pageCx, uiPt(profileBarHeight)),
							Children: []core.Node{card, detailsPageContent(sections, uiPt(16))},
						}
					case detailsPageProfile:
						if hasRoomProfilePage {
							return a.roomProfileSubpage(pageCx, d.ID, d.IsSpace)
						}
					case detailsPagePermissions:
						if hasPermissionsPage {
							return a.roomPermissionsSubpage(pageCx, d.ID, d.IsSpace)
						}
					case detailsPageStickers:
						if content, ok := pages[detailsPageStickers]; ok && core.Untracked(pageCx, hasStickersSubpage) {
							return a.detailsSubpage(pageCx, detailsPageStickers, d.IsSpace, content)
						}
					case detailsPageAdvanced:
						if content, ok := pages[detailsPageAdvanced]; ok && core.Untracked(pageCx, hasAdvancedPage) {
							return a.detailsSubpage(pageCx, detailsPageAdvanced, d.IsSpace, content)
						}
					default:
						if content, ok := pages[route]; ok {
							return a.detailsSubpage(pageCx, route, d.IsSpace, content)
						}
					}
					return nil
				}

				if a.detailsNav == nil {
					return nil
				}
				return a.detailsNav.Stack(
					core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Position: core.Relative},
					func(pageCx *core.Scope, route detailsPage, _ func() int) base.NavPage {
						return a.detailsNavPage(pageCx, route, d.IsSpace, renderPage(pageCx, route))
					},
				)
			}),
		},
	})
}
