// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/mxhtml"
	"crychic/internal/state"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"
)

// detailsBio renders a user's biography using the same rich-text pipeline as
// messages and room topics.
func (a *App) detailsBio(cx *core.Scope, bio matrix.UserBio) core.Node {
	p := a.roles()
	var doc textview.Document
	if strings.TrimSpace(bio.HTML) != "" {
		doc = readableDocumentColors(displayDocument(mxhtml.Parse(bio.HTML)), p.View, p.Text)
	} else {
		doc = displayDocument(textview.ParseWith(bio.PlainText, textview.Options{NoHTML: true}))
	}
	return a.richTextView(cx, richTextViewOptions{
		Document:        doc,
		LinkContextMenu: true,
	})
}

// isSelfUser reports whether uid matches the currently signed-in account.
func (a *App) isSelfUser(uid id.UserID) bool {
	if uid == "" || a.store == nil {
		return false
	}
	var self id.UserID
	a.store.WithRLock(func(st *state.Store) {
		self = st.Account.UserID
	})
	return self != "" && self == uid
}

// mentionUser inserts a Matrix user ID mention into the active composer.
func (a *App) mentionUser(uid id.UserID) {
	if uid == "" {
		return
	}
	cur := a.composer.text.Get()
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	a.composer.text.Set(cur + string(uid) + " ")
}

type directChatAction struct {
	existing id.RoomID
	onStart  func()
	onFinish func(opened bool)
}

func (a *App) startDirectChat(uid id.UserID, action directChatAction) {
	svc := a.matrix
	if uid == "" || svc == nil || a.isSelfUser(uid) {
		return
	}
	if action.existing != "" {
		if action.onFinish != nil {
			action.onFinish(true)
		}
		a.openRoom(action.existing)
		return
	}
	if action.onStart != nil {
		action.onStart()
	}
	go func() {
		rid, err := svc.OpenOrCreateDM(context.Background(), uid)
		a.postToRoot(func(cx *core.Scope) {
			if a.matrix != svc {
				return
			}
			if action.onFinish != nil {
				action.onFinish(err == nil && rid != "")
			}
			if err != nil {
				msg := formatMatrixError(locales.For(cx), err)
				if action.onStart != nil {
					msg = locales.DetailsStartDMFailed(cx, msg)
				}
				a.showErrorToast(err, msg)
			} else if rid != "" {
				a.navigateRoom(rid)
			}
		})
	}()
}

func (a *App) openUserDetails(cx *core.Scope, userID id.UserID, roomID id.RoomID) {
	if userID == "" || a.userDetailsID == nil {
		return
	}
	if a.rightPopup != nil && a.rightPopup.GetUntracked() != "" {
		a.closeMobilePopupInstant(func() { a.rightPopup.Set("") })
	}
	a.userDetailsID.Set(userID)
	if a.matrix == nil {
		a.userDetailsData.Set(nil)
		return
	}
	d := a.matrix.GetUserDetails(context.Background(), userID, roomID)
	a.userDetailsData.Set(d)
}

// refreshVerifiedUser reloads the encryption details of the open user once
// they were verified.
func (a *App) refreshVerifiedUser(cx *core.Scope, verification *core.Memo[state.Verification], encInfo *core.Signal[*matrix.UserEncryptionInfo]) {
	reload := func(uid id.UserID) {
		if a.matrix == nil || uid == "" || a.userDetailsID.GetUntracked() != uid {
			return
		}
		svc := a.matrix
		go func() {
			info, err := svc.GetUserEncryptionInfo(context.Background(), uid)
			cx.Post(func() {
				if err == nil && a.userDetailsID.GetUntracked() == uid {
					encInfo.Set(info)
				}
			})
		}()
	}
	cx.Effect(func() {
		v := verification.Get()
		if v.Phase != state.VerificationVerified {
			return
		}
		reload(v.UserID)
	})
	cx.Effect(func() {
		if a.userEncRefresh == nil || a.userEncRefresh.Get() == 0 {
			return
		}
		reload(a.userDetailsID.GetUntracked())
	})
}

type userProfileSnapshot struct {
	matrix.UserProfile
	userID      id.UserID
	unavailable bool
}

func (a *App) detailsUserIsSelf(uid id.UserID) bool {
	if d := a.userDetailsData.GetUntracked(); d != nil && d.UserID == uid {
		return d.IsSelf
	}
	return a.isSelfUser(uid)
}

