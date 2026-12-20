// SPDX-License-Identifier: AGPL-3.0-or-later

// Package promauto is an inert stand-in for github.com/prometheus/client_golang/prometheus/promauto.
//
// Only livekit/protocol/utils/configutil calls NewCounterVec and NewGaugeVec
// at package init time, and crychic never uses configutil.
package promauto

import "github.com/prometheus/client_golang/prometheus"

// NewCounterVec returns an inert CounterVec without registering any collector.
func NewCounterVec(prometheus.CounterOpts, []string) *prometheus.CounterVec {
	return &prometheus.CounterVec{}
}

// NewGaugeVec returns an inert GaugeVec without registering any collector.
func NewGaugeVec(prometheus.GaugeOpts, []string) *prometheus.GaugeVec {
	return &prometheus.GaugeVec{}
}
