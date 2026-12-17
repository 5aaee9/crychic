// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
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
	if a.matrix != nil {
		details = a.matrix.GetRoomDetails(context.Background(), roomID)
	}
	a.detailsData.Set(details)
	a.detailsPage.Set(page)
	a.detailsRoom.Set(roomID)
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

// openUnjoinedRoomDetails opens the immersive room details card for an
// unjoined room whose metadata is already known (e.g. from space hierarchy).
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
	a.detailsData.Set(d)
	a.detailsPage.Set(detailsPageMain)
	a.detailsRoom.Set(key)
	if matrix.JoinRuleAllowsKnock(d.JoinRule) {
		a.loadUnjoinedMembership(cx, key, d.JoinTarget, d.JoinVia)
	}
}

// loadUnjoinedMembership fills in the user's own membership of the unjoined
// room shown under key, so a pending request to join shows as such. Space
// hierarchy metadata does not carry it.
func (a *App) loadUnjoinedMembership(cx *core.Scope, key id.RoomID, target string, via []string) {
	if a.matrix == nil || cx == nil {
		return
	}
	via = slices.Clone(via)
	svc := a.matrix
	go func() {
		reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		summary, err := svc.GetRoomSummary(reqCtx, target, via)
		if err != nil || summary == nil || summary.Membership == "" {
			return
		}
		cx.Post(func() {
			cur := a.detailsData.GetUntracked()
			if a.detailsRoom.GetUntracked() != key || cur == nil || !cur.Unjoined {
				return
			}
			next := *cur
			next.Membership = summary.Membership
			if next.ID == "" {
				next.ID = summary.ID
			}
			a.detailsData.Set(&next)
		})
	}()
}

// setUnjoinedMembership records the user's own membership of the unjoined
// room shown under key after they knocked on it or withdrew the request.
func (a *App) setUnjoinedMembership(key, roomID id.RoomID, membership event.Membership) {
	cur := a.detailsData.GetUntracked()
	if a.detailsRoom.GetUntracked() != key || cur == nil || !cur.Unjoined {
		return
	}
	next := *cur
	next.Membership = membership
	if next.ID == "" {
		next.ID = roomID
	}
	a.detailsData.Set(&next)
}

