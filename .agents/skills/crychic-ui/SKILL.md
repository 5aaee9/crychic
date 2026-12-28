---
name: crychic-ui
description: Apply Crychic's UI, theme, copy, and scrolling rules when building or changing views, dialogs, widgets, styles, or user-facing strings in internal/ui, internal/theme, or internal/locales.
---

# Crychic UI & Design

Follow the [GNOME HIG](https://developer.gnome.org/hig/) and Libadwaita visual language. Crychic is Go + nsgo, not GTK: Adw names (`AdwHeaderBar`, `AdwClamp`, `.boxed-list`, `AdwPreferencesGroup`, `AdwEntryRow`, `AdwActionRow`, `.pill`, `AdwStatusPage`, `AdwToast`) are visual references, not APIs.

## Layout & Interaction
- **Structure over prose**: convey meaning through layout, hierarchy, and affordance instead of explanatory text (for example, render `@user : [example.org]` as a badge instead of explaining homeservers).
- **No redundant cues**: never repeat what structure already shows (no header repeating the page title, no placeholder repeating its label, no tooltip repeating visible text, no caption explaining an obvious icon).
- **Clickable if it looks clickable**: any element that looks interactive or references another entity (reply preview, message bar, avatar, badge) responds to clicks.
- **Adaptive**: support phone width through large desktop at any DPI using clamped/fluid widths, collapsible split panes, and mobile navigation rather than rigid fixed widths.
- **IRC-style message list**: show the user's own avatar on their messages; do not use right-aligned bubbles.
- **Native and calm**: matte surfaces, crisp hierarchy, clear labels and tooltips, no decoration.

## Visual & Copy Hard Rules
- **No tinted icon boxes**: never wrap icons, buttons, badges, or file glyphs in accent-tinted or accent-bordered boxes.
  - Default: `.flat` controls (transparent idle, `Hover` hover, `Active` selected, no colored border) with monochrome symbolic icons (`Text` / `TextSecondary`).
  - When a container is required (attachment cards, upload chips, download rows, circular buttons): neutral `Hover` / `Fill`, no border, monochrome icon.
  - Reserve accent color for: one solid `.suggested-action` per view (`OnAccent`, no border), `ProgressRing`, focus rings, links, selection/unread indicators, and the ring around the avatar of a speaking call member.
- **Colors by role**: read `theme.Roles` from `a.roles()`. Keep scheme slot names (Catppuccin names) inside `internal/theme`; derive new roles in `theme.Derive`.
- **No em dashes (`—`)** in user-facing text. `internal/locales/locales_test.go` enforces this across catalog YAML files.
- **No implementation jargon** in user-facing text: never mention libraries, frameworks, databases, or schema details.

## Stability & Responsiveness
- **Zero layout shift**: show loading in place (such as a spinner replacing a trailing chevron) and reserve space for inline errors.
- **User input wins**: async updates (loading, pagination, incoming messages, read-position restore, auto-follow, focus changes) never override scrolling, dragging, reading, selecting, or typing. User input cancels conflicting automatic transitions.
- **Stable scrolling**: never jump or stutter while loading. In virtualized lists, avoid `core.Dynamic` around rows; use memoized data sources with fine-grained cell bindings, stable row keys, and `OnLoadMoreAtStart` for older history.
- **Unified motion**: follow the `crychic-motion` skill and reuse the shared curves, durations, and presets in `internal/ui/motion.go`.
