// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"

	"crychic/internal/msc"
)

var mautrixStateEventTypes = map[string]string{
	"StateAliases":                  event.StateAliases.Type,
	"StateCanonicalAlias":           event.StateCanonicalAlias.Type,
	"StateCreate":                   event.StateCreate.Type,
	"StateJoinRules":                event.StateJoinRules.Type,
	"StateHistoryVisibility":        event.StateHistoryVisibility.Type,
	"StateGuestAccess":              event.StateGuestAccess.Type,
	"StateMember":                   event.StateMember.Type,
	"StateThirdPartyInvite":         event.StateThirdPartyInvite.Type,
	"StatePowerLevels":              event.StatePowerLevels.Type,
	"StateRoomName":                 event.StateRoomName.Type,
	"StateTopic":                    event.StateTopic.Type,
	"StateRoomAvatar":               event.StateRoomAvatar.Type,
	"StatePinnedEvents":             event.StatePinnedEvents.Type,
	"StateServerACL":                event.StateServerACL.Type,
	"StateTombstone":                event.StateTombstone.Type,
	"StatePolicyRoom":               event.StatePolicyRoom.Type,
	"StatePolicyServer":             event.StatePolicyServer.Type,
	"StatePolicyUser":               event.StatePolicyUser.Type,
	"StateEncryption":               event.StateEncryption.Type,
	"StateBridge":                   event.StateBridge.Type,
	"StateHalfShotBridge":           event.StateHalfShotBridge.Type,
	"StateSpaceChild":               event.StateSpaceChild.Type,
	"StateSpaceParent":              event.StateSpaceParent.Type,
	"StateRoomPolicy":               event.StateRoomPolicy.Type,
	"StateImagePack":                event.StateImagePack.Type,
	"StateUnstableImagePack":        event.StateUnstableImagePack.Type,
	"StateLegacyPolicyRoom":         event.StateLegacyPolicyRoom.Type,
	"StateLegacyPolicyServer":       event.StateLegacyPolicyServer.Type,
	"StateLegacyPolicyUser":         event.StateLegacyPolicyUser.Type,
	"StateUnstablePolicyRoom":       event.StateUnstablePolicyRoom.Type,
	"StateUnstablePolicyServer":     event.StateUnstablePolicyServer.Type,
	"StateUnstablePolicyUser":       event.StateUnstablePolicyUser.Type,
	"StateElementFunctionalMembers": event.StateElementFunctionalMembers.Type,
	"StateBeeperRoomFeatures":       event.StateBeeperRoomFeatures.Type,
	"StateBeeperDisappearingTimer":  event.StateBeeperDisappearingTimer.Type,
	"StateMSC4391BotCommand":        event.StateMSC4391BotCommand.Type,
}

func checkSlidingState(t *testing.T, where, typ string, anyKey bool) {
	t.Helper()
	for _, m := range slidingLazyWildcardState {
		if m.Type != nil && *m.Type == typ && (m.StateKey == nil || !anyKey && *m.StateKey == "") {
			return
		}
	}
	t.Errorf("%s: check slidingLazyWildcardState coverage of %s (wildcard required: %t)", where, typ, anyKey)
}

func TestSlidingLazyWildcardStateWellFormed(t *testing.T) {
	seen := map[[2]string]bool{}
	for _, m := range slidingLazyWildcardState {
		if m.Type == nil || *m.Type == "" {
			t.Error("empty matcher type")
			continue
		}
		k := [2]string{*m.Type, "*"}
		if m.StateKey != nil {
			k[1] = *m.StateKey
		}
		if seen[k] {
			t.Errorf("duplicate matcher %q", k)
		}
		seen[k] = true
	}
	for _, n := range msc.RoomStates() {
		for _, form := range n.Reads() {
			checkSlidingState(t, "msc.RoomStates", form, n.RoomState == msc.RoomStateAnyKey)
		}
	}
}

