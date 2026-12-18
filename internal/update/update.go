// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package update connects official builds to their release channel's feed.
package update

import (
	"net/http"
	"os/exec"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/nsgo-dev/nsgo/updater/updatehttp"

	"crychic"
	"crychic/internal/config"
)

const feedBase = "https://updates.crychic.moe/"

// mirror serves the GitHub release packages from R2 through Cloudflare's
// cache; a Cloudflare rewrite rule maps each mirrored URL to its object.
const mirror = feedBase + "m/"

// publicKeys verify the feeds. The secret key is in CI, and split 2-of-3
// among the maintainers for recovery.
var publicKeys = []string{
	"mldsa65-ed25519:+ggCk3MiHKnEajoJcYHY+w6S0fSCLe9xG3iQFwiZdh86CwRE0Fj+xdfPoc22/pCv4zjQ6Ftz5H3EFk8pamKeOB4/Ak7tvYzvTg9um7UifNjGOnfoSmUi1vhf5N9IjFWnYzo5U1f4io9MwIUIvUVkGNNywFhJmaa/JIan0NLDgYZjtaC+PoMyWchpDwF4TxxJ38CHeZQR5hC/sbrhxZTi3vx+JfXP4Ki9zBIEqdiuXiczKhr1/jDeZA3cwcKLw4S3GgCLeDeynyOdyvrPheVN9pjpGZxewcNMTiCC0Nkgg8uOSMKnoX6b2KOCi5K/gpfbzdyQ+vkZXm7JVpuePe1iBAHOMs8El2ZtcwG/eDgXGC9P6wpwKDepMPHtMkMM6OUBxlddAu8PghDbtNPEC8fnaQFqqWNryeFgLXrjhgWfXisuiujN2ZbGDDvOF/B7lgwn2YJS4ruiDFX3JYpYqXnp7+M+RVNVnOsaoymLbNIw7EG5rNPikVLQB6lh2XbM4ecxp/CamnGt6/9MY4kYa3hoyc8LMs9y80mteJCqaKT/3uZPEbj/0T0iBpJvh3PTzW830iGqJp8TwqJ0LXX/FdBBpEfjrYXa/3dCFAWTKN/HBx1c186WgK+rRNHA8qeIf8nl7JNZtEVInSxz3IY5+4IJq6QU6f+smWqIRvqj1kiwM7SMr4GLEYDEiKpcI/7dN5YgvS1p1C6uTL6Qb8/CSqFQqdlHwC7qRU6qQKjZzG5Fpw9/KX75FmpBpDEKp/trBaQ3+Wf+1CUcg66jmQAVT8UQ8FL8DV5hPd1J2wHaBXX+pwMLK5BFmU72OdndLAW1y47iQYHh3FjjvmS3LbT0IrrnzTWmzh11b3/FKgw/PQpmxieXoM3M3wYXVkh/h488rbt0pM4EK5CN4v24YCe9v3UmiD4iacPB0YobSqoRdr8LVXFX05j+5sT++N6KM/HjE/zKwEzcn4EUzMYfdshlQt6Y+jtjz2IcrkB+3i1JHEw/a906yHKdwQaCWxca9SHu0D+NmSUURH5/5VBAgisK+Xp0QfB4a+oGrXHP7ry/fcbrnW+jZ1Wcu2EQVaLtSanrv8aYpG+NejzeoclxEESpsSo2P7ALMfRZVYhJacWwlQIEdd+o1FxUbgdPTOrlB2eRkOoJWQQnWpirANRZbjYA25P6VMdcywFx3clvLNQNsaL1CWBhiJWTcFMVopzH0In7oiAv5s9LVVEVh7MWUoLuS7+TKfY2q8TJVXY24T86PtDtyhnncSvoZMLzYO6W8UJCsNyoqp/4rZnCT7KlIvIRE+2Cj9aoYbilLN4SEJgaGAw5NesGSKnyPHWUVAJhHZ167cQEarkIpSA5Hqa9iWs/4rklHLC/4ZrYwoGWYcD7DzrtgES2wy6BDedPDp1O6BlMfVPOnTZghsX5OI0yoki3QsulkTHLeDYDk8d0o0YWcru2o/3O5BXLNdfqR6VS81jf9KGD5Yb5tIo4MFVHZfz7tYTxtoqIuowbTl54cQ+bWctQ1AamBMUp8WEXqS+3OiRt3SIJ31HjubGJ9qgAxbhVwQtcbUujlJl71VyzrJ/GL9L0DGid+ynp1kX+MvJFVOfUsTM6p2GP+/8Vw7UMoi2Ugx1TSm5mKRUZqQsKJUkhMVHxTS5BA9KKWcdk/MAoDRWfQAHSleuPSDp7y4wZtpm+q47da5XTYDqo4/A7RXf2EaC1Bi2kQgmnoGx6/ccSbYkYA458Ko5rhuCEvnmABHq8mffaeZ08cLCcGG9dUlVfh0ne/tIdUdbs3bGOflhM1pzqFMMe7Z0z1G2GCp0jJTe3+wO7J4zbwLIq6ndzX6ab9/7iTJw9Uo9yO9TL2zligOvFjqqKTzSNblVdiwM7pjLRqPLuuQeN5M9qKR0yx2Dd2TzJ9PmsOj5cvs3r7IJ6Edq6Ix4vvoG0a24SVzPfM7aXR5cAJ5WPrz/CBT4q5QzDsnvv5buGTqve+D3Scl7DANMFLYgztzacw23WPa+8Gsh0fChJV6IdDWuF7tt6yEMtNcS8Ea5SvcEqfUMQxBXmm8AElVhaVXl/UvpVvh27eG/9TkGcw24l3wXxI5dJTsCB2RJosOqgaRIBjIB7qffj8o72g1BZ/qBzYgYdhEzj4vOZODc9TyACzU//nQqVGs2Jgqo7JHtKEHKbDSilagfP5V2JQoK8g5nwFelE1uwEaFm6jh+lHX+0h8eT1By+Ji9O9Vv5L11A+s4bAc/tcPk9ud8QLPy7o9kfQs4CPbp7N1C2A98IhTe4jSA+4GV3h7XiYEt6byCBghhW+CVUDtSELCJFM5/aB7V5cfZtPFLyPZdqp+JOCwuJhE1gAMqxU2VrWNW1roVLEM2wtv3oboEKR3Qe3uuZ15Zvl1yBp16GzI3QLAKUuzfB3Gwa2pOEf5QIUgdRbyzz424w/dCRF9NFgh5tZ64K38a2c4sjNdQ9GThld4HZxoNNcSulDS2Iyz0FJNjwOC9xNoFExBz7jjHk6Hp/1bf65MW0+oQhePG+IfqPivd/eBNh/13GfNCxSMomleKww+MQNcHddLhxH7b0ZYmkGgm43MgN26Yv1z3Kmhsc8Mua3qWLZen22if4+PTqdOU3nxvjSlsQTSUOnOFN7qOr9ZiaMCTRYDbMI4WL+S1vhi5zBg==",
}

