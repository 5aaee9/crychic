# Crychic Guidelines

## Hard Rules
- `refs/` is read-only reference; never import or depend on it.
- Never allow database downgrades; keep database downgrade blocks irreversible (Quit only). Only build-watermark downgrades may offer a hidden, one-launch bypass without resetting the watermark.
- Do not add unversioned JSON or flat files for persistent state; use `settings.db` or a versioned SQLite store.
- Ask the user first when a design decision or click behavior is unclear.
- Do not commit documentation unless asked.
- One feature or fix per commit. Add follow-up fixes as new commits; do not amend or rewrite history.

## Verification
- Lint: `nix build --no-link .#checks.x86_64-linux.go-lint`
- Core tests (includes `internal/archtest` and `internal/locales`): `nix build --no-link .#checks.x86_64-linux.go-test-core`
- UI tests: `nix build --no-link .#checks.x86_64-linux.go-test-ui`
- Flake evaluation: `nix flake check --no-build`
