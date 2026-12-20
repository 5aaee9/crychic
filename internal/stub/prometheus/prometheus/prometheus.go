// SPDX-License-Identifier: AGPL-3.0-or-later

// Package prometheus is an inert stand-in for github.com/prometheus/client_golang/prometheus.
//
// Only livekit/protocol/utils/configutil imports this package (for package-level
// config reload metrics), and crychic never uses configutil. Without the stub,
// prometheus's init() registers process and Go collectors on every startup and
// pulls in procfs, common, client_model, and goautoneg. Only the API configutil
// uses is provided, so any new use of the package fails to compile.
package prometheus

// Opts mirrors the subset of prometheus.Opts set by configutil.
type Opts struct {
	Namespace string
	Subsystem string
	Name      string
	Help      string
}

// CounterOpts mirrors prometheus.CounterOpts.
type CounterOpts Opts

// GaugeOpts mirrors prometheus.GaugeOpts.
type GaugeOpts Opts

// Counter is a no-op counter.
type Counter interface {
	Inc()
}

// Gauge is a no-op gauge.
type Gauge interface {
	Set(float64)
}

type noopMetric struct{}

func (noopMetric) Inc()        {}
func (noopMetric) Set(float64) {}

// CounterVec is an inert stand-in for prometheus.CounterVec.
type CounterVec struct{}

// WithLabelValues returns a no-op Counter.
func (*CounterVec) WithLabelValues(...string) Counter { return noopMetric{} }

// GaugeVec is an inert stand-in for prometheus.GaugeVec.
type GaugeVec struct{}

// WithLabelValues returns a no-op Gauge.
func (*GaugeVec) WithLabelValues(...string) Gauge { return noopMetric{} }
