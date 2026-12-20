// SPDX-License-Identifier: AGPL-3.0-or-later

// Package attribute is an inert stand-in for go.opentelemetry.io/otel/attribute.
//
// Only livekit/protocol/livekit/types.go imports it to define TraceKey*
// constants and Trace() helper methods, which crychic never calls. Only the API
// livekit uses is provided, so any new use of the package fails to compile.
package attribute

// Key represents an attribute key.
type Key string

// String returns a KeyValue for a string value.
func (k Key) String(v string) KeyValue {
	return KeyValue{Key: k, Value: v}
}

// KeyValue holds a key and string value pair.
type KeyValue struct {
	Key   Key
	Value string
}
