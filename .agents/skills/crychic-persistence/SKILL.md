---
name: crychic-persistence
description: Enforce Crychic's persistence, SQLite migration, and downgrade-protection rules when adding or changing SQLite stores, dbutil migrations, settings storage, startup preflight, or downgrade-blocked UI.
---

# Crychic Persistence & Downgrade Protection

- **Downgrade policy**: never allow database downgrades. Block application downgrades by default; only build-watermark downgrades may offer a hidden, one-launch bypass without resetting the watermark.
- **Strict compat lock**: every `dbutil` migration (`settings.db`, `cache.db`, `matrix.db`, `account_tokens`, and any new store) must set `compat == version` and be checked by `dbguard.AssertStrictCompat` in tests.
  - Existing checks: `internal/config/settings_store_test.go`, `internal/cache/downgrade_test.go`, `internal/hicli/database/account_tokens_test.go`, `internal/hicli/database/upgrades/upgrades_test.go`.
- **Read-only preflight**: run read-only `dbguard.CheckFile` / `dbguard.CheckDB` before opening or upgrading any SQLite database, and add every per-account database to the startup preflight in `internal/matrix/account_manager.go` so accounts are never half-migrated.
- **Versioned storage only**: do not add unversioned JSON or flat files for persistent state. Store new state in `settings.db` or a versioned SQLite store, and delete legacy JSON files after import.
- **Semantic changes**: when changing stored data semantics without altering table structure, add a version-bump migration (`compat == version`) so older builds, including dev builds (`Build == "0"`), cannot reopen the data.
- **Blocked screen UX**: keep the downgrade-blocked screen free of database or schema jargon, and keep database downgrade blocks strictly irreversible (Quit only; no retry, bypass, or data-reset action).
- **Isolated testing**: test branches that introduce migrations in an isolated data directory (`HOME`/`TMPDIR` on macOS, `XDG_*` on Linux) so a primary profile is not upgraded irreversibly.
