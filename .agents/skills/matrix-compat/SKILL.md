---
name: matrix-compat
description: Declare and maintain Crychic's Matrix compatibility surface in internal/spec and internal/msc. Use when adding or changing an identifier from an MSC or a vendor namespace, working around another homeserver's or client's behaviour, checking whether an MSC was merged, released, superseded or abandoned, reviewing a new spec release, or raising the oldest supported spec version.
---

# Matrix compatibility

The spec is the baseline Crychic follows; MSCs are changes to it. `internal/spec` records the spec: the releases Crychic supports and targets, and the tree of its sections. `internal/msc` records each MSC Crychic implements, the spec sections it amends, and the identifiers it defines. Tests in both packages enforce them.
Put each fact in code that a test checks. Prose alone gets forgotten.

## Spec sources

The dev shell (`nix/dev/flake.nix`, locked in `nix/dev/flake.lock`) pins three sources and exports their store paths:

| Variable | Input | Holds |
|---|---|---|
| `MATRIX_SPEC` | `matrix-spec-target`, a release tag | the release `spec.Target` names |
| `MATRIX_SPEC_MAIN` | `matrix-spec-main` | the spec's main branch: next release's sections, newsfragments |
| `MATRIX_SPEC_PROPOSALS` | `matrix-spec-proposals` | merged proposals under `proposals/`; open ones are only on GitHub |

Update the main branches with `nix flake update --flake ./nix/dev matrix-spec-main matrix-spec-proposals`, then regenerate (below). `refs/matrix-spec` is an unpinned local copy; prefer the variables.

## What internal/spec holds

