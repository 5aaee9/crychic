// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

// createPollRequest is where the poll being written goes: the composer it
// was started from, whose reply and thread it takes, and its room.
type createPollRequest struct {
	cs   *composerState
	room id.RoomID
}

// pollAnswerField is one answer being written; its key keeps the row while
// others are added or removed around it.
type pollAnswerField struct {
	key  int
	text *core.Signal[string]
}

func (a *App) sendPoll(ctx context.Context, svc *matrix.Service, roomID id.RoomID, draft matrix.PollDraft, rel matrix.Relation) error {
	if a.sendPollFn != nil {
		return a.sendPollFn(ctx, roomID, draft, rel)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.SendPoll(ctx, roomID, draft, rel)
}

// canCreatePoll reports whether cs may start a poll in the open room: not
// while editing a message, and only where the user may post polls.
func (a *App) canCreatePoll(cs *composerState) bool {
	_ = a.rev.Get()
	rid := a.selectedRoom.Get()
	if rid == "" || cs.editing.Get() != nil {
		return false
	}
	if a.canCreatePollFn != nil {
		return a.canCreatePollFn(rid)
	}
	return a.matrix != nil && a.matrix.CanSendEvent(context.Background(), rid, event.EventUnstablePollStart.Type)
}

func (a *App) openCreatePoll(cs *composerState) {
	if !a.canCreatePoll(cs) {
		return
	}
	a.createPollTarget.Set(&createPollRequest{cs: cs, room: a.selectedRoom.Get()})
}

// attachMenu renders the composer's "+" menu button for uploading files or
// creating a poll, and on mobile for taking a photo or picking photos and
// videos from the library.
func (a *App) attachMenu(cx *core.Scope, cs *composerState, button core.Node) core.Node {
	label := func() string { return locales.ChatAttachTooltip(cx) }
	return a.adwDropdownMenu(
		core.Style{FlexShrink: core.NoShrink},
		core.AlignStart,
		label,
		"composer-add",
		button,
		core.Show{
			When: func() bool { return canTakeComposerPhoto(cx) },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Camera, func() string { return locales.ComposerTakePhoto(menuCx) }, func() {
					a.takePhotoAndUpload(cx, cs)
				})
			},
		},
		core.Show{
			When: func() bool { return isMobilePlatform(cx) },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Image, func() string { return locales.ComposerPhotoLibrary(menuCx) }, func() {
					a.pickMediaAndUpload(cx, cs)
				})
			},
		},
		a.adwContextMenuItemFunc(lucide.Paperclip, func() string { return locales.UploadPickerButton(cx) }, func() {
			a.pickAndUploadFiles(cx, cs)
		}),
		a.adwContextMenuItemDisabledFunc(lucide.ChartBar, func() string { return locales.PollCreate(cx) }, func() bool {
			return !a.canCreatePoll(cs)
		}, func() {
			a.openCreatePoll(cs)
		}),
	)
}

