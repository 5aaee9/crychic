// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package update connects official builds to their release channel's feed.
package update

import (
	"net/http"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/nsgo-dev/nsgo/updater/updatehttp"

	"crychic"
	"crychic/internal/config"
)

const feedBase = "https://updates.crychic.moe/"

// publicKeys verify the feeds. None leaves updates off.
var publicKeys []string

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
		Keys: keys,
		// Beta also reads the release feed, whose releases follow their betas.
		// Canary reads only main's builds.
		Channels: map[string][]string{"beta": {""}, "canary": {}},
		Schedule: &updater.Schedule{Checks: true},
	}, true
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