- `spec.Floor`: the oldest spec release Crychic supports. hicli refuses homeservers that do not advertise it. Handwritten.
- `spec.Target`: the release Crychic conforms to, and `spec.Next`: the release main is preparing. Generated from `MATRIX_SPEC`; never edit them by hand.
- `spec.Section`: one part of the spec, with `Title`, `Doc`, `Anchor` (its URL is `https://spec.matrix.org/<release>/<Doc>/#<Anchor>`), `Parent`, `DesktopRequired` (core Client-Server sections, the modules the Desktop feature profile requires, and supporting documents) and `Since` (the spec's `added-in` marker, or `Next` for sections only main has).
- The tree, in `*_gen.go`: Client-Server core sections and their subsections (`EventsSyncing`, `RoomsPermissions`), modules and their subsections except generic ones such as "Client behaviour" (`E2EESharingKeysBetweenUsers`), room versions (`RoomV12ClientConsiderations`), Olm, Megolm, the appendices (`Appendix…`) and the server-server API (`Federation…`). Identifiers are the parent's followed by the title; `rootNames` in `internal/spec/internal/gen` shortens a few roots (`E2EE`, `VoIP`, `MatrixRTC`).

- `conformance` in `internal/spec/conformance.go`: how Crychic implements each top-level Client-Server section a desktop client must, as `implemented`, `partial` or `notApplicable` with a `Ref`. Tests reject a missing or extra section and a `missing` entry, and check that every `internal/….go` path a `Ref` names exists. When a regenerated tree adds a required module, add its entry; when work closes a `partial`, update it in the same commit.

Regenerate in the dev shell, and review the `*_gen.go` diff: a renamed heading renames its identifier, and the compiler then points at every `amends` to fix.

```sh
go generate ./internal/spec
```

`names_gen.go` is the inventory: per section, the identifiers Target's text and embedded API and event definitions name (`m.*` names, error codes, property names, endpoint paths, code-span words), those only main names, and those of the identity, application service and push gateway APIs. `nix flake check` regenerates everything from the locked inputs and fails when the committed files differ.

The generator fails when a feature-profile row names no module or two sections get one identifier, and warns when a section marked as added in a release up to `Target` is missing from `MATRIX_SPEC`.

## What internal/msc holds

- `MSCNNNN.amends(spec.X, ...)`: the spec sections the proposal changes or adds to. Every proposal has one. Pick the deepest section that covers the change, such as `spec.EventsSyncing` rather than `spec.Events`. A proposal that adds something the spec has no section for amends the closest one, for example a new msgtype amends `spec.InstantMessaging`.
- `msc.Proposal`: one file per MSC, `internal/msc/mscNNNN.go`, registered with `register`. `Status` is `Open`, `Accepted`, `Unreleased`, `Released` or `Abandoned`. `Spec` is the first spec release that contains the MSC, and is set only when the status is `Released`.
- `msc.Name`: one identifier with its `Stable` and `Unstable` forms, declared with `MSCNNNN.define(Name{...})`. The identifier can be an event type, a content, capability or profile key, an error code or an endpoint prefix. `Write` says which forms Crychic writes. Callers use `Reads()` (stable first) and `Writes()`, or `ReadForm()` and `WriteForm()` for the first of each, and never pick a form by hand.
- `MSCNNNN.adopt(mautrix.FeatureX)`: a `/versions` flag mautrix already names. Code outside `internal/msc` never uses `mautrix.Feature*` or `mautrix.UnstableFeature` directly.
- `MSCNNNN.uses("StateMSC4391BotCommand", ...)` / `Vendor.uses(...)`: the mautrix identifiers that implement the proposal or extension. These are event types, content fields and response fields named with `MSC<N>`, `Unstable` or `Beeper`, and unmarked ones such as `ToDeviceSecretPush` when you know them.
- `Name.Keep`: a compat ref explaining why an unstable form must outlive `Floor`, for example because Element still reads it.
- `MSCNNNN.feature(flag)`: the proposal's `/versions` flag. It also counts as supported once the server advertises `Spec`. A plain `mautrix.UnstableFeature` is only for flags that must not stand for a spec release, such as legacy-draft detection.
- `msc.Vendor`: an implementation whose own extensions no MSC defines, declared in `internal/msc/vendor_<name>.go` as `var Synapse = vendor("Synapse", "element-hq/synapse")`. Its names use `Synapse.define(Name{Unstable: ...})`.
- `moe.crychic.*`: Crychic's own namespace for local markers that are never sent to other clients, such as `prev_batch` markers. It is the only namespace that may appear outside `internal/msc`. Renaming a stored marker needs a hicli schema upgrade.
- `// compat(<ref>)`: a comment line on code that exists because of another implementation. `ref` is an upstream issue (`matrix-org/synapse#4780`), an MSC (`msc4095`), or the implementation when no issue exists (`synapse`, `element-x`, `continuwuity`). Prefer an issue, because an issue can be checked later.

## What the tests enforce

`go test ./internal/msc` fails when:

- A string literal or struct tag outside `internal/msc` contains a proposal-prefixed identifier (`mscNNNN`), or a reverse-DNS identifier: a top-level domain followed by at least two labels, such as `im.ponies.room_emotes` or `io.element.synapse.soft_failed`. Host names, which end in a top-level domain, do not match. `allowedNamespaces` exempts `moe.crychic.` and non-Matrix namespaces such as `org.gnome.`, and every entry must give a reason. `allowedLiterals` exempts only gomuks' own RPC field.
- A comment names another implementation (Synapse, Element, Continuwuity, Famedly, Beeper and others in `vendorName`) without a `compat(...)` tag. It also fails when a tag is malformed, or names an MSC that is not registered.
- A string in the code names an `m.*` identifier that `spec.Target` does not define (`spec.Released`) and no registered `Name` declares. Names only the spec's main branch defines need their MSC's `Name` too. gjson paths count only their escaped-dot keys.
- A `Released` proposal at or below `spec.Target` has a stable form that none of its `amends` sections' top-level sections defines (`msc.Name.Section`). Amend the section that defines it, or, if the spec defines no such name, stop writing it and tell the user.
- A proposal names no section with `amends`, or a `Released` one amends a section whose `Since` is after the proposal's `Spec`.
- A `Released` proposal at or below `spec.Floor` still has an unstable form, a `feature` flag, or a `compat(mscNNNN)` workaround.
- Code checks `mautrix.SpecV1x` at or below `spec.Floor`.
- Code uses `mautrix.Feature*` or `mautrix.UnstableFeature` outside `internal/msc`.
- Code uses a mautrix identifier or field marked `MSC<N>`, `Unstable` or `Beeper` that no `uses(...)` lists, or a listed name is no longer used anywhere.
- Proposal numbers repeat, a title is missing, or `Status` and `Spec` disagree.

The failure message says what to change. Follow it. Do not add to `allowedLiterals` to silence it.

## Add an MSC identifier

1. Check the MSC's state (see "Check an MSC's lifecycle"), then create or extend `internal/msc/mscNNNN.go`. Copy the title exactly from the PR.
2. Reuse mautrix constants for forms it already names, for example `event.EventUnstablePollStart.Type`.
3. Choose `Write`. `WriteUnstable` is the default while the MSC is unmerged. Use `WriteBoth` when the clients we interoperate with read different forms, and say which clients in a comment. `WriteNone` is for names that are only read, or that mirror the form of the event being answered.
4. In feature code, read through `Reads()` (escape gjson paths with `gjson.Escape`) and write through `Writes()`. Pass SQL names as parameters. Never use struct tags for proposal keys, because tags cannot reference constants. Decode through a map or gjson instead.
5. Tests outside `internal/msc` keep the raw wire strings, so that a typo in the registry fails them.

## Add a vendor extension

When another implementation defines an identifier without an MSC, declare it in `internal/msc/vendor_<name>.go` and use the `msc.Name`. If an MSC later adopts it, move it into that MSC's file.

## Add a vendor workaround

Write a comment that explains the behaviour, and end it with `// compat(<ref>)`. Search the vendor's tracker for an issue first:

```sh
gh search issues --repo element-hq/synapse "<symptom>" --limit 5
```

If the workaround belongs to an MSC that is still unstable, tag the MSC instead.

## Check for upstream drift

Run from the repository root, with `gh` signed in:

```sh
nix run .#matrix-drift
```

It reports a spec release newer than `spec.Target`, and every registered proposal whose `Status` or `Spec` disagrees with its pull request and the locked spec main branch, using the table below; it exits 1 on drift. It reads main as locked, so update `matrix-spec-main` first (see "Spec sources"). Act on each line as that section says: a new release starts "Review a new spec release", an obsolete proposal needs its successor found and the user told before any code changes.

## Check an MSC's lifecycle

```sh
gh api repos/matrix-org/matrix-spec-proposals/pulls/<N> --jq '{title, state, merged, labels: [.labels[].name]}'
ls "$MATRIX_SPEC_PROPOSALS"/proposals/<N>-*.md         # merged, as of the lock
rg -l 'MSC<N>\b' "$MATRIX_SPEC_MAIN"/changelogs         # merged, unreleased newsfragments
rg -l 'MSC<N>\b' "$MATRIX_SPEC_MAIN"/content/changelog  # released, in that version
```

| Evidence | Status |
|---|---|
| PR open | `Open` |
| merged, or `disposition-merge` + `finished-final-comment-period`, and not in the spec yet (`spec-pr-missing` / `spec-pr-in-review`) | `Accepted` |
| a newsfragment mentions it | `Unreleased` |
| `content/changelog/vX.Y.md` mentions it | `Released` with `Spec: mautrix.SpecV1Y` |
| closed unmerged, `abandoned`, `rejected`, `obsolete` or `disposition-close` | `Abandoned` |

For `obsolete`, find the successor MSC in the PR body or comments, and tell the user before changing any code.
When a proposal becomes `Released`, review its `Write` policy: writing only the unstable form of a released name is usually wrong now. Its `feature` flags pick up `Spec` on their own.

## Review a new spec release

Follow Ruma's practice (for example ruma/ruma#2514, "Implement Matrix 1.19 changes"). Raising `Target` is a code change the tests gate:

1. Move `matrix-spec-target` in `nix/dev/flake.nix` to the `vX.Y` tag, run `nix flake lock ./nix/dev`, re-enter the dev shell and `go generate ./internal/spec`. `spec.Target` follows, and `changelog_gen.go` now holds the entries of `"$MATRIX_SPEC"/content/changelog/vX.Y.md` for the Client-Server API, Server-Server API, Room Versions, Olm & Megolm and Appendices (`reviewedAPIs` in the generator). Review the section diff and fix the `amends` the compiler reports.
2. Replace `reviews` in `internal/spec/changelog.go`: one entry per change, keyed by its section and first spec pull request. `go test ./internal/spec` lists the missing and stale ones.
   - `implemented(ref)`: the commit, or the mautrix package, that does what the change says. Check the code; do not infer it from an MSC being registered.
   - `notApplicable(why)`: typos, links, rewording, OpenAPI tidying, server-only behaviour. Most clarifications carry no MSC and still matter, so read the spec diff before choosing this.
   - `missing(what)`: what Crychic does differently, naming the function.
3. Update the registry for every MSC the release names: `go test ./internal/msc` requires each registered one to be `Released` with `Spec` equal to `Target`, and each implemented one to be registered. Review its `Write` policy too.
4. Show the user the `missing` entries and any spec gaps found on the way. Opening GitHub issues for them, and fixing them, needs their approval.

## Raise the floor

1. Ask the user first. `Floor` also changes which homeservers can log in.
2. Change `spec.Floor`, then run `go test ./internal/msc`. Every failure names a fallback, a flag check or a workaround that is now dead. Remove that code together with its tests.
3. Also search for `mautrix.Feature*` checks whose `SpecVersion` is at or below the new floor. The tests cannot see those.

## Gaps the tests do not cover

- mautrix identifiers that implement a proposal but carry no marker, such as `event.ToDeviceSecretPush`. List them with `uses(...)` when you find them.
- Behaviour workarounds whose comments name no implementation.

- Namespaces whose first label is missing from `topLevelDomains` in `guard_test.go`. Add that label when a new vendor shows up.
- Identifiers in hicli's `.sql` migrations. Past migrations are not changed.
- Whether `Status` is still current. Re-check before relying on it.
- Whether a `compat` workaround is still needed. Check the linked issue.

## Verify

```sh
direnv exec . go test -tags 'goolm sqlite_fts5' ./internal/spec/... ./internal/msc ./internal/hicli/... ./internal/matrix/...
GOFLAGS='-tags=goolm,sqlite_fts5' direnv exec . go tool nsgo check
```

A green test run does not show that the wire behaviour works. Report a Matrix behaviour as verified only when it was exercised against a real account in this session.