func (a *App) watchUserProfile(cx *core.Scope, animateCardUpdate func(id.UserID)) *core.Signal[userProfileSnapshot] {
	profile := core.NewSignal(cx, userProfileSnapshot{})
	mergeRemoteIdentity := func(uid id.UserID, displayName string, avatarMXC id.ContentURIString) {
		d := a.userDetailsData.GetUntracked()
		if d == nil || d.UserID != uid {
			return
		}
		next := *d
		changed := false
		if displayName != "" && (next.DisplayName == "" || next.DisplayName == string(uid)) && next.DisplayName != displayName {
			next.DisplayName = displayName
			next.Abbr = state.AbbrFor(displayName)
			changed = true
		}
		if avatarMXC != "" && next.AvatarMXC == "" {
			next.AvatarMXC = avatarMXC
			changed = true
		}
		if changed {
			a.userDetailsData.Set(&next)
		}
	}

	type target struct {
		userID id.UserID
		roomID id.RoomID
	}
	core.Watch(cx, func() target {
		uid := a.userDetailsID.Get()
		if d := a.userDetailsData.Get(); d != nil && d.UserID == uid {
			return target{userID: uid, roomID: d.RoomID}
		}
		return target{}
	}, func(t target) {
		uid := t.userID
		if uid == "" {
			return
		}
		cached, fresh := a.matrix.CachedUserProfile(uid, t.roomID)
		if _, ok := matrix.ParseTimeZone(cached.TimeZone); !ok {
			cached.TimeZone = ""
			if d := a.userDetailsData.GetUntracked(); d != nil && d.UserID == uid {
				if _, ok := matrix.ParseTimeZone(d.TimeZone); ok {
					cached.TimeZone = d.TimeZone
				}
			}
		}
		if a.detailsUserIsSelf(uid) && a.store != nil {
			a.store.WithRLock(func(st *state.Store) {
				if cached.BannerMXC == "" {
					cached.BannerMXC = st.Account.BannerMXC
				}
				if strings.TrimSpace(cached.Bio.HTML) == "" && strings.TrimSpace(cached.Bio.PlainText) == "" {
					cached.Bio = matrix.UserBio{HTML: st.Account.BioHTML, PlainText: st.Account.Bio, EditSource: st.Account.Bio}
				}
				if cached.Pronouns == "" {
					cached.Pronouns = st.Account.Pronouns
				}
			})
		}
		profile.Set(userProfileSnapshot{UserProfile: cached, userID: uid})
		mergeRemoteIdentity(uid, cached.DisplayName, cached.AvatarMXC)

		fetch := a.getUserProfileFn
		if fetch == nil && a.matrix != nil {
			fetch = a.matrix.GetUserProfile
		}
		if fresh || fetch == nil {
			return
		}
		// Watch cancels this generation even when the same user is reopened.
		generation := cx.Context()
		ctx, cancel := context.WithTimeout(generation, 3*time.Second)
		go func() {
			defer cancel()
			next, err := fetch(ctx, uid, t.roomID)
			cx.Post(func() {
				if generation.Err() != nil || a.userDetailsID.GetUntracked() != uid {
					return
				}
				prev := profile.GetUntracked()
				if err != nil {
					if !errors.Is(err, mxerr.ErrClientUnavailable) {
						animateCardUpdate(uid)
						prev.unavailable = true
						profile.Set(prev)
					}
					return
				}
				if _, ok := matrix.ParseTimeZone(next.TimeZone); !ok {
					next.TimeZone = ""
				}
				if prev.Bio.HTML != next.Bio.HTML || prev.Bio.PlainText != next.Bio.PlainText ||
					(prev.TimeZone == "") != (next.TimeZone == "") {
					animateCardUpdate(uid)
				}
				profile.Set(userProfileSnapshot{UserProfile: next, userID: uid})
				mergeRemoteIdentity(uid, next.DisplayName, next.AvatarMXC)
			})
		}()
	})
	return profile
}