// Config is how a build of channel updates, or false when it must not:
// development builds name no channel.
func Config(channel string, keys []string) (updater.Config, bool) {
	if len(keys) == 0 {
		return updater.Config{}, false
	}
	switch channel {
	case "release", "beta", "canary":
	default:
		return updater.Config{}, false
	}
	return updater.Config{
		Feed: feedBase + "release.yaml",
		Feeds: map[string]string{
			"beta":   feedBase + "beta.yaml",
			"canary": feedBase + "canary.yaml",
		},
		Keys:    keys,
		Mirrors: []string{mirror},
		Policy:  policy,
		// Beta also reads the release feed, whose releases follow their betas.
		// Canary reads only main's builds.
		Channels: map[string][]string{"beta": {""}, "canary": {}},
		// No Schedule: Crychic checks on its own and shows its own interface,
		// where the updater's schedule would show NSGo's alerts.
	}, true
}

// lookPath is replaced in tests.
var lookPath = exec.LookPath

// policy keeps NSGo's default, except that a copy keeps hearing of releases
// when the package manager probes failed without naming an owner, and a
// direct package offers the page where pkexec, which installs it, is missing.
func policy(o updater.Origin) updater.Action {
	if o.Kind == updater.OriginUnknown && o.Manager == "" {
		return updater.ActionPage
	}
	action := updater.DefaultPolicy(o)
	if action == updater.ActionPackage && (o.Manager == "dpkg" || o.Manager == "pacman") {
		if _, err := lookPath("pkexec"); err != nil {
			return updater.ActionPage
		}
	}
	return action
}

// Configure must run before nsgo.Run.
func Configure() (bool, error) {
	c, ok := Config(crychic.Channel, publicKeys)
	if !ok {
		return false, nil
	}
	if err := updater.Configure(c); err != nil {
		return false, err
	}
	// The default transport follows the user's proxy settings.
	updatehttp.Use(&http.Client{Transport: userAgent{http.DefaultTransport}})
	return true, nil
}

// userAgent names the app, which the update host's firewall expects.
type userAgent struct{ base http.RoundTripper }

func (t userAgent) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", "Crychic/"+crychic.Version)
	return t.base.RoundTrip(req)
}

// SubscribeOnce puts a new installation on its build's channel. Later the
// channel is the user's choice, including after an update moves a beta
// installation onto a release build.
func SubscribeOnce(cx *core.Scope, prefs *config.PrefsStore) {
	if prefs.Get().UpdateChannelSet || !updater.Status(cx).Capability.Channels {
		return
	}
	channel := crychic.Channel
	if channel == "release" {
		// The updater's default stream carries releases.
		channel = ""
	}
	updater.SetChannel(cx, channel)
	prefs.Save(func(p *config.Preferences) { p.UpdateChannelSet = true })
}
