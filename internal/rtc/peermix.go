// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"sync"
	"sync/atomic"

	"maunium.net/go/mautrix/id"
)

// Each remote stream is brought toward a common speech loudness, then scaled
// by the volume the user chose for its sender.
const (
	levelTargetDB = -20.0
	// levelGateDB is the loudness below which a frame counts as silence and
	// leaves the estimate alone, so pauses never raise the background noise.
	levelGateDB            = -40.0
	levelMinDB, levelMaxDB = -6.0, 12.0
	// Per 20 ms frame: the estimate follows speech over about 400 ms, a cut
	// lands within a few frames so a loud voice never blares, and a boost
	// takes about a second so breaths between words stay down.
	levelEstimateRate = 0.05
	levelCutRate      = 0.5
	levelBoostRate    = 0.02
	// limitKnee is where the mix starts to bend toward full scale instead of clipping.
	limitKnee = 0.8
)

// peerMix holds the receive-side volume of every user heard in calls.
type peerMix struct {
	mu          sync.Mutex
	peers       map[id.UserID]*peerGain
	noAutoLevel atomic.Bool
}

// peerGain is one user's volume, shared by all of their streams.
type peerGain struct {
	mix    *peerMix
	volume atomic.Uint32
}

func (m *peerMix) peer(user id.UserID) *peerGain {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.peers[user]; ok {
		return p
	}
	if m.peers == nil {
		m.peers = map[id.UserID]*peerGain{}
	}
	p := &peerGain{mix: m}
	p.volume.Store(math.Float32bits(1))
	m.peers[user] = p
	return p
}

func (m *peerMix) setVolume(user id.UserID, volume float32) {
	m.peer(user).volume.Store(math.Float32bits(max(0, volume)))
}

// gain is the volume of a stream from p, which is nil while its sender is unknown.
func (p *peerGain) gain() (volume float32, autoLevel bool) {
	if p == nil {
		return 1, true
	}
	return math.Float32frombits(p.volume.Load()), !p.mix.noAutoLevel.Load()
}

// leveler follows one stream's speech loudness; it is owned by the render thread.
type leveler struct {
	speechDB float64
	heard    bool
	gainDB   float64
}

// next takes a frame's RMS and returns the linear gain for it.
func (l *leveler) next(rms float32) float32 {
	if db := 20 * math.Log10(float64(rms)); db > levelGateDB {
		if l.heard {
			l.speechDB += (db - l.speechDB) * levelEstimateRate
		} else {
			l.speechDB, l.heard = db, true
		}
	}
	want := 0.0
	if l.heard {
		want = max(levelMinDB, min(levelMaxDB, levelTargetDB-l.speechDB))
	}
	rate := levelBoostRate
	if want < l.gainDB {
		rate = levelCutRate
	}
	l.gainDB += (want - l.gainDB) * rate
	return float32(math.Pow(10, l.gainDB/20))
}

// softLimit passes v below limitKnee and bends louder samples smoothly toward full scale.
func softLimit(v float32) float32 {
	a := math.Abs(float64(v))
	if a <= limitKnee {
		return v
	}
	y := limitKnee + (1-limitKnee)*math.Tanh((a-limitKnee)/(1-limitKnee))
	return float32(math.Copysign(y, float64(v)))
}