func (a *App) userDetailsDialog(cx *core.Scope) core.Node {
	startingDM := core.NewSignal(cx, false)
	encInfo := core.NewSignal[*matrix.UserEncryptionInfo](cx, nil)
	encUser := core.NewSignal[id.UserID](cx, "")
	encLoading := core.NewSignal(cx, false)
	mutualRooms := core.NewSignal[*matrix.MutualRoomsResult](cx, nil)
	mutualUser := core.NewSignal[id.UserID](cx, "")
	mutualLoading := core.NewSignal(cx, false)
	mutualErr := core.NewSignal(cx, false)
	mutualExpanded := core.NewSignal(cx, false)
	clockNow := core.NewSignal(cx, a.now())
	verifyingUser := core.NewSignal(cx, false)
	a.refreshVerifiedUser(cx, a.verificationMemo(cx), encInfo)
	// Uses the dialog's scope: the encryption section is rebuilt, dropping its
	// posts, whenever the user's details reload.
	verifyUser := func(uid id.UserID) {
		if verifyingUser.Get() || a.matrix == nil {
			return
		}
		verifyingUser.Set(true)
		svc := a.matrix
		go func() {
			err := svc.VerifyUser(context.Background(), uid)
			cx.Post(func() {
				verifyingUser.Set(false)
				if err != nil {
					a.showErrorToast(err, locales.DeviceVerifyFailed(cx, formatMatrixError(locales.For(cx), err)))
				}
			})
		}()
	}
	masterKeyExpanded := core.NewSignal(cx, false)
	devicesExpanded := core.NewSignal(cx, false)
	ps := newProfileScroll(cx)
	encSpinnerVisible := delayedIndicator(cx, encLoading.Get)
	mutualSpinnerVisible := delayedIndicator(cx, mutualLoading.Get)
	var scrollRef core.Ref
	var mutualCancel context.CancelFunc
	animateCardUpdate := func(uid id.UserID) {
		if a.userDetailsID.GetUntracked() != uid || ps.offset.GetUntracked() > 0 || cx.Env().ReduceMotion() {
			return
		}
		cx.AnimateLayout(motionSurfaceLayoutAnim())
	}
	profile := a.watchUserProfile(cx, animateCardUpdate)
	userBanner := func() id.ContentURIString { return profile.Get().BannerMXC }

	getUser := func() *matrix.UserDetails {
		return a.userDetailsData.Get()
	}

	hasMutualRoomsSource := func() bool {
		return a.mutualRoomsFn != nil || a.matrix != nil
	}

	fetchMutualRooms := func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
		if a.mutualRoomsFn != nil {
			return a.mutualRoomsFn(ctx, uid)
		}
		if a.matrix != nil {
			return a.matrix.GetMutualRooms(ctx, uid)
		}
		return nil, nil
	}

	cancelMutualFetch := func() {
		if mutualCancel != nil {
			mutualCancel()
			mutualCancel = nil
		}
	}

	effectiveUserTZ := func() string {
		snapshot := profile.Get()
		if d := getUser(); d != nil && snapshot.userID != d.UserID {
			return d.TimeZone
		}
		return snapshot.TimeZone
	}

	effectiveUserPronouns := func() string {
		snapshot := profile.Get()
		if d := getUser(); d == nil || snapshot.userID != d.UserID {
			return ""
		}
		return matrix.CleanPronounsSummary(snapshot.Pronouns)
	}

	needsFresh := false
	cx.Effect(func() {
		uid := a.userDetailsID.Get()
		if uid == "" {
			// Keep displayed state intact while the dialog fades out; reset on
			// next open so the scrolled card does not jump back to the top.
			cancelMutualFetch()
			needsFresh = true
			return
		}
		if needsFresh {
			needsFresh = false
			startingDM.Set(false)
			mutualExpanded.Set(false)
			encUser.Set("")
			mutualUser.Set("")
		}
		ps.reset()
		masterKeyExpanded.Set(false)
		devicesExpanded.Set(false)

		if a.matrix == nil && a.getUserEncryptionInfoFn == nil {
			encInfo.Set(nil)
			encUser.Set("")
			encLoading.Set(false)
		} else if encUser.GetUntracked() != uid {
			encUser.Set(uid)
			encInfo.Set(nil)
			encLoading.Set(true)
			if a.matrix != nil {
				go a.matrix.Presence().FetchUser(context.Background(), uid)
			}
			fetchEnc := a.getUserEncryptionInfoFn
			if fetchEnc == nil && a.matrix != nil {
				svc := a.matrix
				fetchEnc = svc.GetUserEncryptionInfo
			}
			go func() {
				info, err := fetchEnc(context.Background(), uid)
				cx.Post(func() {
					if a.userDetailsID.GetUntracked() == uid {
						if err == nil && info != nil {
							animateCardUpdate(uid)
							encInfo.Set(info)
						}
						encLoading.Set(false)
					}
				})
			}()
		}

		if !hasMutualRoomsSource() || a.detailsUserIsSelf(uid) {
			cancelMutualFetch()
			mutualRooms.Set(nil)
			mutualUser.Set("")
			mutualLoading.Set(false)
			mutualErr.Set(false)
			mutualExpanded.Set(false)
		} else if mutualUser.GetUntracked() != uid {
			cancelMutualFetch()
			mutualUser.Set(uid)
			mutualErr.Set(false)
			mutualExpanded.Set(false)

			var cached *matrix.MutualRoomsResult
			var fresh bool
			if a.mutualRoomsFn == nil && a.matrix != nil {
				cached, fresh = a.matrix.CachedMutualRooms(uid)
			}
			if cached != nil {
				mutualRooms.Set(cached)
				mutualLoading.Set(false)
			} else {
				mutualRooms.Set(nil)
				mutualLoading.Set(true)
			}
			if !fresh {
				hasCached := cached != nil
				reqCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				mutualCancel = cancel
				go func() {
					res, err := fetchMutualRooms(reqCtx, uid)
					cancel()
					cx.Post(func() {
						if a.userDetailsID.GetUntracked() == uid && mutualUser.GetUntracked() == uid {
							mutualLoading.Set(false)
							if err != nil {
								if !hasCached {
									mutualErr.Set(true)
									mutualRooms.Set(nil)
								}
							} else {
								if res == nil {
									res = &matrix.MutualRoomsResult{}
								}
								prev := mutualRooms.GetUntracked()
								prevRows := 1
								if prev != nil && len(prev.Rooms) > 1 {
									prevRows = min(len(prev.Rooms), 5)
								}
								nextRows := 1
								if len(res.Rooms) > 1 {
									nextRows = min(len(res.Rooms), 5)
								}
								if prevRows != nextRows {
									animateCardUpdate(uid)
								}
								mutualErr.Set(false)
								mutualRooms.Set(res)
							}
						}
					})
				}()
			}
		}
	})

	cx.Effect(func() {
		if a.userDetailsID.Get() == "" {
			return
		}
		if _, ok := matrix.ParseTimeZone(effectiveUserTZ()); !ok {
			return
		}
		now := a.now()
		clockNow.Set(now)
		var stop func() bool
		var schedule func(time.Time)
		schedule = func(cur time.Time) {
			rem := time.Minute - time.Duration(cur.Second())*time.Second - time.Duration(cur.Nanosecond())
			if rem < time.Second {
				rem = time.Minute
			}
			stop = cx.AfterFunc(rem, func() {
				next := a.now()
				clockNow.Set(next)
				schedule(next)
			})
		}
		schedule(now)
		cx.Cleanup(func() {
			if stop != nil {
				stop()
			}
		})
	})

	closePopup := func() {
		cancelMutualFetch()
		a.userDetailsID.Set("")
	}

	mentionUser := func() {
		d := getUser()
		if d == nil {
			return
		}
		a.mentionUser(d.UserID)
		closePopup()
	}

	openDM := func() {
		d := getUser()
		if d == nil || d.IsSelf || startingDM.Get() {
			return
		}
		a.startDirectChat(d.UserID, directChatAction{
			existing: d.ExistingDM,
			onStart:  func() { startingDM.Set(true) },
			onFinish: func(opened bool) {
				startingDM.Set(false)
				if opened && a.userDetailsID.GetUntracked() == d.UserID {
					closePopup()
				}
			},
		})
	}

	// Actions sit right of the avatar, below the banner.
	userActions := []core.Node{
		core.Show{
			When: func() bool { return a.selectedRoom.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButton(cx, func() string { return locales.UserMention(cx) }, adwButtonRegular, mentionUser)
			},
		},
		core.Show{
			When: func() bool {
				d := getUser()
				return d != nil && !d.IsSelf
			},
			Then: func(cx *core.Scope) core.Node {
				return a.adwCompactButtonBusy(cx, func() string {
					if d := getUser(); d != nil && d.ExistingDM != "" {
						return locales.DetailsDirectMessage(cx)
					}
					return locales.DetailsStartDirectChat(cx)
				}, adwButtonSuggested, nil, startingDM.Get, openDM)
			},
		},
		core.Show{
			When: func() bool {
				d := getUser()
				return d != nil && d.IsSelf
			},
			Then: func(cx *core.Scope) core.Node {
				return a.profileEditButton(cx, func() string { return locales.SidebarEditProfile(cx) }, func() {
					closePopup()
					a.openSettingsTab("profile")
				})
			},
		},
	}

	popup := a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.userDetailsID.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		LabelFunc:        func() string { return locales.UserDetails(cx) },
		Width:            uiPt(420),
		Height:           uiPt(520),
		Immersive:        true,
		MobileFullScreen: true,
		Overlay: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				d := getUser()
				if d == nil {
					return nil
				}
				return a.adwProfileBar(cx, ps.card(profileCard{Banner: userBanner, Seed: string(d.UserID)}),
					a.adwAvatar(cx, func() id.ContentURIString { return d.AvatarMXC }, func() string { return d.Abbr }, func() int { return d.ColorIndex }, uiPt(28), uiPt(999), uiPt(11)),
					func() string { return d.DisplayName },
					func() { scrollRef.ScrollTo(core.Point{Y: 0}, true) })
			}),
		},
		Body: []core.Node{
			core.Scroll{
				TestID:   "user-details-scroll",
				Ref:      &scrollRef,
				Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				OnScroll: ps.onScroll,
				Bar:      appScrollbarMaker(cx, uiPt(profileBarHeight)),
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						d := getUser()
						if d == nil {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(24)), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.DetailsUserUnavailable(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextMuted}
										},
									},
								},
							}
						}

						uid := d.UserID
						name := state.NameBesideUserID(d.DisplayName, uid)
						nameShown := func() bool { return name != "" && name != string(uid) }
						heroMeta := []core.Node{
							core.Show{
								When: nameShown,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											Wrap:       core.Wrap,
											AlignItems: core.AlignCenter,
											ColumnGap:  uiPt(6),
											RowGap:     uiPt(2),
											MinWidth:   core.Pt(0),
										},
										Children: []core.Node{
											core.View{
												TestID:   "profile-name",
												Style:    core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{a.adwProfileName(func() string { return name })},
											},
											a.adwProfilePronouns(func() string { return effectiveUserPronouns() }),
										},
									}
								},
							},
							core.Show{
								When: func() bool { return !nameShown() && effectiveUserPronouns() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:    core.Style{MinWidth: core.Pt(0)},
										Children: []core.Node{a.adwProfilePronouns(func() string { return effectiveUserPronouns() })},
									}
								},
							},
							a.adwProfileAddressLine(
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(2), MinWidth: core.Pt(0)},
									Children: []core.Node{
										a.adwMatrixIDHandle(string(uid)),
										a.shareQRButton(cx, func() *shareQR {
											return userShareQR(uid, name, shareQRAvatar{MXC: d.AvatarMXC, Abbr: d.Abbr, ColorIndex: d.ColorIndex})
										}),
										a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyUserID(cx) }, nil, func() {
											cx.SetClipboard(string(uid))
											a.showToast(locales.UserCopiedID(cx))
										}),
									},
								},
								a.adwProfilePresence(a.userPresenceLabel(cx, uid), a.userPresenceDot(uid)),
							),
							core.Show{
								When: func() bool {
									return profile.Get().unavailable && !d.InRoom && d.DisplayName == string(d.UserID) && d.AvatarMXC == ""
								},
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "user-details-profile-unavailable",
										ContentFunc: func() string { return locales.DetailsProfileUnavailable(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									b := profile.Get().Bio
									return strings.TrimSpace(b.HTML) != "" || strings.TrimSpace(b.PlainText) != ""
								},
								Then: func(cx *core.Scope) core.Node {
									return a.profileAbout(cx, "user-details-bio", core.Dynamic(func(cx *core.Scope) core.Node {
										return a.detailsBio(cx, profile.Get().Bio)
									}))
								},
							},
							a.adwProfileStatusLine(
								func() string { return a.userStatusMessage(uid) },
							),
						}

						hasValidTZ := core.NewMemo(cx, func() bool {
							_, ok := matrix.ParseTimeZone(effectiveUserTZ())
							return ok
						})

						displayName := d.DisplayName
						cardSpec := profileCard{
							Banner: userBanner,
							Seed:   string(uid),
							Avatar: a.adwAvatar(
								cx,
								func() id.ContentURIString { return d.AvatarMXC },
								func() string { return d.Abbr },
								func() int { return d.ColorIndex },
								uiPt(profileAvatarSize), uiPt(999), uiPt(28),
							),
							AvatarRadius: uiPt(profileAvatarSize / 2),
							Meta:         heroMeta,
							Inset:        uiPt(16),
							Trailing:     userActions,
							OnBanner: func(has bool) {
								if has {
									a.openBannerViewer(profile.GetUntracked().BannerMXC, displayName)
								}
							},
						}
						if avatarMXC := d.AvatarMXC; avatarMXC != "" {
							cardSpec.OnAvatar = func(ref *core.Ref, inset, radius core.Points) {
								a.openAvatarViewer(cx, avatarMXC, displayName, ref, inset, radius)
							}
							cardSpec.AvatarTooltip = func() string { return locales.DetailsViewAvatar(cx) }
						}
						card := a.adwProfileCard(cx, ps.card(cardSpec))
						var manageDMRoomID id.RoomID
						if d.RoomID != "" && !d.IsSelf && a.store != nil {
							a.store.WithRLock(func(st *state.Store) {
								if r := st.TimelineRoomLocked(d.RoomID); r != nil && r.IsDirect() && r.DMUserID == d.UserID {
									manageDMRoomID = r.ID
								}
							})
						}

						var groups []core.Node
						if a.matrix != nil || a.getUserEncryptionInfoFn != nil {
							groups = append(groups, core.Show{
								When: func() bool {
									enc := encInfo.Get()
									return enc != nil && enc.KeyChanged
								},
								Then: func(cx *core.Scope) core.Node {
									uid := d.UserID
									name := displayName
									actions := make([]core.Node, 0, 2)
									if !a.isSelfUser(uid) && a.matrix != nil {
										actions = append(actions, a.adwCompactButtonBusy(cx, func() string { return locales.DetailsVerifyUser(cx) }, adwButtonRegular, nil, verifyingUser.Get, func() {
											verifyUser(uid)
										}))
									}
									actions = append(actions, withTestID(
										a.adwCompactButton(cx, func() string { return locales.DetailsTrustNewKey(cx) }, adwButtonDestructive, func() {
											enc := encInfo.GetUntracked()
											if enc == nil {
												return
											}
											a.trustNewKeyTarget.Set(&trustNewKeyRequest{
												userID:      uid,
												displayName: name,
												masterKey:   enc.MasterKey,
												onUpdated: func(updated *matrix.UserEncryptionInfo) {
													if a.userDetailsID.GetUntracked() == uid {
														encInfo.Set(updated)
													}
												},
											})
										}),
										"user-details-trust-new-key",
									))
									return core.View{
										TestID: "user-details-key-changed-banner",
										StyleFunc: func() core.Style {
											p := a.roles()
											return core.Style{
												Padding:      edgesXY(uiPt(12), uiPt(10)),
												CornerRadius: uiPt(10),
												Background:   p.Card,
												BorderWidth:  1,
												BorderColor:  p.Danger,
												Gap:          uiPt(8),
											}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8)},
												Children: []core.Node{
													core.Icon{
														SVG: lucide.ShieldAlert(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(16), Color: a.roles().Danger, FlexShrink: core.NoShrink}
														},
													},
													core.Text{
														ContentFunc: func() string { return locales.DetailsIdentityKeyChangedTitle(cx) },
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string { return locales.DetailsIdentityKeyChangedDesc(cx) },
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(12.5), LineHeight: uiPt(18), Color: a.roles().TextSecondary}
												},
											},
											core.View{
												Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: uiPt(8)},
												Children: actions,
											},
										},
									}
								},
							})
						}
						if manageDMRoomID != "" {
							dmRoom := manageDMRoomID
							dmUserName := displayName
							manageRow := withTestID(
								a.adwActionRowFunc(cx,
									func() string { return locales.DetailsManageRoomWith(cx, dmUserName) },
									nil,
									a.adwChevronIcon(),
									func() {
										closePopup()
										a.openDetails(cx, dmRoom)
									},
								),
								"user-details-manage-dm-room",
							)
							groups = append(groups, a.adwPreferencesGroupFunc(cx, nil, nil, manageRow))
						}
						groups = append(groups, core.Dynamic(func(cx *core.Scope) core.Node {
							var profileRows []core.Node
							if d.HasRoomRole {
								pl, isCreator, isMuted := d.PowerLevel, d.IsCreator, d.IsMuted
								profileRows = append(profileRows, a.adwActionRowFunc(cx, func() string { return locales.DetailsRoleInRoom(cx) }, func() string { return formatUserRoomRole(locales.For(cx), pl, isCreator, isMuted) }, nil, nil))
							}
							if hasValidTZ.Get() {
								profileRows = append(profileRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.DetailsLocalTime(cx) },
									func() string {
										_, zoneText, ok := formatUserLocalTime(locales.For(cx), effectiveUserTZ(), clockNow.Get())
										if !ok {
											return ""
										}
										return zoneText
									},
									core.Text{
										TestID: "user-details-local-time",
										ContentFunc: func() string {
											clockText, _, ok := formatUserLocalTime(locales.For(cx), effectiveUserTZ(), clockNow.Get())
											if !ok {
												return ""
											}
											return clockText
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(14),
												FontWeight: core.FontWeightSemibold,
												Color:      a.roles().Text,
												FlexShrink: core.NoShrink,
											}
										},
									},
									nil,
								))
							}
							if a.canShowProperties() {
								profileRows = append(profileRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.UserProperties(cx) },
									nil,
									a.adwChevronIcon(),
									func() {
										closePopup()
										a.openUserProperties(uid)
									},
								))
							}
							if len(profileRows) == 0 {
								return nil
							}
							return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsTabProfile(cx) }, nil, profileRows...)
						}))

						// Mutual rooms section (MSC2666 / Matrix v1.19) for non-self users.
						if !d.IsSelf && hasMutualRoomsSource() {
							const maxVisibleMutualRooms = 5
							groups = append(groups, core.Dynamic(func(cx *core.Scope) core.Node {
								loading := mutualLoading.Get()
								hasErr := mutualErr.Get()
								res := mutualRooms.Get()

								// Keep a single 52pt placeholder row for loading/empty/error so the
								// group header and row height never jump during async transitions.
								statusRow := func(label func() string, trailing core.Node) core.Node {
									children := []core.Node{
										core.Text{
											ContentFunc: label,
											MaxLines:    1,
											StyleFunc: func() core.Style {
												return core.Style{
													FlexGrow:   1,
													FlexShrink: core.Shrink(1),
													FlexBasis:  core.Pt(0),
													MinWidth:   core.Pt(0),
													FontSize:   uiPt(13),
													Color:      a.roles().TextMuted,
												}
											},
										},
									}
									if trailing != nil {
										children = append(children, trailing)
									}
									return core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											MinHeight:      core.Pt(uiPt(52)),
											Padding:        edgesXY(uiPt(14), uiPt(10)),
											Gap:            uiPt(12),
										},
										Children: children,
									}
								}

								if loading || (res == nil && !hasErr) {
									return a.adwPreferencesGroupFunc(
										cx,
										func() string { return locales.DetailsMutualRooms(cx) },
										nil,
										statusRow(
											func() string { return locales.DetailsMutualRoomsLoading(cx) },
											core.Show{
												When: mutualSpinnerVisible,
												Then: func(cx *core.Scope) core.Node {
													return adwRowTrailingIcon(nsui.Spinner{
														Size:      uiPt(15),
														LineWidth: uiPt(2),
														Tint:      func() core.Color { return a.roles().Accent },
													})
												},
											},
										),
									)
								}
								if hasErr {
									return a.adwPreferencesGroupFunc(
										cx,
										func() string { return locales.DetailsMutualRooms(cx) },
										nil,
										statusRow(func() string { return locales.DetailsMutualRoomsLoadFailed(cx) }, nil),
									)
								}
								if len(res.Rooms) == 0 {
									return a.adwPreferencesGroupFunc(
										cx,
										func() string { return locales.DetailsMutualRooms(cx) },
										nil,
										statusRow(func() string { return locales.DetailsMutualRoomsEmpty(cx) }, nil),
									)
								}

								totalCount := len(res.Rooms)
								if res.TotalCount > totalCount {
									totalCount = res.TotalCount
								}
								expanded := mutualExpanded.Get()
								showCount := len(res.Rooms)
								if !expanded && showCount > maxVisibleMutualRooms {
									showCount = maxVisibleMutualRooms
								}

								mutualRows := make([]core.Node, 0, showCount+1)
								for i := range showCount {
									room := res.Rooms[i]
									rid := room.RoomID
									roomName := room.Name
									roomAbbr := room.Abbr
									roomMXC := room.AvatarMXC
									roomColor := room.ColorIndex
									mutualRows = append(mutualRows, core.View{
										TestID: "mutual-room-row-" + string(rid),
										Role:   core.RoleButton,
										OnPress: func(core.PressEvent) {
											closePopup()
											a.openRoom(rid)
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifySpaceBetween,
												MinHeight:      core.Pt(uiPt(52)),
												Padding:        edgesXY(uiPt(14), uiPt(10)),
												Gap:            uiPt(12),
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{FlexShrink: core.NoShrink},
												Children: []core.Node{
													a.adwAvatar(
														cx,
														func() id.ContentURIString { return roomMXC },
														func() string { return roomAbbr },
														func() int { return roomColor },
														uiPt(32), uiPt(999), uiPt(12),
													),
												},
											},
											core.Text{
												Content:  roomName,
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow:   1,
														FlexShrink: core.Shrink(1),
														FlexBasis:  core.Pt(0),
														MinWidth:   core.Pt(0),
														FontSize:   uiPt(14),
														FontWeight: core.FontWeightMedium,
														Color:      a.roles().Text,
													}
												},
											},
											adwRowTrailingIcon(core.Icon{
												SVG: lucide.ChevronRight(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(15), Color: a.roles().TextMuted}
												},
											}),
										},
									})
								}

								if len(res.Rooms) > maxVisibleMutualRooms {
									chevron := lucide.ChevronDown()
									if expanded {
										chevron = lucide.ChevronUp()
									}
									remainingStr := strconv.Itoa(totalCount - maxVisibleMutualRooms)
									toggleTitle := func() string {
										if expanded {
											return locales.DetailsMutualRoomsShowFewer(cx)
										}
										return locales.DetailsMutualRoomsShowAll(cx, remainingStr)
									}
									mutualRows = append(mutualRows, core.View{
										TestID: "mutual-rooms-toggle",
										Role:   core.RoleButton,
										OnPress: func(core.PressEvent) {
											mutualExpanded.Set(!mutualExpanded.GetUntracked())
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifySpaceBetween,
												Height:         core.Pt(uiPt(40)),
												Padding:        edgesXY(uiPt(14), 0),
												Cursor:         core.CursorPointer,
												Hover:          &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: toggleTitle,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightMedium, Color: a.roles().TextMuted}
												},
											},
											adwRowTrailingIcon(core.Icon{
												SVG: chevron,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(15), Color: a.roles().TextMuted}
												},
											}),
										},
									})
								}

								countStr := strconv.Itoa(totalCount)
								return a.adwPreferencesGroupFunc(
									cx,
									func() string { return locales.DetailsMutualRoomsCount(cx, countStr) },
									nil,
									mutualRows...,
								)
							}))
						}

						// Power-level gated moderation controls when viewing another user in a room context.
						if d.RoomID != "" && !d.IsSelf && a.matrix != nil {
							caps := a.roomModerationCaps(d.RoomID)
							var modRows []core.Node
							if d.InRoom && !d.IsCreator && caps.CanChangeUserLevel(d.PowerLevel) {
								roleBusy := core.NewSignal(cx, false)
								muteBusy := core.NewSignal(cx, false)

								applyLevel := func(newLevel int, roleLabel string) {
									if roleBusy.Get() || a.matrix == nil || newLevel == d.PowerLevel {
										return
									}
									if !caps.OwnIsCreator && newLevel == caps.OwnPowerLevel {
										a.openPowerLevelDialog(d.RoomID, d.UserID, d.DisplayName, d.PowerLevel, newLevel, false)
										return
									}
									roleBusy.Set(true)
									rid, uid, name := d.RoomID, d.UserID, d.DisplayName
									svc := a.matrix
									go func() {
										err := svc.SetMemberPowerLevel(context.Background(), rid, uid, newLevel)
										cx.Post(func() {
											roleBusy.Set(false)
											if err != nil {
												a.showErrorToast(err, locales.DetailsRoleUpdateFailed(cx, formatMatrixError(locales.For(cx), err)))
												return
											}
											if roleLabel != "" {
												a.showToast(locales.DetailsRoleUpdated(cx, name, roleLabel))
											} else {
												a.showToast(locales.DetailsPowerLevelUpdated(cx, name, strconv.Itoa(newLevel)))
											}
											a.userDetailsData.Set(a.matrix.GetUserDetails(context.Background(), uid, rid))
										})
									}()
								}

								type roleChoice struct {
									label func(*core.Scope) string
									level int
								}
								choices := []roleChoice{
									{label: locales.DetailsRoleMember, level: 0},
									{label: locales.DetailsRoleModerator, level: 50},
									{label: locales.DetailsRoleAdmin, level: 100},
								}
								opts := make([]adwToggleOption, 0, len(choices))
								for _, ch := range choices {
									choice := ch
									if !caps.OwnIsCreator && choice.level > caps.OwnPowerLevel {
										continue
									}
									opts = append(opts, adwToggleOption{
										LabelFunc: func() string { return choice.label(cx) },
										Active:    func() bool { return d.PowerLevel == choice.level },
										OnPress:   func() { applyLevel(choice.level, choice.label(cx)) },
									})
								}
								modRows = append(modRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.DetailsRoleLabel(cx) },
									nil,
									a.adwInlineToggleGroup(cx, func() string { return locales.DetailsRoleLabel(cx) }, opts...),
									nil,
								))

								curLvl := d.PowerLevel
								modRows = append(modRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.DetailsPowerLevelLabel(cx) },
									func() string { return strconv.Itoa(curLvl) },
									a.adwChevronIcon(),
									func() {
										a.openPowerLevelDialog(d.RoomID, d.UserID, d.DisplayName, d.PowerLevel, d.PowerLevel, false)
									},
								))

								muted := d.IsMuted
								modRows = append(modRows, a.adwActionRowFunc(
									cx,
									func() string {
										if muted {
											return locales.UserUnmuteInRoom(cx)
										}
										return locales.UserMuteInRoom(cx)
									},
									func() string {
										if muted {
											return locales.DetailsUnmuteDesc(cx)
										}
										return locales.DetailsMuteDesc(cx)
									},
									core.View{
										Style: core.Style{Width: core.Pt(uiPt(24)), Height: core.Pt(uiPt(24)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
										Children: []core.Node{
											core.Show{
												When: muteBusy.Get,
												Then: func(cx *core.Scope) core.Node {
													return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
												},
												Else: func(cx *core.Scope) core.Node {
													svg := lucide.MessageSquareOff()
													if muted {
														svg = lucide.MessageSquare()
													}
													return core.Icon{
														SVG: svg,
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
														},
													}
												},
											},
										},
									},
									func() {
										if muteBusy.Get() {
											return
										}
										muteBusy.Set(true)
										a.muteOrUnmuteMember(cx, d.RoomID, d.UserID, d.DisplayName, !muted, func() { muteBusy.Set(false) })
									},
								))
							}
							if d.InRoom && caps.CanKickUser(d.PowerLevel) {
								modRows = append(modRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.UserKickFromRoom(cx) },
									func() string { return locales.DetailsKickDesc(cx) },
									adwRowTrailingIcon(core.Icon{
										SVG: lucide.UserMinus(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().Danger}
										},
									}),
									func() { a.openModerationConfirm(d.RoomID, d.UserID, d.DisplayName, "kick") },
								))
							}
							if !d.IsBanned && caps.CanBanUser(d.PowerLevel) {
								modRows = append(modRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.UserBanFromRoom(cx) },
									func() string { return locales.DetailsBanDesc(cx) },
									adwRowTrailingIcon(core.Icon{
										SVG: lucide.Ban(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().Danger}
										},
									}),
									func() { a.openModerationConfirm(d.RoomID, d.UserID, d.DisplayName, "ban") },
								))
							}
							if len(modRows) > 0 {
								groups = append(groups, a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsModeration(cx) }, nil, modRows...))
							}
						}

						// Encryption & TOFU security section
						if a.matrix != nil || a.getUserEncryptionInfoFn != nil {
							groups = append(groups, core.Dynamic(func(cx *core.Scope) core.Node {
								if encLoading.Get() {
									if !encSpinnerVisible() {
										return core.View{}
									}
									return a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsEncryptionSecurity(cx) }, nil,
										a.adwActionRowFunc(cx, func() string { return locales.DetailsVerificationStatus(cx) }, func() string { return locales.DetailsCheckingDevices(cx) },
											adwRowTrailingIcon(nsui.Spinner{
												Size:      uiPt(15),
												LineWidth: uiPt(2),
												Tint:      func() core.Color { return a.roles().Accent },
											}), nil),
									)
								}
								enc := encInfo.Get()
								if enc == nil {
									return core.View{}
								}
								var secRows []core.Node
								secRows = append(secRows, a.adwActionRowFunc(
									cx,
									func() string { return locales.DetailsIdentityStatus(cx) },
									func() string {
										switch {
										case enc.KeyChanged:
											return locales.DetailsIdentityKeyChanged(cx)
										case enc.UserTrusted:
											return locales.TrustVerified(cx)
										case enc.MasterKey != "":
											return locales.TrustTOFU(cx)
										default:
											return locales.TrustUnverified(cx)
										}
									},
									adwRowTrailingIcon(core.Icon{
										TestID: "user-details-identity-icon",
										SVG: func() *core.SVG {
											if enc.KeyChanged {
												return lucide.ShieldAlert()
											}
											if enc.UserTrusted {
												return lucide.ShieldCheck()
											}
											return lucide.Shield()
										}(),
										StyleFunc: func() core.Style {
											p := a.roles()
											c := p.TextMuted
											if enc.KeyChanged {
												c = p.Danger
											} else if enc.UserTrusted {
												c = p.Success
											} else if enc.MasterKey != "" {
												c = p.TextSecondary
											}
											return core.Style{FontSize: uiPt(16), Color: c}
										},
									}),
									nil,
								))
								if !enc.UserTrusted && !a.isSelfUser(d.UserID) {
									uid := d.UserID
									secRows = append(secRows, a.adwActionRowFunc(
										cx,
										func() string { return locales.DetailsVerifyUser(cx) },
										func() string { return locales.DetailsVerifyUserDesc(cx) },
										a.adwCompactButtonBusy(cx, func() string { return locales.VerifyAction(cx) }, adwButtonRegular, nil, verifyingUser.Get, func() { verifyUser(uid) }),
										nil,
									))
								}
								if enc.MasterKey != "" {
									mk := enc.MasterKey
									expanded := masterKeyExpanded.Get()
									chevronSVG := lucide.ChevronDown()
									if expanded {
										chevronSVG = lucide.ChevronUp()
									}
									secRows = append(secRows, a.adwActionRowFunc(
										cx,
										func() string { return locales.DetailsMasterKey(cx) },
										nil,
										adwRowTrailingIcon(core.Icon{
											SVG: chevronSVG,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
											},
										}),
										func() { masterKeyExpanded.Set(!masterKeyExpanded.GetUntracked()) },
									))
									if expanded {
										secRows = append(secRows, core.View{
											Style: core.Style{
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifySpaceBetween,
												Padding:        edgesXY(uiPt(14), uiPt(10)),
												Gap:            uiPt(8),
											},
											Children: []core.Node{
												core.Text{
													Content:    mk,
													Selectable: core.SelectableOn,
													StyleFunc: func() core.Style {
														return core.Style{
															FlexGrow:   1,
															FlexShrink: core.Shrink(1),
															FlexBasis:  core.Pt(0),
															MinWidth:   core.Pt(0),
															FontFamily: a.effectiveMonoFontFamily(),
															FontSize:   uiPt(12),
															Color:      a.roles().TextMuted,
														}
													},
												},
												a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DetailsCopyMasterKey(cx) }, nil, func() {
													cx.SetClipboard(mk)
													a.showToast(locales.DetailsCopiedMasterKey(cx))
												}),
											},
										})
									}
								}

								if len(enc.Devices) > 0 {
									verifiedCount := 0
									for _, dev := range enc.Devices {
										if dev.Verified {
											verifiedCount++
										}
									}
									totalDevices := len(enc.Devices)
									expanded := devicesExpanded.Get()
									chevronSVG := lucide.ChevronDown()
									if expanded {
										chevronSVG = lucide.ChevronUp()
									}
									secRows = append(secRows, a.adwActionRowFunc(
										cx,
										func() string { return locales.SettingsTabDevices(cx) },
										func() string {
											return locales.DetailsDevicesVerifiedSummary(cx, totalDevices, strconv.Itoa(verifiedCount))
										},
										adwRowTrailingIcon(core.Icon{
											SVG: chevronSVG,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
											},
										}),
										func() {
											devicesExpanded.Set(!devicesExpanded.GetUntracked())
										},
									))
									if expanded {
										for _, dev := range enc.Devices {
											d := dev
											secRows = append(secRows, a.adwMonoActionRow(
												cx,
												d.Name,
												func() string {
													return locales.DetailsDeviceSub(cx, string(d.DeviceID), formatTrustStateLabel(locales.For(cx), d.TrustState))
												},
												adwRowTrailingIcon(core.Icon{
													SVG: func() *core.SVG {
														if dev.Verified {
															return lucide.ShieldCheck()
														}
														return lucide.ShieldAlert()
													}(),
													StyleFunc: func() core.Style {
														p := a.roles()
														c := p.TextSubtle
														if dev.Verified {
															c = p.Success
														}
														return core.Style{FontSize: uiPt(15), Color: c}
													},
												}),
												nil,
											))
										}
									}
								}
								return a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsEncryptionSecurity(cx) }, nil, secRows...)
							}))
						}
						if !d.IsSelf {
							if group := a.adminSessionsGroup(cx, d.UserID); group != nil {
								groups = append(groups, group)
							}
						}
						userServer := d.UserID.Homeserver()
						groups = append(groups, core.Show{
							When: a.developerMode.Get,
							Then: func(cx *core.Scope) core.Node {
								return a.adwPreferencesGroupFunc(cx, nil, nil, a.serverRow(cx, userServer))
							},
						})
						if !d.IsSelf {
							userID := d.UserID
							groups = append(groups, a.adwPreferencesGroupFunc(cx, nil, nil,
								a.ignoreActionRow(cx, userID),
								a.adwActionRowFunc(
									cx,
									func() string { return locales.ReportUser(cx) },
									nil,
									adwRowTrailingIcon(core.Icon{
										SVG: lucide.Flag(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().TextMuted}
										},
									}),
									func() { a.openReportUser(userID) },
								),
							))
						}
						if !d.IsSelf {
							if group := a.accountModerationGroup(cx, d.UserID); group != nil {
								groups = append(groups, group)
							}
						}

						return core.View{
							Children: []core.Node{
								card,
								core.View{
									Style:    core.Style{Padding: core.Edges{Left: uiPt(16), Top: uiPt(16), Right: uiPt(16), Bottom: uiPt(16)}, Gap: uiPt(16)},
									Children: groups,
								},
							},
						}
					}),
				},
			},
		},
	})
	return popup
}

