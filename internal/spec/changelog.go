// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package spec

// Change is an entry of a release's changelog.
type Change struct {
	// API is the changelog section, such as "Client-Server API".
	API      string
	Category string
	Text     string
	// PRs are the spec pull requests; the first identifies the change.
	PRs []int
	// MSCs are the proposals the entry names.
	MSCs []int
}

// TargetChanges lists Target's changelog entries for the APIs Crychic uses.
func TargetChanges() []Change { return targetChanges }

// ChangeKey identifies a change within a release's changelog.
type ChangeKey struct {
	API string
	PR  int
}

func (c Change) Key() ChangeKey { return ChangeKey{c.API, c.PRs[0]} }

// Disposition is how Crychic handles a change.
type Disposition uint8

const (
	// Implemented means Crychic does what the change says.
	Implemented Disposition = iota + 1
	// NotApplicable means the change asks nothing of a client.
	NotApplicable
	// Partial means Crychic does some of what the change says.
	Partial
	// Missing means Crychic does not follow the change yet.
	Missing
	// WontImplement means Crychic intentionally does not implement the feature.
	WontImplement
)

// Review is how Crychic handles one change.
type Review struct {
	Disposition Disposition
	// Ref backs the disposition: the commit, files or library that do the
	// work, why it does not apply, or what is missing.
	Ref string
}

func implemented(ref string) Review   { return Review{Implemented, ref} }
func notApplicable(why string) Review { return Review{NotApplicable, why} }
func partial(what string) Review      { return Review{Partial, what} }
func missing(what string) Review      { return Review{Missing, what} }
func wontImplement(why string) Review { return Review{WontImplement, why} }

// Reviewed returns how Crychic handles c.
func Reviewed(c Change) (Review, bool) {
	r, ok := reviews[c.Key()]
	return r, ok
}

const (
	clientServerAPI = "Client-Server API"
	serverServerAPI = "Server-Server API"
	roomVersionsAPI = "Room Versions"
	olmMegolmAPI    = "Olm & Megolm"
	appendicesAPI   = "Appendices"
)

// reviews covers every entry of targetChanges. Raising Target replaces it
// with the next release's.
var reviews = map[ChangeKey]Review{
	{clientServerAPI, 2367}: implemented("a59833c1"),
	{clientServerAPI, 2345}: implemented("072b3f21"),
	{clientServerAPI, 2354}: implemented("c4966324"),
	{clientServerAPI, 2392}: implemented("internal/matrix/directory.go lists rooms in the order the server returns"),
	{clientServerAPI, 2397}: implemented("e08efc18"),
	{clientServerAPI, 2399}: implemented("5b280308, a10d9415"),
	{clientServerAPI, 2344}: implemented("mautrix crypto/verificationhelper"),
	{clientServerAPI, 2347}: notApplicable("describes the formats the spec already used"),
	{clientServerAPI, 2348}: notApplicable("reorders the error code list"),
	{clientServerAPI, 2351}: notApplicable("typos"),
	{clientServerAPI, 2352}: implemented("28cd2472, internal/ui/details.go, internal/matrix/details.go"),
	{clientServerAPI, 2371}: notApplicable("Crychic already decrypts m.room.encrypted wherever messages appear"),
	{clientServerAPI, 2372}: implemented("938955a8"),
	{clientServerAPI, 2377}: notApplicable("Crychic keeps mxc URIs opaque and never builds a path from one"),
	{clientServerAPI, 2379}: notApplicable("adds a link"),
	{clientServerAPI, 2381}: notApplicable("adds links"),
	{clientServerAPI, 2382}: notApplicable("rewords an example"),
	{clientServerAPI, 2383}: notApplicable("rewording"),
	{clientServerAPI, 2386}: notApplicable("removes unused OpenAPI definitions"),
	{clientServerAPI, 2398}: implemented("mautrix crypto/attachment"),

	{serverServerAPI, 2392}: notApplicable("server behaviour"),
	{serverServerAPI, 2326}: notApplicable("server behaviour"),
	{serverServerAPI, 2334}: notApplicable("server behaviour"),
	{serverServerAPI, 2341}: notApplicable("server behaviour"),
	{serverServerAPI, 2351}: notApplicable("typos"),
	{serverServerAPI, 2385}: notApplicable("server behaviour"),

	{roomVersionsAPI, 2351}: notApplicable("typos"),

	{olmMegolmAPI, 2361}: notApplicable("updates links"),
	{olmMegolmAPI, 2369}: notApplicable("typos"),
	{olmMegolmAPI, 2387}: notApplicable("updates a link"),

	{appendicesAPI, 2368}: notApplicable("rewrites the grammar without changing canonical JSON"),
	{appendicesAPI, 2369}: notApplicable("typos"),
	{appendicesAPI, 2395}: implemented("internal/matrix/mentions.go"),
	{appendicesAPI, 2398}: implemented("mautrix crypto/attachment"),
}
