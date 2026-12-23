// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"iter"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

// The position, not the MXC, identifies an occurrence within an event.
type attachment struct {
	parent *state.Message
	index  int
}

func (item attachment) key() string {
	key := cmp.Or(string(item.parent.EventID), item.parent.TransactionID, string(item.parent.MediaMXC))
	if len(item.parent.Gallery) > 0 {
		return strconv.Itoa(item.index) + ":" + key
	}
	return key
}

// Project the item onto the single-media controls without inventing a new
// event ID: revealing, saving and jumping back all belong to the parent.
func (item attachment) message() *state.Message {
	parent := item.parent
	if parent == nil || len(parent.Gallery) == 0 {
		return parent
	}
	media := parent.Gallery[item.index]
	msg := *parent
	msg.Gallery = nil
	msg.MsgType = string(media.Type)
	msg.Body, msg.FormattedBody = media.Body, media.FormattedBody
	msg.SetMedia(media)
	return &msg
}

// galleryVisual reports whether a gallery item shows as a picture or video
// rather than a file, as a message of its own would.
func galleryVisual(media state.MediaItem) bool {
	m := state.Message{MsgType: string(media.Type)}
	m.SetMedia(media)
	switch media.Type {
	case event.MsgImage:
		return showsPicture(&m)
	case event.MsgVideo:
		return playsMedia(&m)
	}
	return false
}

func (item attachment) lightboxTarget() *lightboxTarget {
	if item.parent == nil || len(item.parent.Gallery) == 0 {
		return lightboxTargetFromMessage(item.parent)
	}
	var selected *lightboxTarget
	var targets []*lightboxTarget
	for index, media := range item.parent.Gallery {
		if !galleryVisual(media) {
			continue
		}
		target := lightboxTargetFromMessage(attachment{item.parent, index}.message())
		target.Thumb.Size = attachmentTileMaxEdge
		target.GalleryIndex = len(targets)
		targets = append(targets, target)
		if index == item.index {
			selected = target
		}
	}
	for _, target := range targets {
		target.Gallery = targets
	}
	return selected
}

const (
	galleryGap        = core.Points(4)
	galleryTileHeight = core.Points(132)
	galleryFileHeight = core.Points(54)
)

// galleryRows yields each row's start and number of visual tiles. A file
// or audio row has zero tiles. The height estimate uses the same grouping.
func galleryRows(items []state.MediaItem) iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		for start := 0; start < len(items); {
			end := start
			for end < len(items) && galleryVisual(items[end]) {
				end++
			}
			if end == start {
				if !yield(start, 0) {
					return
				}
				start++
				continue
			}
			for start < end {
				columns := min(end-start, mediaGridColumns)
				// Split the last four tiles 2+2, not 3+1.
				if end-start == 4 {
					columns = 2
				}
				if !yield(start, columns) {
					return
				}
				start += columns
			}
		}
	}
}

type galleryMetrics struct{ width, tileH, fileH core.Points }

func galleryLayoutMetrics(imageScale, textScale float32, maxAvailW core.Points) galleryMetrics {
	const baseWidth = 420
	w := scalePt(uiPt(baseWidth), imageScale)
	if maxAvailW > 0 && w > maxAvailW {
		w = maxAvailW
	}
	return galleryMetrics{width: w, tileH: galleryTileHeight * (w / baseWidth), fileH: galleryFileRowHeight(textScale)}
}

func galleryFileRowHeight(textScale float32) core.Points {
	return max(uiPt(galleryFileHeight), scalePt(uiPt(galleryFileHeight), textScale))
}

func galleryHeight(items []state.MediaItem, metrics galleryMetrics) core.Points {
	var height core.Points
	for _, columns := range galleryRows(items) {
		if columns == 0 {
			height += metrics.fileH
		} else {
			height += metrics.tileH
		}
		height += uiPt(galleryGap)
	}
	return height
}

func (a *App) inlineGallery(msgAt func() *state.Message, inThread bool, availableWidth func() core.Points) core.Node {
	metrics := func() galleryMetrics {
		return galleryLayoutMetrics(a.chatImageScaleFactor(), a.chatTextScaleFactor(), availableWidth())
	}
	return core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && len(m.Gallery) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			rows := func() []mediaGridRow {
				msg := msgAt()
				if msg == nil {
					return nil
				}
				var rows []mediaGridRow
				for start, columns := range galleryRows(msg.Gallery) {
					row := mediaGridRow{key: strconv.Itoa(start) + ":" + strconv.Itoa(columns), columns: columns}
					for column := range max(1, columns) {
						row.items[column] = attachment{msg, start + column}
					}
					rows = append(rows, row)
				}
				return rows
			}
			return core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Width:         core.Pct(100),
						MaxWidth:      core.Pt(metrics().width),
						Gap:           uiPt(galleryGap),
						Margin:        core.Edges{Top: uiPt(galleryGap)},
						PointerEvents: a.messageContentPointerEvents(),
					}
				},
				Children: []core.Node{
					core.Each(rows, func(row mediaGridRow) string { return row.key }, func(cx *core.Scope, rowAt func() mediaGridRow, _ func() int) core.Node {
						if rowAt().columns == 0 {
							return a.attachmentFileRow(cx, func() attachment { return rowAt().items[0] }, true, inThread)
						}
						return a.attachmentImageRow(cx, rowAt, uiPt(galleryGap), func() core.Points { return metrics().tileH }, true, inThread)
					}),
				},
			}
		},
	}
}
