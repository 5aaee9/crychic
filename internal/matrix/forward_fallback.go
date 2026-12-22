// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"html"
	"strings"

	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

// forwardActorLabel is the generic actor of a forwarded emote whose original
// sender is unknown, as MSC4553 suggests.
const forwardActorLabel = "Sender"

// forwardLabels is what a forward's text fallback shows that the forward
// object does not hold.
type forwardLabels struct {
	// ActorName is the original sender's display name, empty when unknown.
	ActorName string
	// Via are servers that can lead to the original room.
	Via []string
}

// fallbackSource is the part of a forward's content its fallback is built
// from. Fields of the wrong type read as absent.
type fallbackSource struct {
	MsgType       string
	Body          string
	HTML          string
	Filename      string
	HasFilename   bool
	HasFormatHTML bool
}

func decodeFallbackSource(inner jsontext.Value) fallbackSource {
	var raw struct {
		MsgType       jsontext.Value `json:"msgtype"`
		Body          jsontext.Value `json:"body"`
		Format        jsontext.Value `json:"format"`
		FormattedBody jsontext.Value `json:"formatted_body"`
		Filename      jsontext.Value `json:"filename"`
	}
	var src fallbackSource
	if json.Unmarshal(inner, &raw) != nil {
		return src
	}
	src.MsgType, _ = forwardString(raw.MsgType)
	src.Body, _ = forwardString(raw.Body)
	src.Filename, src.HasFilename = forwardString(raw.Filename)
	if format, _ := forwardString(raw.Format); format == string(event.FormatHTML) {
		src.HTML, src.HasFormatHTML = forwardString(raw.FormattedBody)
	}
	return src
}

// applyForwardFallback adds MSC4553's recommended text fallback to top, the
// top-level content of a forward of inner sent as an evtType event, with
// attribution fw. It only ever writes msgtype, body, format, formatted_body
// and filename, and leaves stickers, locations and unknown message types as
// they are.
func applyForwardFallback(evtType string, top map[string]jsontext.Value, inner jsontext.Value, fw *state.Forward, labels forwardLabels) error {
	if evtType != event.EventMessage.Type {
		return nil
	}
	src := decodeFallbackSource(inner)
	set := map[string]any{}
	var quoteText, quoteHTML string
	switch event.MessageType(src.MsgType) {
	case event.MsgText, event.MsgNotice, msgTypeServerNotice:
		quoteText, quoteHTML = forwardQuote(src.Body, src)
	case event.MsgEmote:
		set["msgtype"] = event.MsgText
		if src.Body != "" {
			quoteText, quoteHTML = forwardEmoteQuote(src, fw, labels.ActorName)
		}
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
		filename := src.Filename
		if !src.HasFilename {
			filename = src.Body
		}
		set["filename"] = filename
		if src.HasFilename && src.Filename != src.Body {
			quoteText, quoteHTML = forwardQuote(src.Body, src)
		}
	default:
		return nil
	}
	headText, headHTML := forwardHeader(fw, labels.Via)
	body, formatted := headText, "<strong>"+headHTML+"</strong>"
	if quoteText != "" {
		body += "\n" + quoteText
		formatted += "<br><blockquote>" + quoteHTML + "</blockquote>"
	}
	set["body"] = body
	set["format"] = event.FormatHTML
	set["formatted_body"] = formatted
	for k, v := range set {
		raw, err := marshalVerbatim(v)
		if err != nil {
			return err
		}
		top[k] = raw
	}
	return nil
}

// forwardHeader is the fallback's first line, as plain text and as HTML,
// naming the original sender and linking to the original message when fw
// says which they are.
func forwardHeader(fw *state.Forward, via []string) (text, htmlText string) {
	text, htmlText = "Forwarded message", "Forwarded message"
	if fw.Sender != "" {
		sender := string(fw.Sender)
		text = "Forwarded from " + sender
		htmlText = "Forwarded from " + forwardLink(fw.Sender.URI().MatrixToURL(), sender)
	}
	if fw.RoomID != "" && fw.EventID != "" {
		link := fw.RoomID.EventURI(fw.EventID, via...).MatrixToURL()
		text += " - view original message: " + link
		htmlText += " - " + forwardLink(link, "view original message")
	}
	return text, htmlText
}

// forwardQuote is text quoted as the fallback's second line: as is in plain
// text, and in HTML the source's own HTML when it has some, else text
// escaped with line breaks kept.
func forwardQuote(text string, src fallbackSource) (quoteText, quoteHTML string) {
	if text == "" {
		return "", ""
	}
	if src.HasFormatHTML {
		return text, src.HTML
	}
	return text, escapeFallbackText(text)
}

// forwardEmoteQuote is a forwarded emote quoted with its actor in front: the
// original sender, linked, when fw names one, else a generic label.
func forwardEmoteQuote(src fallbackSource, fw *state.Forward, actorName string) (quoteText, quoteHTML string) {
	actor, actorHTML := forwardActorLabel, forwardActorLabel
	if fw.Sender != "" {
		actor = cmp.Or(actorName, string(fw.Sender))
		actorHTML = forwardLink(fw.Sender.URI().MatrixToURL(), actor)
	}
	text, origHTML := forwardQuote(src.Body, src)
	return actor + " " + text, "<em><strong>" + actorHTML + "</strong> " + origHTML + "</em>"
}

// forwardLink is an HTML link to href labelled text, both escaped.
func forwardLink(href, text string) string {
	return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(text) + "</a>"
}

func escapeFallbackText(text string) string {
	return strings.ReplaceAll(html.EscapeString(text), "\n", "<br>")
}
