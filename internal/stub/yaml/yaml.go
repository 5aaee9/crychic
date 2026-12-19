// SPDX-License-Identifier: AGPL-3.0-or-later

// Package yaml forwards gopkg.in/yaml.v3 to go.yaml.in/yaml/v3.
//
// go.yaml.in/yaml/v3 is the maintained continuation of gopkg.in/yaml.v3 with
// the same exported API, so aliasing it links one copy of the YAML library
// instead of two. Only livekit/protocol imports the old path, from code
// crychic does not call.
package yaml

import (
	"io"

	y "go.yaml.in/yaml/v3"
)

type (
	Decoder     = y.Decoder
	Encoder     = y.Encoder
	IsZeroer    = y.IsZeroer
	Kind        = y.Kind
	Marshaler   = y.Marshaler
	Node        = y.Node
	Style       = y.Style
	TypeError   = y.TypeError
	Unmarshaler = y.Unmarshaler
)

const (
	DocumentNode = y.DocumentNode
	SequenceNode = y.SequenceNode
	MappingNode  = y.MappingNode
	ScalarNode   = y.ScalarNode
	AliasNode    = y.AliasNode

	TaggedStyle       = y.TaggedStyle
	DoubleQuotedStyle = y.DoubleQuotedStyle
	SingleQuotedStyle = y.SingleQuotedStyle
	LiteralStyle      = y.LiteralStyle
	FoldedStyle       = y.FoldedStyle
	FlowStyle         = y.FlowStyle
)

// Marshal serializes in as YAML.
func Marshal(in any) ([]byte, error) { return y.Marshal(in) }

// Unmarshal decodes the first YAML document in in into out.
func Unmarshal(in []byte, out any) error { return y.Unmarshal(in, out) }

// NewDecoder returns a decoder that reads from r.
func NewDecoder(r io.Reader) *Decoder { return y.NewDecoder(r) }

// NewEncoder returns an encoder that writes to w.
func NewEncoder(w io.Writer) *Encoder { return y.NewEncoder(w) }
