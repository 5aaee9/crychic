---
name: crychic-release
description: Follow Crychic's non-linear branching, versioning, tagging, and Go fork maintenance rules when preparing or publishing canary, beta, or stable releases, cherry-picking fixes onto stable-maintenance, or pinning/backporting crychic-dev forks.
---

# Crychic Release Process

Crychic uses a non-linear release model. `VERSION` at the repository root is the single source of truth for `nix/lib/version.nix`, `.github/workflows/ci.yml`, and `.github/workflows/release.yml`.

## Branch Topology

| Branch | Channel | `VERSION` | Tagging & Publishing |
| --- | --- | --- | --- |
| `main` | Canary | Always `canary` | Push triggers `.github/workflows/ci.yml`; `gate` publishes a Canary only when flake outputs differ from `canary` |
| `canary` | Canary (flake) | `canary` | Points at the last published Canary commit; only `crychic-ci[bot]` moves it, by force push, after Cachix has the package |
| `beta` | Beta | `X.Y.Z-beta.N` | Each merge advance gets tag `vX.Y.Z-beta.N` at branch tip |
| `stable-maintenance` | None (staging) | Current `X.Y.Z` (or `canary` until prep) | Cherry-pick target for small fixes; push runs checks only in `ci.yml` |
| `stable` | Stable | `X.Y.Z` | Each merge advance gets tag `vX.Y.Z` at branch tip |

There is a single `stable-maintenance` branch maintaining the active stable line only.

## Hard Rules

- **One-way flow**: never merge or rebase `beta`, `stable-maintenance`, or `stable` back into `main`.
- **canary is CI-only**: never push, merge into, or open pull requests against `canary`. `crychic-ci[bot]` force-pushes it from `.github/workflows/ci.yml` with a lease on the commit the gate compared against, and a ruleset blocks everyone else.
- **No history rewrites**: never rebase, amend, or force-push published commits on `beta`, `stable-maintenance`, or `stable`.
- **No auto-update merges on stable**: never merge `auto/update` PRs (from `.github/workflows/update.yml`) into `stable-maintenance` or `stable`; those track upstream and `$fork@crychic`.
- **No schema upgrades on stable-maintenance**: never cherry-pick commits that bump `settings.db`, `cache.db`, `matrix.db`, `account_tokens`, or other SQLite schema versions / incompatible data semantics onto `stable-maintenance`. `internal/dbguard` blocks database downgrades irreversibly.
- **Monotonic commit timestamps**: `nix/lib/version.nix` derives `buildNumber` from the git commit timestamp (`YYYY.MMDD.HHMMSS`).
  - `nix/release/publish-feed.nix` exits `3` for an older SemVer line (released on GitHub without entering the feed) and exits `1` if `buildNumber` is not strictly greater than the feed's newest build.
  - `nix/release/flatpak/default.nix` and `nix/release/native/publish.sh` compare `buildNumber` only and skip older builds.
  - Always let cherry-picks and release-prep commits record a fresh committer timestamp newer than the previous release on that channel.
- **Automated guards**: `scripts/release-guard` enforces no SQLite schema bumps (`schema`), fork `crychic/v<version>` GC tags (`forks`), and pre-tag checks (`preflight`). `.github/workflows/ci.yml` rejects `auto/update` PRs targeting release branches, requires `VERSION=canary` on `main`, and runs `schema` on `stable-maintenance`. `.github/workflows/release.yml` runs `guards` and `checks` before publishing any tag. GitHub rulesets protect `main`, `canary`, `beta`, `stable-maintenance`, `stable`, `refs/tags/v*`, and fork `refs/tags/crychic/v*` + `stable-maintenance` branches.
- **Release commits**: keep `VERSION` changes isolated in `chore: prepare release for v<VERSION>`.

## Go Fork Maintenance

Applies to every `github.com/crychic-dev/*` dependency in `go.mod` — both `replace` forks and direct or indirect `require` modules (currently `crychic-dev/nsgo`, `crychic-dev/nsgo-media`, `crychic-dev/sqlite`, `crychic-dev/mautrix-go`, and `crychic-dev/anet`).

### GC-Protection Tags

Because `crychic` branches can be rebased (so old pseudo-version commits can be garbage-collected) and release provenance should stay uniform across all org-owned Go modules, tag every `crychic-dev/*` dependency referenced by a Crychic `beta` or `stable` release — whether pinned by pseudo-version or by SemVer tag:

- Tag format: `crychic/v<CRYCHIC_VERSION>` (for example, `crychic/v0.1.0-beta.1` or `crychic/v0.1.0`).
- Always use the `crychic/` prefix. Never reuse plain `vX.Y.Z` tags on forks; they collide with upstream SemVer tags (for example, `sqlite`'s `v0.11.0`) and alter Go pseudo-version prefixes.
- Resolve the exact commit SHA from `go.mod` (the pseudo-version suffix, or the target commit of a SemVer tag) for every `github.com/crychic-dev/*` `require` and `replace` entry before tagging:

```sh
# Inspect pinned crychic-dev versions in crychic-dev/crychic at the release commit
git show <tag>:go.mod | grep 'crychic-dev/'

# In each crychic-dev repository (verify commit exists and matches)
git tag -a crychic/<tag> <commit-sha> -m "Pin for crychic <tag>"
git push <remote> refs/tags/crychic/<tag>
```

### On-Demand Fork `stable-maintenance` Branches

- Do not pre-create empty `stable-maintenance` branches on forks.
- Create `stable-maintenance` on a fork only when a `stable` release needs a backported fix, starting from the fork commit pinned by the current `stable` release (`refs/tags/crychic/v<current-stable>`).
- Once created, never rebase or force-push a fork's `stable-maintenance` branch; only cherry-pick small, targeted fixes onto it.
- After adding a fix to a fork's `stable-maintenance` branch:
  1. Update the corresponding `replace` directive in `crychic`'s `stable-maintenance` `go.mod` to that new commit's pseudo-version (never run `update-nsgo` or `@crychic`, which point at the development branch).
  2. Run `go mod tidy` if dependencies changed.
  3. Refresh `vendorHash` using `scripts/vendor-hash-refresh` (or `nix run nixpkgs#nix-update -- --flake --version=skip crychic-unwrapped`).
  4. Verify builds and tests before merging into `stable`.

## Workflows

### 1. Beta Release (`main` -> `beta`)

1. Confirm `main` CI is green and identify the exact commit to promote.
2. Advance `beta` to that commit via merge (keeping `main` unchanged):
   ```sh
   git checkout beta
   git pull --ff-only
   git merge --no-ff <main-commit>
   ```
   Then update `VERSION` to `X.Y.Z-beta.N` and commit:
   ```sh
   printf '%s\n' 'X.Y.Z-beta.N' > VERSION
   git commit -am "chore: prepare release for vX.Y.Z-beta.N"
   ```
3. Run verification checks on the release commit (see **Verification** below).
4. Push `beta`, create a signed/annotated tag `vX.Y.Z-beta.N` at `beta` HEAD, and push the tag:
   ```sh
   git push origin beta
   git tag -s vX.Y.Z-beta.N -m "vX.Y.Z-beta.N"
   git push origin vX.Y.Z-beta.N
   ```
5. Tag every `crychic-dev/*` dependency commit pinned in `vX.Y.Z-beta.N:go.mod` (`require` and `replace`) with `crychic/vX.Y.Z-beta.N`.
6. Watch `.github/workflows/release.yml` (and `linux_repos`) finish; confirm GitHub prerelease, R2 `beta.yaml`, and `pkg/vX.Y.Z-beta.N/` artifacts.

### 2. Stable Release (`beta` or `stable-maintenance` -> `stable`)

1. Confirm the candidate commit has passed verification (either a vetted `beta` commit or `stable-maintenance` HEAD).
2. Advance `stable` via merge:
   ```sh
   git checkout stable
   git pull --ff-only
   git merge --no-ff <source-commit>
   printf '%s\n' 'X.Y.Z' > VERSION
   git commit -am "chore: prepare release for vX.Y.Z"
   ```
   Confirm `nix eval --raw .#crychic-unwrapped.version` equals `X.Y.Z` and `versionInfo.channel` is empty string.
3. Run verification checks (see **Verification** below).
4. Verify `buildNumber` is strictly greater than the current `stable` release's `buildNumber`.
5. Push `stable`, create a signed/annotated tag `vX.Y.Z` at `stable` HEAD, and push the tag.
6. Tag every `crychic-dev/*` dependency commit pinned in `vX.Y.Z:go.mod` (`require` and `replace`) with `crychic/vX.Y.Z`.
7. Watch `.github/workflows/release.yml` (and `linux_repos`) finish; confirm GitHub release, R2 `release.yaml`, and `pkg/vX.Y.Z/` artifacts.

### 3. Stable Hotfix (`main` -> `stable-maintenance` -> `stable`)

1. Create `stable-maintenance` from the current `stable` tag if it does not exist yet (or fast-forward it to `stable` when starting a new active line after a minor bump):
   ```sh
   git checkout -b stable-maintenance vX.Y.Z
   ```
2. Verify each target commit from `main` has **no** SQLite schema bump, **no** incompatible data-semantic change, and **no** unintended `go.mod` bump.
3. Cherry-pick with `-x` so provenance back to `main` is recorded and a fresh committer timestamp is generated:
   ```sh
   git cherry-pick -x <commit>
   ```
   If a fix also depends on a fork patch, follow **On-Demand Fork `stable-maintenance` Branches** first.
4. Run verification checks on `stable-maintenance`.
5. Follow **2. Stable Release** using `stable-maintenance` as `<source-commit>` with patch bump `X.Y.(Z+1)`.

## Verification

Run before pushing any `beta` or `stable` release tag:

```sh
./scripts/release-guard preflight
nix eval --raw .#crychic-unwrapped.version
nix eval --raw .#crychic-unwrapped.versionInfo.buildNumber
nix eval --raw .#crychic-unwrapped.versionInfo.channel
nix flake check --no-build
nix build --no-link .#checks.x86_64-linux.go-lint
nix build --no-link .#checks.x86_64-linux.go-test-core
nix build --no-link .#checks.x86_64-linux.go-test-ui
```

Confirm:
- `version` matches the tag without the leading `v`.
- `channel` is `beta` for prereleases and empty for stable releases.
- `buildNumber` is strictly greater than the previous published build on the same feed.
- Every `crychic-dev/*` dependency commit in `go.mod` (`require` and `replace`) has its `crychic/v<version>` tag pushed.