type trustNewKeyRequest struct {
	userID      id.UserID
	displayName string
	masterKey   string
	onUpdated   func(*matrix.UserEncryptionInfo)
}

// trustNewKeyDialog confirms accepting a user's changed identity key (TOFU reset).
func (a *App) trustNewKeyDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = a.trustNewKeyTarget.Get()
		errText.Set("")
	})

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.trustNewKeyTarget.Set(nil)
		errText.Set("")
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		req := a.trustNewKeyTarget.Get()
		if req == nil || req.userID == "" {
			return
		}
		var run func(context.Context, id.UserID, string) (*matrix.UserEncryptionInfo, error)
		switch {
		case a.resetUserMasterKeyTOFUFn != nil:
			run = a.resetUserMasterKeyTOFUFn
		case a.matrix != nil:
			run = a.matrix.ResetUserMasterKeyTOFU
		default:
			a.trustNewKeyTarget.Set(nil)
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			updated, err := run(context.Background(), req.userID, req.masterKey)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				if req.onUpdated != nil {
					req.onUpdated(updated)
				}
				a.trustNewKeyTarget.Set(nil)
				a.showToast(locales.DetailsTrustedUpdatedKey(cx))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.trustNewKeyTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.DetailsTrustNewKeyTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					a.adwDialogNotice(
						"trust-new-key-warning",
						lucide.ShieldAlert,
						func() bool { return true },
						func() string {
							req := a.trustNewKeyTarget.Get()
							if req == nil {
								return ""
							}
							name := req.displayName
							if name == "" {
								name = string(req.userID)
							}
							return locales.DetailsTrustNewKeyConfirm(cx, name)
						},
					),
					core.Show{
						When: func() bool {
							req := a.trustNewKeyTarget.Get()
							return req != nil && req.masterKey != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Padding:      edgesXY(uiPt(12), uiPt(8)),
										CornerRadius: uiPt(8),
										Background:   p.Fill,
										Gap:          uiPt(2),
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.DetailsMasterKey(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(11.5), FontWeight: core.FontWeightMedium, Color: a.roles().TextMuted}
										},
									},
									core.Text{
										ContentFunc: func() string {
											if req := a.trustNewKeyTarget.Get(); req != nil {
												return req.masterKey
											}
											return ""
										},
										Selectable: core.SelectableOn,
										StyleFunc: func() core.Style {
											return core.Style{
												FontFamily: a.effectiveMonoFontFamily(),
												FontSize:   uiPt(12),
												Color:      a.roles().Text,
											}
										},
									},
								},
							}
						},
					},
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			withTestID(
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				"trust-new-key-cancel",
			),
			withTestID(
				a.adwCompactButtonBusy(cx, func() string { return locales.DetailsTrustNewKey(cx) }, adwButtonDestructive, nil, busy.Get, confirm),
				"trust-new-key-confirm",
			),
		},
	})
}
