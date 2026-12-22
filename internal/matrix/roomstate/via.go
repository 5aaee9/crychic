// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"cmp"
	"crychic/internal/state"
	"net"
	"slices"
	"strings"

	"maunium.net/go/mautrix/id"
)

// maxVia is how many via servers a link to an event carries.
const maxVia = 3

// Via lists servers that can lead to a room for a link to one of its
// events: that of self, who is in it, that of its highest-powered member,
// those with the most members, then that of sender, the original sender. It
// skips IP addresses and keeps at most maxVia, and unlike a room ID's
// server part also works for rooms whose IDs have none.
func Via(self, sender id.UserID, members []state.Member) []string {
	var via []string
	add := func(server string) {
		if len(via) < maxVia && server != "" && !isIPServer(server) && !slices.Contains(via, server) {
			via = append(via, server)
		}
	}
	add(self.Homeserver())
	var top state.Member
	for _, m := range members {
		if m.PowerLevel > top.PowerLevel {
			top = m
		}
	}
	add(top.UserID.Homeserver())
	counts := map[string]int{}
	for _, m := range members {
		counts[m.UserID.Homeserver()]++
	}
	servers := make([]string, 0, len(counts))
	for server := range counts {
		servers = append(servers, server)
	}
	slices.SortFunc(servers, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	})
	for _, server := range servers {
		add(server)
	}
	add(sender.Homeserver())
	return via
}

// isIPServer reports whether server, a server name, is an IP address, which
// is no use for routing once the server moves.
func isIPServer(server string) bool {
	host := server
	if h, _, err := net.SplitHostPort(server); err == nil {
		host = h
	}
	return net.ParseIP(strings.Trim(host, "[]")) != nil
}