func (a *App) createPollDialog(cx *core.Scope) core.Node {
	question := core.NewSignal(cx, "")
	answers := core.NewSignalFunc[[]pollAnswerField](cx, nil, slices.Equal)
	nextKey := 0
	disclosed := core.NewSignal(cx, true)
	several := core.NewSignal(cx, false)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	newAnswer := func() pollAnswerField {
		nextKey++
		return pollAnswerField{key: nextKey, text: core.NewSignal(cx, "")}
	}
	// Each opening starts from an empty poll with two answers.
	cx.Effect(func() {
		if a.createPollTarget.Get() == nil {
			return
		}
		cx.Untrack(func() {
			question.Set("")
			answers.Set([]pollAnswerField{newAnswer(), newAnswer()})
			disclosed.Set(true)
			several.Set(false)
			busy.Set(false)
			errText.Set("")
		})
	})

	draft := func() matrix.PollDraft {
		d := matrix.PollDraft{Question: question.Get(), Disclosed: disclosed.Get(), MaxSelections: 1}
		for _, f := range answers.Get() {
			d.Answers = append(d.Answers, f.text.Get())
		}
		if several.Get() {
			d.MaxSelections = len(d.Answers)
		}
		return d
	}
	ready := func() bool {
		_, ok := draft().Clean()
		return ok && !busy.Get()
	}
	closeDialog := func() {
		if !busy.Get() {
			a.createPollTarget.Set(nil)
		}
	}
	confirm := func() {
		req := a.createPollTarget.Get()
		if req == nil || !ready() {
			return
		}
		d := draft()
		reply := req.cs.replyTo.Get()
		rel := req.cs.relation(reply)
		busy.Set(true)
		errText.Set("")
		svc := a.matrix
		go func() {
			err := a.sendPoll(context.Background(), svc, req.room, d, rel)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(locales.PollCreateFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				a.createPollTarget.Set(nil)
				if req.cs.replyTo.Get() == reply {
					req.cs.replyTo.Set(nil)
				}
			})
		}()
	}
	removeAnswer := func(key int) {
		answers.Set(slices.DeleteFunc(slices.Clone(answers.Get()), func(f pollAnswerField) bool { return f.key == key }))
	}

	hairline := func() core.Node {
		return core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(1), Background: a.roles().Hairline} }}
	}
	answerRow := func(cx *core.Scope, item func() pollAnswerField, index func() int) core.Node {
		remove := core.Show{
			When: func() bool { return len(answers.Get()) > matrix.MinPollAnswers },
			Then: func(cx *core.Scope) core.Node {
				label := func() string { return locales.PollRemoveAnswer(cx, strconv.Itoa(index()+1)) }
				return core.View{
					TestID:    "poll-remove-answer",
					Role:      core.RoleButton,
					LabelFunc: label,
					Tooltip:   a.tooltipFunc(label),
					OnPress:   func(core.PressEvent) { removeAnswer(item().key) },
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(uiPt(30)),
							Height:         core.Pt(uiPt(30)),
							CornerRadius:   uiPt(7),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Hover:          &core.Style{Background: a.roles().Active},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.X(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(15), Color: a.roles().TextMuted}
							},
						},
					},
				}
			},
		}
		return core.View{
			Children: []core.Node{
				core.Show{When: func() bool { return index() > 0 }, Then: func(*core.Scope) core.Node { return hairline() }},
				a.adwEntryRowWithSuffixFunc(cx,
					func() string { return locales.PollAnswerNumber(cx, strconv.Itoa(index()+1)) },
					nil, item().text, false, func() {}, remove),
			},
		}
	}
	addAnswer := core.Show{
		When: func() bool { return len(answers.Get()) < matrix.MaxPollAnswers },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Children: []core.Node{
					hairline(),
					a.adwActionRowWithPrefixFunc(cx,
						core.Icon{
							SVG: lucide.Plus(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(16), Color: a.roles().Text}
							},
						},
						func() string { return locales.PollAddAnswer(cx) }, nil, nil,
						func() { answers.Set(append(slices.Clone(answers.Get()), newAnswer())) }),
				},
			}
		},
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.createPollTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc:        func() string { return locales.PollCreate(cx) },
		Width:            uiPt(440),
		Height:           uiPt(560),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				TestID: "create-poll",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Column, Padding: core.All(uiPt(16)), Gap: uiPt(18)},
						Children: []core.Node{
							a.adwBoxedList(cx,
								a.adwEntryRowFunc(cx, func() string { return locales.PollQuestion(cx) }, nil, question, false, func() {}),
							),
							core.View{
								Style: core.Style{Gap: uiPt(6)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.PollAnswers(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightBold, Color: a.roles().Text, Margin: core.Edges{Left: uiPt(2), Bottom: uiPt(2)}}
										},
									},
									core.View{
										StyleFunc: func() core.Style {
											p := a.roles()
											return core.Style{Background: p.Card, CornerRadius: uiPt(12), BorderWidth: 1, BorderColor: p.Border, Overflow: core.Hidden}
										},
										Children: []core.Node{
											core.Each(answers.Get, func(f pollAnswerField) int { return f.key }, answerRow),
											addAnswer,
										},
									},
								},
							},
							a.adwBoxedList(cx,
								a.adwSwitchRowFunc(cx,
									func() string { return locales.PollShowResults(cx) },
									func() string { return locales.PollShowResultsDesc(cx) },
									disclosed.Get, nil, disclosed.Set),
								a.adwSwitchRowFunc(cx,
									func() string { return locales.PollSeveralAnswers(cx) },
									nil,
									several.Get, nil, several.Set),
							),
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12.5), Color: a.roles().Danger}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButtonDisabled(cx, func() string { return locales.PollCreateButton(cx) }, adwButtonSuggested,
				func() bool { return !ready() }, confirm), "create-poll-confirm"),
		},
	})
}
