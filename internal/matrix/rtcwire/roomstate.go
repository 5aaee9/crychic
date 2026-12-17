// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"crychic/internal/msc"
)

// RoomStateEvent is the call member state type Element clients write.
// compat(element-call)
var RoomStateEvent = msc.CallMember.Unstable

const (
	FocusSelectionMultiSFU = "multi_sfu"
	FocusSelectionOldest   = "oldest_membership"

	DefaultExpiresMS = int64(4 * time.Hour / time.Millisecond)
)

func StateKey(sender, device string) string { return "_" + sender + "_" + device + "_m.call" }
func Identity(sender, device string) string { return sender + ":" + device }

// Focus describes an advertised service, not a trusted network destination.
type Focus struct {
	Type       string `json:"type"`
	ServiceURL string `json:"livekit_service_url,omitempty"`
	Alias      string `json:"livekit_alias,omitempty"`
	URL        string `json:"url,omitempty"`
	ServerName string `json:"server_name,omitempty"`
}

type activeFocus struct {
	Type      string `json:"type"`
	Selection string `json:"focus_selection"`
}

type membership struct {
	Application string      `json:"application"`
	Scope       string      `json:"scope"`
	CallID      string      `json:"call_id"`
	DeviceID    string      `json:"device_id"`
	MemberID    string      `json:"membershipID"`
	Intent      string      `json:"m.call.intent,omitempty"`
	Created     int64       `json:"created_ts,omitzero"`
	Expires     *int64      `json:"expires,omitempty"`
	Deadline    *int64      `json:"expires_ts,omitempty"`
	Active      activeFocus `json:"focus_active"`
	Preferred   []Focus     `json:"foci_preferred"`
	Legacy      []Focus     `json:"foci_active,omitempty"`
}

// Member is a live room-wide call claim. Only Sender is authenticated by room state.
type Member struct {
	Sender, DeviceID, MemberID, Intent string
	CreatedMS, ExpiresMS               int64 // absolute Unix milliseconds
	Preferred                          Focus
	MultiSFU                           bool
}

// ActiveFocus takes the oldest live membership in the same room call.
func (m Member) ActiveFocus(oldest Member) Focus {
	if m.MultiSFU {
		return m.Preferred
	}
	return oldest.Preferred
}

// ParseRoomState returns no entries for leaves, invalid events and other calls.
func ParseRoomState(sender, stateKey string, originMS, nowMS int64, content []byte) []Member {
	if !strings.HasPrefix(sender, "@") || strings.IndexByte(sender, ':') < 2 || strings.HasSuffix(sender, ":") || originMS <= 0 {
		return nil
	}
	var envelope struct {
		Memberships []jsontext.Value `json:"memberships"`
	}
	if json.Unmarshal(content, &envelope) != nil {
		return nil
	}
	entries := envelope.Memberships
	legacy := entries != nil
	if legacy {
		if stateKey != sender {
			return nil
		}
	} else {
		entries = []jsontext.Value{content}
	}
	var out []Member
	for _, raw := range entries {
		var data membership
		if json.Unmarshal(raw, &data) != nil || data.Application != "m.call" || data.CallID != "" || data.DeviceID == "" || (data.Scope != "m.room" && data.Scope != "") {
			continue
		}
		expected := StateKey(sender, data.DeviceID)
		if !legacy && stateKey != expected && stateKey != expected[1:] {
			continue
		}
		created := data.Created
		if created < 0 {
			continue
		}
		if created == 0 || created > originMS {
			created = originMS
		}
		ttl := DefaultExpiresMS
		if data.Expires != nil {
			ttl = *data.Expires
		}
		if ttl <= 0 || ttl > math.MaxInt64-created {
			continue
		}
		deadline := created + ttl
		if legacy && data.Deadline != nil && (data.Expires == nil || *data.Deadline < deadline) {
			deadline = *data.Deadline
		}
		if deadline <= nowMS || deadline <= created {
			continue
		}
		if data.MemberID == "" {
			data.MemberID = Identity(sender, data.DeviceID)
		}
		m := Member{Sender: sender, DeviceID: data.DeviceID, MemberID: data.MemberID, Intent: data.Intent, CreatedMS: created, ExpiresMS: deadline, MultiSFU: data.Active.Selection == "multi_sfu"}
		if legacy && len(data.Legacy) > 0 {
			data.Preferred = data.Legacy
			m.MultiSFU = true
		}
		for _, f := range data.Preferred {
			if slices.Contains(msc.LiveKitTransport.Reads(), f.Type) && (f.ServiceURL != "" || f.URL != "") {
				m.Preferred = f
				break
			}
		}
		out = append(out, m)
	}
	return out
}

// EncodeJoin writes a per-device voice membership. On refresh preserve createdMS
// and extend ttlMS relative to that original timestamp. Use zero createdMS on first join.
func EncodeJoin(sender, device, roomID, serviceURL, mediaURL, focusSelection string, createdMS, ttlMS int64) (jsontext.Value, error) {
	if sender == "" || device == "" || roomID == "" || (serviceURL == "" && mediaURL == "") || createdMS < 0 || ttlMS <= 0 || ttlMS > math.MaxInt64-createdMS {
		return nil, errors.New("invalid room call membership")
	}
	selection := cmp.Or(focusSelection, FocusSelectionMultiSFU)
	focus := Focus{Type: "livekit", ServiceURL: serviceURL, URL: mediaURL}
	if serviceURL != "" {
		focus.Alias = roomID
	}
	return json.Marshal(membership{Application: "m.call", Scope: "m.room", DeviceID: device, MemberID: Identity(sender, device), Intent: "audio", Created: createdMS, Expires: &ttlMS, Active: activeFocus{Type: "livekit", Selection: selection}, Preferred: []Focus{focus}})
}

func EncodeLeave() jsontext.Value { return jsontext.Value("{}") }

// IsRoomStateLeave reports whether a room-state call member event is an explicit
// leave for a room-wide call (empty JSON object or empty memberships array).
func IsRoomStateLeave(sender, stateKey string, content []byte) bool {
	if !strings.HasPrefix(sender, "@") || strings.IndexByte(sender, ':') < 2 || strings.HasSuffix(sender, ":") {
		return false
	}
	var obj map[string]jsontext.Value
	if json.Unmarshal(content, &obj) != nil {
		return false
	}
	if len(obj) == 0 {
		return stateKey == sender || isRoomCallStateKey(sender, stateKey)
	}
	if stateKey == sender {
		var envelope struct {
			Memberships []jsontext.Value `json:"memberships"`
		}
		return json.Unmarshal(content, &envelope) == nil && envelope.Memberships != nil && len(envelope.Memberships) == 0
	}
	return false
}

func isRoomCallStateKey(sender, stateKey string) bool {
	trimmed := strings.TrimPrefix(stateKey, "_")
	rest, ok := strings.CutPrefix(trimmed, sender+"_")
	if !ok {
		return false
	}
	device, ok := strings.CutSuffix(rest, "_m.call")
	return ok && device != ""
}
