// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"slices"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/theme"
)

type shareFileRequest struct {
	Name     string
	MIME     string
	Subtitle string
	Data     []byte
}

// forwardRequest is what the forward/share dialog sends on: either messages
// of one room or a generated file such as a color scheme.
type forwardRequest struct {
	From   id.RoomID
	Events []id.EventID
	// EvtTypes are the distinct event types among Events, each of which a
	// target room must accept.
	EvtTypes []string
	// Preview summarizes the message when there is only one.
	Preview *state.ReplyRef
	// File, when non-nil, sends a generated file attachment instead of forwarding.
	File *shareFileRequest
}

// canForwardMessage reports whether m is a sent message or sticker that can
// be read, so its content can be forwarded.
func canForwardMessage(m *state.Message) bool {
	return isRealPersistableEvent(m) && m.SendError == "" && !m.IsIgnored && !m.IsRedacted && m.DecryptionError == "" && !m.IsStatus && m.UnsupportedType == ""
}

func forwardEventType(m *state.Message) string {
	if m.IsSticker {
		return event.EventSticker.Type
	}
	return event.EventMessage.Type
}

// newForwardRequest makes a request for msgs, which are in timeline order.
// It returns nil unless every message can be forwarded and all come from
// one room.
func newForwardRequest(msgs []*state.Message) *forwardRequest {
	if len(msgs) == 0 {
		return nil
	}
	req := &forwardRequest{From: msgs[0].RoomID}
	for _, m := range msgs {
		if !canForwardMessage(m) || m.RoomID != req.From {
			return nil
		}
		req.Events = append(req.Events, m.EventID)
		if t := forwardEventType(m); !slices.Contains(req.EvtTypes, t) {
			req.EvtTypes = append(req.EvtTypes, t)
		}
	}
	if len(msgs) == 1 {
		req.Preview = state.ReplyRefFromMessage(msgs[0])
	}
	return req
}

func (a *App) openForward(m *state.Message) {
	if req := newForwardRequest([]*state.Message{m}); req != nil && a.forwardTarget != nil {
		a.forwardTarget.Set(req)
	}
}

// selectedForwardRequest is the forward of the selected messages, or nil
// unless every one of them can be forwarded.
func (a *App) selectedForwardRequest() *forwardRequest {
	if a.store == nil || a.selectedMessageCount() == 0 {
		return nil
	}
	return newForwardRequest(a.selectedMessagesChronological(a.selectedRoom.Get()))
}

func (a *App) canForwardSelectedMessages() bool { return a.selectedForwardRequest() != nil }

// forwardSelectedMessages leaves selection and opens the forward dialog for
// what was selected.
func (a *App) forwardSelectedMessages() {
	req := a.selectedForwardRequest()
	if req == nil || a.forwardTarget == nil {
		return
	}
	a.clearMessageSelection()
	a.forwardTarget.Set(req)
}

func (a *App) sendForward(ctx context.Context, svc *matrix.Service, to id.RoomID, req *forwardRequest) error {
	if req.File != nil {
		if a.sendSharedFileFn != nil {
			return a.sendSharedFileFn(ctx, to, req.File)
		}
		if svc == nil {
			return nil
		}
		tmp, err := os.CreateTemp("", "crychic-share-*"+theme.SchemeFileExt)
		if err != nil {
			return err
		}
		tmpPath := tmp.Name()
		defer os.Remove(tmpPath)
		if _, err := tmp.Write(req.File.Data); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		uploaded, err := svc.UploadMedia(ctx, to, tmpPath, req.File.Name, req.File.MIME, nil)
		if err != nil {
			return err
		}
		return svc.SendMedia(ctx, to, uploaded, "", false, matrix.Relation{})
	}
	if a.forwardMessagesFn != nil {
		return a.forwardMessagesFn(ctx, to, req.From, req.Events)
	}
	if svc == nil {
		return nil
	}
	return svc.ForwardMessages(ctx, to, req.From, req.Events)
}