// openUnjoinedDetails opens the immersive room details card for an unjoined
// room or space referenced by room ID or alias (e.g. from a pill). If cached
// space hierarchy metadata exists it renders immediately; otherwise it shows
// what is known and enriches in place via GetRoomSummary.
func (a *App) openUnjoinedDetails(cx *core.Scope, target string, via []string) {
	target = strings.TrimSpace(target)
	if target == "" || a.detailsRoom == nil {
		return
	}
	if a.store != nil {
		if ch, ok := a.store.FindSpaceChildRoom(target); ok {
			if len(ch.Via) == 0 && len(via) > 0 {
				ch.Via = via
			}
			a.openUnjoinedRoomDetails(cx, ch)
			return
		}
	}
	var roomID id.RoomID
	var alias id.RoomAlias
	if strings.HasPrefix(target, "!") {
		roomID = id.RoomID(target)
	} else if strings.HasPrefix(target, "#") {
		alias = id.RoomAlias(target)
	}
	d := roomDetailsFromSpaceChild(state.SpaceChildRoom{
		ID:             roomID,
		CanonicalAlias: alias,
		Name:           target,
		Abbr:           state.AbbrFor(target),
		ColorIndex:     state.ColorIndexFor(target),
		Via:            via,
	})
	key := id.RoomID(target)
	a.detailsData.Set(d)
	a.detailsPage.Set(detailsPageMain)
	a.detailsRoom.Set(key)

	getSummary := a.roomSummaryFunc()
	if getSummary == nil || cx == nil {
		return
	}
	go func() {
		reqCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		summary, err := getSummary(reqCtx, target, via)
		if err != nil || summary == nil {
			return
		}
		cx.Post(func() {
			if a.detailsRoom.GetUntracked() != key {
				return
			}
			next := roomDetailsFromSpaceChild(*summary)
			if next.JoinTarget == "" {
				next.JoinTarget = target
			}
			if len(next.JoinVia) == 0 {
				next.JoinVia = slices.Clone(via)
			}
			a.detailsData.Set(next)
		})
	}()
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

// detailsTopic renders a room or space topic under the details header, with
// Markdown and links as in messages.
func (a *App) detailsTopic(cx *core.Scope, topic string) core.Node {
	doc := rewriteDocumentLinks(textview.ParseWith(topic, textview.Options{NoHTML: true}))
	hoveredLink := core.NewSignal(cx, "")
	return a.adwLinkContextMenu(cx, textview.TextView{
		Document: doc,
		CustomSpan: func(c textview.Custom) core.Span {
			return a.linkCustomSpan(cx, c, nil, hoveredLink)
		},
		Selectable:        true,
		OpenLinks:         true,
		Highlighter:       highlight.New(cx),
		CodeBlockMaxLines: messageCodeBlockMaxLines,
		StyleOf: func(part textview.Part) core.Style {
			return a.messageTextViewStyle(part, nil, 1)
		},
	}, hoveredLink)
}

func (a *App) detailsDialog(cx *core.Scope) core.Node {
	// dialogCx outlives the body, which rebuilds whenever the shown details
	// change, so work started from the body that must outlast it posts here.
	dialogCx := cx
	joining := core.NewSignal(cx, false)
	rejoining := core.NewSignal(cx, false)
	// knockOnly is set once joining a knock_restricted room was refused, so
	// the user can ask to join instead.
	knockOnly := core.NewSignal(cx, false)
	knockReason := core.NewSignal(cx, "")
	withdrawing := core.NewSignal(cx, false)
	ps := newProfileScroll(cx)
	// dmBanner is the other person's profile banner in a one-to-one DM.
	dmBanner := core.NewSignal[id.ContentURIString](cx, "")
	// history reads the messages of an unjoined room that anyone may read.
	history := a.newHistoryPreviewController(cx)
	var scrollRef core.Ref

	getDetails := func() *matrix.RoomDetails {
		return a.detailsData.Get()
	}

	liveIdentity := func(d *matrix.RoomDetails) (name, abbr string, avatarMXC id.ContentURIString) {
		if d == nil {
			return "", "", ""
		}
		name, abbr, avatarMXC = d.Name, d.Abbr, d.AvatarMXC
		if d.Unjoined || d.ID == "" || a.store == nil {
			return name, abbr, avatarMXC
		}
		if a.rev != nil {
			_ = a.rev.Get()
		}
		a.store.WithRLock(func(st *state.Store) {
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
	liveTopic := func(d *matrix.RoomDetails) string {
		topic := d.Topic
		if !d.Unjoined && d.ID != "" && a.store != nil {
			_ = a.rev.Get()
			a.store.WithRLock(func(st *state.Store) {
				if r := st.TimelineRoomLocked(d.ID); r != nil && r.Topic != "" {
					topic = r.Topic
				}
			})
		}
		return strings.TrimSpace(topic)
	}

	cx.Effect(func() {
		_ = a.detailsRoom.Get()
		ps.reset()
		joining.Set(false)
		rejoining.Set(false)
		knockOnly.Set(false)
		knockReason.Set("")
		withdrawing.Set(false)
	})
	cx.Effect(func() {
		_ = a.detailsPage.Get()
		ps.reset()
	})
	// dmUser changes only when the DM partner does, so refreshing the room's
	// details keeps the banner on screen.
	dmUser := core.NewMemo(cx, func() id.UserID {
		if d := a.detailsData.Get(); detailsUsesUserBanner(d) {
			return d.DMUserID
		}
		return ""
	})
	cx.Effect(func() {
		uid := dmUser.Get()
		dmBanner.Set(a.knownUserBanner(uid))
		if uid == "" || a.matrix == nil {
			return
		}
		svc := a.matrix
		go func() {
			banner, err := getUserBanner(context.Background(), svc, uid)
			cx.Post(func() {
				if cur := a.detailsData.GetUntracked(); err == nil && cur != nil && cur.DMUserID == uid {
					dmBanner.Set(banner)
				}
			})
		}()
	})

	// knockPending reports whether the user's request to join d waits for an
	// answer.
	knockPending := func(d *matrix.RoomDetails) bool {
		return d != nil && d.Unjoined && d.Membership == event.MembershipKnock
	}
	// knockMode reports whether d takes a request to join instead of a join.
	knockMode := func(d *matrix.RoomDetails) bool {
		if d == nil || !d.Unjoined || d.Membership == event.MembershipInvite || knockPending(d) {
			return false
		}
		return d.JoinRule == event.JoinRuleKnock || (d.JoinRule == event.JoinRuleKnockRestricted && knockOnly.Get())
	}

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
		joining.Set(false)
		rejoining.Set(false)
		withdrawing.Set(false)
		ps.reset()
		a.detailsPage.Set(detailsPageMain)
		a.detailsRoom.Set("")
	}

	joinTarget := func(d *matrix.RoomDetails) string {
		if d.JoinTarget != "" {
			return d.JoinTarget
		}
		if d.CanonicalAlias != "" {
			return string(d.CanonicalAlias)
		}
		return string(d.ID)
	}

	doKnock := func() {
		d := getDetails()
		if !knockMode(d) || a.matrix == nil || joining.Get() {
			return
		}
		target := joinTarget(d)
		if target == "" {
			return
		}
		via := slices.Clone(d.JoinVia)
		key := a.detailsRoom.Get()
		displayName := d.Name
		if displayName == "" {
			displayName = target
		}
		reason := knockReason.Get()
		joining.Set(true)
		svc := a.matrix
		go func() {
			rid, err := svc.KnockRoom(context.Background(), target, via, reason)
			cx.Post(func() {
				joining.Set(false)
				if err != nil {
					a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
					return
				}
				knockReason.Set("")
				a.setUnjoinedMembership(key, rid, event.MembershipKnock)
				a.showToast(locales.DetailsKnockSentToast(cx, displayName))
			})
		}()
	}

	doWithdrawKnock := func() {
		d := getDetails()
		if !knockPending(d) || d.ID == "" || a.matrix == nil || withdrawing.Get() {
			return
		}
		rid := d.ID
		key := a.detailsRoom.Get()
		displayName := d.Name
		withdrawing.Set(true)
		svc := a.matrix
		go func() {
			err := svc.WithdrawKnock(context.Background(), rid)
			cx.Post(func() {
				withdrawing.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.DetailsWithdrawKnockFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				a.setUnjoinedMembership(key, rid, event.MembershipLeave)
				a.showToast(locales.DetailsKnockWithdrawn(cx, displayName))
			})
		}()
	}

	doJoin := func() {
		d := getDetails()
		if d == nil || !d.Unjoined || a.matrix == nil || joining.Get() {
			return
		}
		if knockMode(d) {
			doKnock()
			return
		}
		target := joinTarget(d)
		if target == "" {
			return
		}
		knockRestricted := d.JoinRule == event.JoinRuleKnockRestricted
		via := slices.Clone(d.JoinVia)
		isSpace := d.IsSpace
		displayName := d.Name
		if displayName == "" {
			displayName = target
		}
		joining.Set(true)
		svc := a.matrix
		go func() {
			rid, err := svc.JoinRoom(context.Background(), target, via)
			cx.Post(func() {
				joining.Set(false)
				if err != nil {
					// knock_restricted lets in members of the allowed rooms;
					// everyone else has to ask.
					if knockRestricted && errors.Is(err, mautrix.MForbidden) {
						knockOnly.Set(true)
						a.showToast(locales.DetailsKnockNeeded(cx, displayName))
						return
					}
					a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
					return
				}
				closePopup()
				if isSpace {
					a.navigateSpace(rid)
				} else {
					a.navigateRoom(rid)
				}
				a.showToast(locales.ModalJoinedTarget(cx, displayName))
			})
		}()
	}

	openLeave := func() {
		d := getDetails()
		if d == nil || d.ID == "" {
			return
		}
		rid := d.ID
		closePopup()
		a.leaveRoomTarget.Set(rid)
	}
	openForget := func() {
		d := getDetails()
		if d == nil || d.ID == "" {
			return
		}
		rid := d.ID
		closePopup()
		a.forgetRoomTarget.Set(rid)
	}
	doRejoin := func() {
		d := getDetails()
		if d == nil || d.ID == "" {
			return
		}
		name, _, _ := liveIdentity(d)
		a.rejoinLeftRoom(cx, d.ID, name, d.IsSpace, rejoining, closePopup)
	}

	// joinAction joins an unjoined room, asks to join it, or withdraws the
	// request; the messages page repeats it below the messages.
	joinAction := core.Show{
		When: func() bool {
			d := getDetails()
			return d != nil && d.Unjoined
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return knockPending(getDetails()) },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.DetailsKnockSent(cx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.roles().TextMuted}
								},
							},
							a.adwCompactButtonBusy(cx, func() string { return locales.DetailsWithdrawKnock(cx) }, adwButtonRegular, nil, withdrawing.Get, doWithdrawKnock),
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return a.adwCompactButtonBusy(cx, func() string {
						if knockMode(getDetails()) {
							return locales.DetailsRequestToJoin(cx)
						}
						return locales.ModalJoinButton(cx)
					}, adwButtonSuggested, nil, joining.Get, doJoin)
				},
			}
		},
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
		joinAction,
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.detailsRoom.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		LabelFunc: func() string { return locales.DetailsTitle(cx) },
		Width:     460,
		Height:    570,
		Immersive: true,
		Overlay: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				d := getDetails()
				if d == nil {
					return nil
				}
				return core.Show{
					When: func() bool { return a.detailsPage.Get() == detailsPageMain },
					Then: func(cx *core.Scope) core.Node {
						return a.adwProfileBar(cx, ps.card(detailsBannerCard(d, dmBanner.Get)),
							a.adwAvatar(cx,
								func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
								func() string { _, abbr, _ := liveIdentity(d); return abbr },
								func() int { return d.ColorIndex },
								28, barAvatarRadius(d), 11),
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
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.DetailsUnavailable(cx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13.5, Color: a.roles().TextMuted}
								},
							},
						},
					}
				}

				var memberItems []adwAvatarStackItem
				if a.store != nil {
					a.store.WithRLock(func(st *state.Store) {
						for _, m := range st.Members[d.ID] {
							memberItems = append(memberItems, adwAvatarStackItem{
								Key:        string(m.UserID),
								AvatarMXC:  m.AvatarMXC,
								Abbr:       m.Abbr,
								ColorIndex: m.ColorIndex,
							})
						}
					})
				}

				// A one-to-one DM represents the other person rather than a named
				// room, so it omits the member stack, member count, and room editing.
				memberCount := d.JoinedMembers
				if memberCount == 0 {
					memberCount = len(memberItems)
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
				avatarRadius := profileAvatarSize / 2
				if d.IsSpace {
					avatarRadius = 18
				}
				avatarNode := a.adwAvatar(
					cx,
					func() id.ContentURIString { _, _, mxc := liveIdentity(d); return mxc },
					func() string { _, abbr, _ := liveIdentity(d); return abbr },
					func() int { return d.ColorIndex },
					profileAvatarSize, avatarRadius, 28,
				)

				var primarySub core.Node
				switch {
				case d.CanonicalAlias != "":
					primarySub = a.adwMatrixIDHandle(string(d.CanonicalAlias))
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

				topic := core.NewMemo(cx, func() string { return liveTopic(d) })
				heroMeta := []core.Node{
					a.adwProfileName(func() string { name, _, _ := liveIdentity(d); return name }),
					primarySub,
					// The topic reads as the room's bio, above its members.
					core.Dynamic(func(cx *core.Scope) core.Node {
						if t := topic.Get(); t != "" {
							return a.profileAbout(cx, "details-topic", a.detailsTopic(cx, t))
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
						StyleFunc: func() core.Style {
							// The hover pill bleeds 3pt past the text edge so the
							// stack's first avatar lines up with the text above.
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Margin:       core.Edges{Left: -3, Right: -3},
								Padding:      edgesXY(3, 2),
								CornerRadius: 999,
								Cursor:       core.CursorPointer,
								Hover:        &core.Style{Background: a.roles().Hover},
							}
						},
						Children: []core.Node{
							a.adwAvatarStack(cx, memberItems, d.JoinedMembers, 10, func() core.Color {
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
							Gap:        6,
							MinWidth:   core.Pt(0),
						},
						Children: metaRowChildren,
					})
				}

				cardSpec := detailsBannerCard(d, dmBanner.Get)
				cardSpec.Avatar = avatarNode
				cardSpec.AvatarRadius = avatarRadius
				cardSpec.Meta = heroMeta
				cardSpec.Inset = 16
				cardSpec.OnBanner = func(has bool) {
					if has {
						name, _, _ := liveIdentity(d)
						a.openBannerViewer(cardSpec.Banner(), name)
					}
				}
				cardSpec.Trailing = slices.Clone(roomActions)
				if len(rs.editRows) > 0 {
					pages[detailsPageEdit] = []core.Node{a.adwPreferencesGroupFunc(cx, nil, nil, rs.editRows...)}
					isSpace := d.IsSpace
					cardSpec.Trailing = append(cardSpec.Trailing,
						a.profileEditButton(cx, func() string { return detailsPageEdit.title(cx, isSpace) }, func() {
							a.detailsPage.Set(detailsPageEdit)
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
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, Color: a.roles().Text}
							},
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
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Padding:      edgesXY(12, 10),
								CornerRadius: 10,
								Background:   p.Card,
								BorderWidth:  1,
								BorderColor:  p.Warning,
								Gap:          8,
								AlignItems:   core.AlignStart,
							}
						},
						Children: tombChildren,
					})
				}

				// The room this one was upgraded from.
				if d.Predecessor != "" {
					pred := d.Predecessor
					via := slices.Clone(d.PredecessorVia)
					sections = append(sections, core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Padding:      edgesXY(12, 10),
								CornerRadius: 10,
								Background:   a.roles().Card,
								Gap:          8,
								AlignItems:   core.AlignStart,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.DetailsRoomContinues(cx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.roles().Text}
								},
							},
							a.adwCompactButton(cx, func() string { return locales.DetailsOpenPreviousRoom(cx) }, adwButtonRegular, func() {
								closePopup()
								a.openUpgradeRoom(dialogCx, pred, via)
							}),
						},
					})
				}

				// A request to join can carry a message for the moderators.
				if knockMode(d) {
					sections = append(sections, a.adwPreferencesGroupFunc(cx, nil, nil,
						a.adwEntryRowFunc(cx,
							func() string { return locales.DetailsKnockMessage(cx) },
							func() string { return locales.DetailsKnockMessagePlaceholder(cx) },
							knockReason, false, doKnock),
					))
				}

				// An unjoined room whose history anyone may read shows its
				// messages before the user decides to join.
				if d.Unjoined && !d.IsSpace {
					sections = append(sections, a.historyPreviewRow(cx, history))
				}

				if !d.IsSpace && !d.Unjoined && !isLeft {
					sections = append(sections, a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsTabNotifications(cx) }, nil, a.adwRoomNotifyRows(cx, d.ID)...))
					sections = append(sections, a.adwPreferencesGroupFunc(cx, nil, nil, a.roomMediaPreviewRow(cx, d.ID)))
				}

				// 5. Addresses & Identity (expressive unified list: Primary badge + all addresses copyable + Room/Space ID)
				type addressItem struct {
					alias     id.RoomAlias
					isPrimary bool
				}
				var allAddrs []addressItem
				if d.CanonicalAlias != "" {
					allAddrs = append(allAddrs, addressItem{alias: d.CanonicalAlias, isPrimary: true})
				}
				for _, alt := range d.AltAliases {
					if alt == "" || alt == d.CanonicalAlias {
						continue
					}
					allAddrs = append(allAddrs, addressItem{alias: alt, isPrimary: false})
				}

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
									FontSize:   12.5,
									FontWeight: w,
									Color:      c,
								}
							},
						},
					}
					if item.isPrimary {
						labelNodes = append(labelNodes, core.View{
							StyleFunc: func() core.Style {
								return core.Style{
									Padding:      edgesXY(6, 1),
									CornerRadius: 999,
									Background:   a.roles().Active,
									FlexShrink:   core.NoShrink,
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return locales.DetailsPrimaryBadge(cx) },
									StyleFunc: func() core.Style {
										return core.Style{
											FontSize:   10.5,
											FontWeight: core.FontWeightSemibold,
											Color:      a.roles().TextSecondary,
										}
									},
								},
							},
						})
					}

					actions := make([]core.Node, 0, 3)
					if !item.isPrimary && rs.setPrimaryAlias != nil {
						al := item.alias
						actions = append(actions, a.adwIconButtonFunc(cx, lucide.Star, func() string { return locales.DetailsSetPrimaryAddress(cx) }, nil, func() {
							rs.setPrimaryAlias(al)
						}))
					}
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
							MinHeight:      core.Pt(46),
							Padding:        edgesXY(14, 8),
							Gap:            8,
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
									Gap:        8,
								},
								Children: labelNodes,
							},
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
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
						a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyID(cx) }, nil, func() {
							copyValue(locales.DetailsCopiedID(cx), idStr)
						}),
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
									Gap:            6,
									MaxWidth:       core.Pt(260),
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
				// Inline sections: Tags, Addresses, Sticker Packs (when <= 5), and Technical & Membership Details.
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
						_ = a.rev.Get()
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
				if ga := d.GuestAccess; ga != "" && formatGuestAccessLabel(locales.For(cx), ga) != "" {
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
				var stickerPacks func() []matrix.RoomEmotePackStatus
				hasStickersSubpage := func() bool { return false }
				if a.matrix != nil && !d.Unjoined && !isLeft {
					service := a.matrix
					packList := core.NewMemoFunc(cx, func() []matrix.RoomEmotePackStatus {
						_ = a.rev.Get()
						return service.GetRoomEmotePacks(context.Background(), d.ID)
					}, slices.Equal)
					canWrite := core.NewMemo(cx, func() bool {
						_ = a.rev.Get()
						return service.CanImportImagePack(context.Background(), d.ID)
					})
					stickerPacks = packList.Get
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
									SVG:       lucide.Upload(),
									StyleFunc: func() core.Style { return core.Style{FontSize: 16, Color: a.roles().TextSecondary} },
								})
							})
							packRows = append(packRows, a.adwActionRowFunc(cx, importLabel, nil, indicator, func() { a.pickImagePackImport(cx, request) }))
						}
						for _, pk := range packs {
							pack := pk
							watched := core.NewSignal(cx, pack.Watched)
							toggling := core.NewSignal(cx, false)
							avatarMXC := pack.AvatarMXC
							preview := a.trackMedia(cx, func() matrix.MediaRef {
								return matrix.MediaRef{MXC: avatarMXC, Use: matrix.MediaInline, Size: stickerThumbMaxEdge}
							}, nil)
							packPreview := core.View{
								StyleFunc: func() core.Style {
									bg := core.Transparent
									if preview.Current() == nil {
										bg = a.roles().Hover
									}
									return core.Style{
										Width:          core.Pt(36),
										Height:         core.Pt(36),
										CornerRadius:   8,
										Background:     bg,
										FlexShrink:     core.NoShrink,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									preview.View(mediaViewSpec{
										Fit:   core.Contain,
										Style: core.Style{Width: core.Pt(36), Height: core.Pt(36)},
										Loading: func(*core.Scope) core.Node {
											return nsui.Spinner{
												Size:      14,
												LineWidth: 1.8,
												Tint:      func() core.Color { return a.roles().TextSubtle },
											}
										},
										Failed: a.mediaFailedIcon(18),
										Placeholder: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Sticker(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 18, Color: a.roles().TextMuted}
												},
											}
										},
									}),
								},
							}
							togglePack := func() {
								if toggling.Get() || a.matrix == nil {
									return
								}
								next := !watched.Get()
								toggling.Set(true)
								svc := a.matrix
								go func() {
									err := svc.SetRoomPackWatched(context.Background(), roomID, pack.StateKey, next)
									cx.Post(func() {
										toggling.Set(false)
										if err != nil {
											a.showErrorToast(err, locales.DetailsPackUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
											return
										}
										watched.Set(next)
										if next {
											a.showToast(locales.DetailsPackLoadedToast(cx, pack.Name))
										} else {
											a.showToast(locales.DetailsPackUnloadedToast(cx, pack.Name))
										}
									})
								}()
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
								core.View{Style: core.Style{Direction: core.Row, Gap: 4, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink}, Children: func() []core.Node {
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
													a.imagePackAction.Set(&imagePackAction{room: roomID, pack: pack})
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
									a.imagePackPreview.Set(&imagePackPreviewTarget{roomID: roomID, stateKey: pack.StateKey, name: pack.Name})
								},
							))
						}
						return a.adwPreferencesGroupFunc(cx, title, nil, packRows...)
					}

					sections = append(sections, core.Dynamic(func(cx *core.Scope) core.Node {
						packs, canImport := packList.Get(), canWrite.Get()
						if len(packs) > inlineStickerPackLimit || (len(packs) == 0 && !canImport) {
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
				if d.HasYourRole {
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
				if len(metaRows) > 0 {
					sections = append(sections, a.adwPreferencesGroupFunc(cx, nil, nil, metaRows...))
				}
				hasAdvancedPage := func() bool {
					return d.ID != "" && !d.Unjoined && a.developerMode.Get()
				}
				if d.ID != "" && !d.Unjoined {
					roomID := d.ID
					pages[detailsPageAdvanced] = []core.Node{a.roomSourceRows(cx, roomID)}
				}
				sections = append(sections, core.Dynamic(func(cx *core.Scope) core.Node {
					rows := make([]core.Node, 0, len(staticNavRows)+2)
					rows = append(rows, staticNavRows...)
					if hasStickersSubpage() {
						count := len(stickerPacks())
						rows = append(rows, a.detailsNavRow(cx, detailsPageStickers, func() string { return locales.DetailsPackCount(cx, count) }))
					}
					if hasAdvancedPage() {
						rows = append(rows, a.detailsNavRow(cx, detailsPageAdvanced, nil))
					}
					if len(rows) == 0 {
						return nil
					}
					return a.adwPreferencesGroupFunc(cx, nil, nil, rows...)
				}))
				if d.ID != "" && !isLeft {
					roomID := d.ID
					isSpace := d.IsSpace
					sections = append(sections, a.adwPreferencesGroupFunc(cx, nil, nil, a.adwActionRowFunc(
						cx,
						func() string { return reportRoomLabel(cx, isSpace) },
						nil,
						adwRowTrailingIcon(core.Icon{
							SVG: lucide.Flag(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 16, Color: a.roles().TextMuted}
							},
						}),
						func() { a.openReportRoom(roomID, isSpace) },
					)))
				}

				return core.Dynamic(func(cx *core.Scope) core.Node {
					page := a.detailsPage.Get()
					if page == detailsPageProfile && hasRoomProfilePage {
						return a.roomProfileSubpage(cx, d.ID, d.IsSpace)
					}
					if page == detailsPagePermissions && hasPermissionsPage {
						return a.roomPermissionsSubpage(cx, d.ID, d.IsSpace)
					}
					if page == detailsPageAdvanced && !hasAdvancedPage() {
						page = detailsPageMain
					}
					if page == detailsPageStickers && !hasStickersSubpage() {
						page = detailsPageMain
					}
					if page == detailsPageHistory {
						if h := history.state.Get(); d.Unjoined && h != nil && h.Phase == historyPreviewReady && len(h.Messages) > 0 {
							return a.detailsSubpageWithFooter(cx, page, d.IsSpace, a.historyPreviewPage(cx, history), a.historyPreviewFooter(joinAction))
						}
						page = detailsPageMain
					}
					if content, ok := pages[page]; ok {
						return a.detailsSubpage(cx, page, d.IsSpace, content)
					}
					return core.Scroll{
						Ref:      &scrollRef,
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						OnScroll: ps.onScroll,
						Bar:      appScrollbarTheme(cx, profileBarHeight),
						Children: []core.Node{card, detailsPageContent(sections, 16)},
					}
				})
			}),
		},
	})
}