func TestSlidingSyncCoversConsumedStateEvents(t *testing.T) {
	root := filepath.Join("..", "..")
	bulk := map[string]int{"internal/hicli/paginate.go": 1, "internal/matrix/details.go": 1, "internal/matrix/emotes.go": 1, "internal/matrix/space_children.go": 1}
	// Raw commands accept arbitrary types; incoming events recover their class from state_key.
	exceptions := map[string]int{
		"internal/hicli/commands.go:handleCmdRawInternal:args.EventType": 1,
		"internal/hicli/sync.go:processStateAndTimeline:evt.Type.Class":  2,
		"internal/hicli/database/event.go:GetType:evtType.Class":         1,
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || rel == "refs" || rel == "result" || rel == "internal/msc" || rel == "internal/spec") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasPrefix(rel, "internal/") || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		expr := types.ExprString
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			sel, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			where := set.Position(sel.Pos()).String()
			name := sel.Sel.Name
			if name == "GetAllExceptMembers" && strings.HasSuffix(expr(sel.X), ".CurrentState") {
				bulk[rel]--
			}
			if expr(sel.X) == "event" && strings.HasPrefix(name, "State") && name != "StateMember" && name != "StateEventType" {
				typ, known := mautrixStateEventTypes[name]
				if !known {
					t.Errorf("%s: audit event.%s for slidingLazyWildcardState", where, name)
					return true
				}
				anyKey := false
				if call, ok := stack[len(stack)-1].(*ast.CallExpr); ok && strings.HasSuffix(expr(call.Fun), ".CurrentState.Get") && len(call.Args) == 4 && call.Args[2] == sel {
					anyKey = expr(call.Args[3]) != `""`
				}
				checkSlidingState(t, where, typ, anyKey)
			}
			if expr(sel.X) != "event" || name != "StateEventType" {
				return true
			}
			fn := ""
			for _, p := range stack {
				if f, ok := p.(*ast.FuncDecl); ok {
					fn = f.Name.Name
				}
			}
			var source string
			switch p := stack[len(stack)-1].(type) {
			case *ast.AssignStmt:
				source = expr(p.Lhs[0])
			case *ast.KeyValueExpr:
				if lit, ok := stack[len(stack)-2].(*ast.CompositeLit); ok && expr(p.Key) == "Class" {
					for _, elt := range lit.Elts {
						if kv, ok := elt.(*ast.KeyValueExpr); ok && expr(kv.Key) == "Type" {
							source = expr(kv.Value)
						}
					}
				}
			}
			id := rel + ":" + fn + ":" + source
			if _, ok := exceptions[id]; ok {
				exceptions[id]--
				return true
			}
			switch source {
			case "rtcwire.Unstable.Slot", "rtcwire.Stable.Slot":
				source = "msc.RTCSlot"
			case "rtcwire.RoomStateEvent":
				source = "msc.CallMember"
			case "types.Slot", "typ":
				source = map[string]string{
					"internal/matrix/rtc_membership.go:openCallSlot:types.Slot": "msc.RTCSlot",
					"internal/matrix/rtc_session.go:roomCallSlotState:typ":      "msc.RTCSlot",
					"internal/matrix/banner.go:roomBannerType:typ":              "msc.RoomBanner",
					"internal/matrix/policy_server.go:RoomPolicyServer:typ":     "msc.RoomPolicy",
				}[id]
			}
			checkMSCState(t, where, source)
			return true
		})

		_, audited := bulk[rel]
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			usesState := false
			for n := range ast.Preorder(fn.Body) {
				if s, ok := n.(*ast.SelectorExpr); ok && (s.Sel.Name == "CurrentState" || expr(s) == "event.StateEventType") {
					usesState = true
					break
				}
			}
			ast.PreorderStack(fn.Body, nil, func(n ast.Node, parents []ast.Node) bool {
				s, ok := n.(*ast.SelectorExpr)
				if !ok || expr(s.X) != "msc" {
					return true
				}
				for i := len(parents) - 1; i >= 0; i-- {
					check := false
					switch p := parents[i].(type) {
					case *ast.CaseClause:
						check = audited && s.Pos() < p.Colon
					case *ast.CallExpr:
						call := expr(p.Fun)
						check = strings.Contains(call, ".CurrentState.")
					case *ast.RangeStmt:
						call := expr(p.X)
						check = usesState && (call == expr(s)+".Reads()" || call == expr(s)+".Writes()")
					}
					if check {
						checkMSCState(t, set.Position(s.Pos()).String(), expr(s))
						break
					}
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for file, count := range bulk {
		if count != 0 {
			t.Errorf("%s: audit GetAllExceptMembers coverage (expected minus actual: %d)", file, count)
		}
	}
	for site, count := range exceptions {
		if count != 0 {
			t.Errorf("stale or reused state exception: %s", site)
		}
	}
}

func checkMSCState(t *testing.T, where, source string) {
	t.Helper()
	name, _, _ := strings.Cut(strings.TrimPrefix(source, "msc."), ".")
	n, ok := map[string]msc.Name{"RTCSlot": msc.RTCSlot, "RoomPolicy": msc.RoomPolicy, "RoomBanner": msc.RoomBanner, "CallMember": msc.CallMember, "RoomImagePack": msc.RoomImagePack}[name]
	if !strings.HasPrefix(source, "msc.") || !ok || !slices.Contains(msc.RoomStates(), n) {
		t.Errorf("%s: audit state source %q and declare its msc.RoomState", where, source)
		return
	}
	for _, form := range n.Reads() {
		checkSlidingState(t, where, form, n.RoomState == msc.RoomStateAnyKey)
	}
}