func (a *App) forwardDialog(cx *core.Scope) core.Node {
	preview := core.Show{
		When: func() bool {
			req := a.forwardTarget.Get()
			return req != nil && (req.Preview != nil || req.File != nil)
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					req := a.forwardTarget.Get()
					return req != nil && req.File != nil
				},
				Then: func(cx *core.Scope) core.Node {
					file := func() shareFileRequest {
						if req := a.forwardTarget.Get(); req != nil && req.File != nil {
							return *req.File
						}
						return shareFileRequest{}
					}
					return core.View{
						StyleFunc: a.roomPickerPreviewCardStyle,
						Children: []core.Node{
							core.Icon{
								SVG: lucide.Palette(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
								Children: []core.Node{
									core.Text{
										ContentFunc:   func() string { return file().Subtitle },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
										},
									},
									core.Text{
										ContentFunc:   func() string { return file().Name },
										MaxLines:      1,
										EllipsizeMode: core.EllipsizeTail,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
										},
									},
								},
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					ref := func() *state.ReplyRef {
						if req := a.forwardTarget.Get(); req != nil && req.Preview != nil {
							return req.Preview
						}
						return &state.ReplyRef{}
					}
					return core.View{
						StyleFunc: a.roomPickerPreviewCardStyle,
						Children: []core.Node{
							a.adwUserPill(cx, adwUserPillOptions{
								UserID: func() id.UserID { return ref().Sender },
								RoomID: func() id.RoomID {
									if req := a.forwardTarget.Get(); req != nil {
										return req.From
									}
									return ""
								},
								FallbackName:  func() string { return ref().SenderName },
								FallbackAbbr:  func() string { return ref().SenderAbbr },
								FallbackMXC:   func() id.ContentURIString { return ref().SenderAvatarMXC },
								FallbackColor: func() int { return ref().ColorIndex },
								TestID:        "forward-sender-pill",
							}),
							a.richPreviewTextView(
								func() (textview.Document, []state.PreviewThumb) {
									var from id.RoomID
									if req := a.forwardTarget.Get(); req != nil {
										from = req.From
									}
									p := a.roles()
									return a.replyPreviewDoc(locales.For(cx), from, ref(), p.Fill, p.TextMuted)
								},
								1,
								func() core.Style {
									return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: a.roles().TextMuted}
								},
								uiPt(16),
							),
						},
					}
				},
			}
		},
	}

	return a.roomPickerDialog(cx, roomPickerSpec{
		Open:     func() bool { return a.forwardTarget.Get() != nil },
		ResetKey: func() any { return a.forwardTarget.Get() },
		EvtTypes: func() []string {
			if req := a.forwardTarget.GetUntracked(); req != nil {
				return req.EvtTypes
			}
			return nil
		},
		TitleFunc: func() string {
			if req := a.forwardTarget.Get(); req != nil {
				if req.File != nil {
					return locales.ModalShareSchemeTitle(cx)
				}
				if len(req.Events) > 1 {
					return locales.ModalForwardTitleCount(cx, len(req.Events))
				}
			}
			return locales.ModalForwardTitle(cx)
		},
		ButtonFunc: func() string {
			if req := a.forwardTarget.Get(); req != nil && req.File != nil {
				return locales.ModalShareButton(cx)
			}
			return locales.ModalForwardButton(cx)
		},
		EmptyTextFunc: func() string {
			if req := a.forwardTarget.Get(); req != nil && req.File != nil {
				return locales.ModalShareNoRooms(cx)
			}
			return locales.ModalForwardNoRooms(cx)
		},
		Preview: preview,
		OnClose: func() { a.forwardTarget.Set(nil) },
		OnConfirm: func(room state.Room) func(context.Context) error {
			req := a.forwardTarget.GetUntracked()
			if req == nil {
				return nil
			}
			svc := a.matrix
			return func(ctx context.Context) error {
				return a.sendForward(ctx, svc, room.ID, req)
			}
		},
		OnConfirmed: func(room state.Room) {
			req := a.forwardTarget.GetUntracked()
			a.forwardTarget.Set(nil)
			if req != nil && req.File != nil {
				a.showToast(locales.ModalSharedTo(cx, room.Name))
			} else {
				a.showToast(locales.ModalForwardedTo(cx, room.Name))
			}
		},
		SearchTestID: "forward-search",
		ListTestID:   "forward-room-list",
		ErrorTestID:  "forward-error",
	})
}
