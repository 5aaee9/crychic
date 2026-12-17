// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pollwire

import (
	"encoding/json/jsontext"
	"reflect"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"

	"crychic/internal/msc"
)

// Megolm calls ParseRaw before we read the poll JSON. Keep native parsers
// where available and accept the remaining forms as raw content.
func init() {
	for _, name := range []msc.Name{msc.PollStart, msc.PollResponse, msc.PollEnd} {
		for _, form := range name.Reads() {
			typ := event.Type{Type: form, Class: event.MessageEventType}
			if _, ok := event.TypeMap[typ]; !ok {
				event.TypeMap[typ] = reflect.TypeFor[jsontext.Value]()
			}
		}
	}
}

func StartBlock(evtType string, raw []byte) gjson.Result {
	key := startKey(evtType)
	if key == "" {
		return gjson.Result{}
	}
	return gjson.GetBytes(raw, gjson.Escape(key))
}

func IsStart(t event.Type) bool { return t.Class == event.MessageEventType && startKey(t.Type) != "" }

func startKey(evtType string) string {
	switch evtType {
	case msc.PollStart.Stable:
		return msc.PollContent.Stable
	case msc.PollStart.Unstable:
		return msc.PollContent.Unstable
	default:
		return ""
	}
}

// Text reads an MSC1767 text block: the text/plain body of m.text, or
// the unstable org.matrix.msc1767 forms.
func Text(obj gjson.Result) string {
	if r := obj.Get(gjson.Escape(msc.ExtensibleText.Stable)); r.IsArray() {
		if t := FirstExtensibleText(r); t != "" {
			return t
		}
	}
	if r := obj.Get(gjson.Escape(msc.PlainText.Unstable)); r.Type == gjson.String && r.Str != "" {
		return r.Str
	}
	if r := obj.Get(gjson.Escape(msc.ExtensibleText.Unstable)); r.IsArray() {
		if t := FirstExtensibleText(r); t != "" {
			return t
		}
	}
	return obj.Get("body").Str
}

func FirstExtensibleText(arr gjson.Result) string {
	var fallback string
	arr.ForEach(func(_, item gjson.Result) bool {
		body := item.Get("body")
		if body.Type != gjson.String || body.Str == "" {
			return true
		}
		mime := item.Get("mimetype").Str
		if mime == "" || mime == "text/plain" {
			fallback = body.Str
			return false
		}
		if fallback == "" {
			fallback = body.Str
		}
		return true
	})
	return fallback
}
