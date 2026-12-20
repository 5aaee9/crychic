# Crychic Guidelines

## UI & Design

### Principles
- Follow the [GNOME HIG](https://developer.gnome.org/hig/) and the Libadwaita visual language. Crychic is Go + nsgo, not GTK: Adw names (`AdwHeaderBar`, `AdwClamp`, `.boxed-list`, `AdwPreferencesGroup`, `AdwEntryRow`, `AdwActionRow`, `.pill`, `AdwStatusPage`, `AdwToast`) are visual references, not APIs.
- **Obvious and predictable**: the user always knows where they are, what an action does, and whether it is running.
- **Structure over prose**: convey meaning through layout, hierarchy, and affordance, not explanatory text (e.g. render `@user : [example.org]` as a badge instead of explaining homeservers).
- **No redundant cues**: never restate what structure already shows (no header repeating the page title, no placeholder repeating its label, no tooltip repeating visible text, no caption explaining an obvious icon).
- **Clickable if it looks clickable**: any element that looks interactive or references another entity (reply preview, message bar, avatar, badge) responds to clicks.
- **Adaptive**: works from phone width to large desktop at any DPI. Use clamped/fluid widths, collapsible split panes, and mobile navigation, never rigid fixed widths.
- **Native and calm**: matte surfaces, crisp hierarchy, clear tooltips and labels, no decoration. Never look like a flashy web frontend.
- **IRC-style message list**: show the user's own avatar on their messages. No right-aligned bubbles or other Telegram conventions.
- **Responsive**: no perceptible input latency; animations and scrolling never drop frames.

### Hard rules
- **No tinted icon boxes**: never wrap icons, buttons, badges, or file glyphs in accent-tinted or accent-bordered boxes.
  - Default: `.flat` controls (transparent idle, `Hover` hover, `Active` selected, no colored border) with monochrome symbolic icons (`Text` / `TextSecondary`).
  - When a container is required (attachment cards, upload chips, download rows, circular buttons): neutral `Hover` / `Fill`, no border, monochrome icon.
  - Accent only for: one solid `.suggested-action` per view (`OnAccent`, no border), `ProgressRing`, focus rings, links, selection/unread indicators, and the ring around the avatar of a call member who is speaking.
- **Colors by role**: read `theme.Roles` from `a.roles()`. Scheme slots (Catppuccin names) stay inside `internal/theme`, and new roles are derived in `theme.Derive`.
- No em dashes (`—`) in user-facing text.
- No libraries, frameworks, databases, or implementation details in user-facing text.
- **Zero layout shift**: show loading in place (e.g. a spinner replacing a trailing chevron); reserve space for inline errors.
- **User input wins**: async updates (loading, pagination, incoming messages, read-position restore, auto-follow, focus changes) never override scrolling, dragging, reading, selecting, or typing. User input cancels conflicting automatic transitions.
- **Stable scrolling**: never jump or stutter while loading. In virtualized lists: no `core.Dynamic` around rows, memoized data sources with fine-grained cell bindings, stable row keys, `OnLoadMoreAtStart` for older history.

## Persistence & Downgrade Protection
- Never allow database downgrades. Block application downgrades by default; only build-watermark downgrades may offer a hidden, one-launch bypass without resetting the watermark.
- Every `dbutil` migration (`settings.db`, `cache.db`, `matrix.db`, `account_tokens`, and any new store) must set `compat == version` and be checked by `dbguard.AssertStrictCompat`.
- Run read-only `dbguard.CheckFile` / `dbguard.CheckDB` before opening or upgrading any SQLite database, and add every per-account database to the startup preflight in `internal/matrix/account_manager.go` so accounts are never half-migrated.
- Do not add unversioned JSON or flat files for persistent state. Store new state in `settings.db` or a versioned SQLite store, and delete legacy JSON files after import.
- When changing stored data semantics without altering table structure, add a version-bump migration (`compat == version`) so older builds, including dev builds (`Build == "0"`), cannot reopen the data.
- Keep the downgrade-blocked screen free of database or schema jargon, and keep database downgrade blocks strictly irreversible (Quit only; no retry, bypass, or data-reset action).
- Test branches that introduce migrations in an isolated data directory (`HOME`/`TMPDIR` on macOS, `XDG_*` on Linux) so a primary profile is not upgraded irreversibly.

## Engineering & Repository
- `refs/` is read-only reference; never import or depend on it.
- Managed with Nix flakes (`flake.nix`) and direnv (`.envrc`).
- License: AGPL-3.0-or-later.
- One feature or fix per commit. Fold fixes to unpushed commits into that commit (amend/rebase).
- Do not commit documentation unless asked.
- If a design decision or click behavior is unclear, ask the user first.
