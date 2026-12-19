// SPDX-License-Identifier: AGPL-3.0-or-later

// Package protoyaml is an inert stand-in for buf.build/go/protoyaml.
//
// The upstream package pulls in protovalidate and cel-go, but crychic only
// links it through livekit/protocol's YAML hooks, which it never calls.
// Every entry point returns ErrStubbed so an unexpected caller fails loudly
// instead of getting subtly different behavior. Only the API livekit uses is
// provided, so any new use of the package fails to compile.
package protoyaml

import (
	"errors"

	"google.golang.org/protobuf/proto"
)

// ErrStubbed is returned by every function in this package.
var ErrStubbed = errors.New("buf.build/go/protoyaml is stubbed out in crychic")

// Marshal always fails with ErrStubbed.
func Marshal(proto.Message) ([]byte, error) { return nil, ErrStubbed }

// MarshalOptions mirrors the upstream options livekit sets.
type MarshalOptions struct {
	UseProtoNames bool
}

// Marshal always fails with ErrStubbed.
func (MarshalOptions) Marshal(proto.Message) ([]byte, error) { return nil, ErrStubbed }

// Unmarshal always fails with ErrStubbed.
func Unmarshal([]byte, proto.Message) error { return ErrStubbed }
