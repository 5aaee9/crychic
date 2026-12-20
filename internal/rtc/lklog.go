// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	protologger "github.com/livekit/protocol/logger"
	"github.com/livekit/protocol/logger/zaputil"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/rs/zerolog"
)

// scopeLevels raises the floor for noisy scopes. pion.srtp logs every
// duplicate NACK retransmission at Info, thousands per minute on a lossy
// relay path.
var scopeLevels = map[string]zerolog.Level{
	"pion.srtp": zerolog.WarnLevel,
}

// SetLogger routes LiveKit SDK and pion logs to l at their own levels.
func SetLogger(l zerolog.Logger) {
	lksdk.SetLogger(lkLogger{l: l, scope: "livekit"})
}

type lkLogger struct {
	l     zerolog.Logger
	scope string
}

func (g lkLogger) event(e *zerolog.Event, msg string, kv []any) {
	e.Str("scope", g.scope).Fields(kv).Msg(msg)
}

func (g lkLogger) Debugw(msg string, kv ...any) { g.event(g.l.Debug(), msg, kv) }
func (g lkLogger) Infow(msg string, kv ...any)  { g.event(g.l.Info(), msg, kv) }
func (g lkLogger) Warnw(msg string, err error, kv ...any) {
	g.event(g.l.Warn().Err(err), msg, kv)
}
func (g lkLogger) Errorw(msg string, err error, kv ...any) {
	g.event(g.l.Error().Err(err), msg, kv)
}

func (g lkLogger) WithValues(kv ...any) protologger.Logger {
	g.l = g.l.With().Fields(kv).Logger()
	return g
}

func (g lkLogger) WithUnlikelyValues(kv ...any) protologger.UnlikelyLogger {
	return protologger.NewUnlikelyLogger(g, kv...)
}

func (g lkLogger) WithName(name string) protologger.Logger {
	g.scope += "." + name
	return g
}

// WithComponent receives pion scopes as "pion.<scope>" from pionlogger.
func (g lkLogger) WithComponent(component string) protologger.Logger {
	g.scope = component
	if lvl, ok := scopeLevels[component]; ok {
		g.l = g.l.Level(lvl)
	}
	return g
}

func (g lkLogger) WithCallDepth(int) protologger.Logger { return g }
func (g lkLogger) WithItemSampler() protologger.Logger  { return g }
func (g lkLogger) WithoutSampler() protologger.Logger   { return g }

func (g lkLogger) WithDeferredValues() (protologger.Logger, protologger.DeferredFieldResolver) {
	return g, zaputil.NoOpDeferrer{}
}
