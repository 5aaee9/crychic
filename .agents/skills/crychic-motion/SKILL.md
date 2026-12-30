---
name: crychic-motion
description: Apply Crychic's unified motion language, timing tokens, frame-rate caps, reduced-motion, and layout-animation rules when adding or changing transitions, animations, gestures, overlays, or haptics in internal/ui.
---

# Crychic Motion Language

Crychic's motion follows the GNOME HIG and Libadwaita aesthetic: **native, calm, and responsive**. Motion clarifies spatial relationships and state changes without decoration or cartoonish overshoot.

## Core Principles
- **Platform clock first**: prefer nsgo's platform-driven primitives (`core.Style.Transition`, `core.AnimatedValue` / `core.AnimatedStyle`, `ref.AnimateLayout`, `core.KeyframeAnimation`). These use the platform frame clock without a per-frame callback in application code.
- **Crisp launch, clean settle**: use `snappyCurve` (fast-out exponential) for transitions and near-critically damped springs (`DampingRatio: 0.92–1.0`) for layout and gesture snap-back. Avoid playful bounce.
- **Quieter exits**: exit styles use less travel and subtler scale than entrances so dismissing UI stays out of the user's way.
- **User input wins**: never fight active scrolling, dragging, resizing, or typing. Skip or cancel automatic transitions when `chatView.IsMotionHeld()` or a resize/drag gesture is active.
- **Respect reduced motion**: `Transition`, `LayoutAnimation`, and `KeyframeAnimation` degrade automatically under `ReduceMotion`. Every imperative `StartAnimation`, `Tween`, or frame-driven transition must check `cx.Env().ReduceMotion()` and jump directly to the end state.

## Shared Tokens (`internal/ui/motion.go`)
Always reuse the tokens and helpers in `internal/ui/motion.go` instead of repeating raw durations, curves, or `StartingStyle`/`EndingStyle` literals.

| Token | Value | Use |
| --- | --- | --- |
| `snappyCurve` | `{0.16, 1, 0.3, 1}` | Primary UI curve (popovers, pills, bars, panes, navigation) |
| `motionMicro` | `120ms` | Hover/active fills, reaction pills, action rows, small icon state |
| `motionPopover` | `140ms` | Menus, popovers, inline dropdowns |
| `motionQuick` | `160ms` | Floating timeline pills, typing strip, quick overlay exits |
| `motionNormal` | `200ms` | Centered dialogs, toasts, scrims, switches |
| `motionPane` | `220ms` | Sidebars, bottom decks, message row highlight/selection |
| `motionNav` | `240ms` | Single-pane push/pop navigation |
| `motionDataBar` | `240ms` | Data/progress bars (polls, storage, memory breakdown) |
| `motionLoopFPS` | `30` | Frame-rate cap for endless spinning/breathing indicators |
| `motionPulseFPS` | `20` | Frame-rate cap for slow ambient pulses (status, recording dot, typing) |

Popover and menu enter/exit poses use `menuEnterStyle(dir)` / `menuExitStyle()` and `popoverEnterStyle(dir)` / `popoverExitStyle()` with `motionFromAbove` / `motionFromBelow` so offsets scale through `uiPt`.

## Choosing the Right Primitive
- **Drawn property changes** (background, opacity, transform, border): use `core.Style.Transition` with an explicit `Properties` bitmask.
- **Direct manipulation**: derive feedback from the same `core.AnimatedValue` as the dragged view via `core.Interpolate`. Avoid a second transform transition that trails the pointer.
- **Isolated progress/data bars with no moving siblings**: `TransitionLayout` is safe and zero-layout-shift.
- **Expanding/collapsing sections that move siblings**:
  - For collapsible panes (sidebars, space rail, mobile user deck), pair `ref.AnimateLayout(motionPaneLayoutAnim())` (critically damped `LayoutSpring` settling in `motionPane`) with `retainedPresence` (or latched mode retention) so siblings glide in lockstep and closing panes never collapse as an empty shell.
  - For inline banners and docks, use `ref.AnimateLayout(motionSurfaceLayoutAnim())`. For a single visibility change, use `animateLayoutOnToggle` with a guard such as `dockLayoutGuard`. In the composer, track height changes together in `chatComposer` so scrolling, resizing and room switches suppress the entire transition.
  - Never rely on `TransitionLayout` alone when siblings must shift smoothly, because `TransitionLayout` moves only the styled view while siblings snap immediately.
- **Unmount with exit motion**:
  - For single-slot overlays, floating pills, or strips that may re-show mid-exit (and must never render duplicate siblings side by side), use `animatedPresence` in `internal/ui/motion.go`. It combines reversible `core.Presence` with `core.Motion` so the same surface can return mid-exit.
  - For multi-key or parallel enter/exit branches, use `core.Presence` + `Scope.OnExit`, or `base.Dialog`/`base.Popover` `StartingStyle`/`EndingStyle`.
  - Never guard exiting content with a bare `core.Show` that unmounts it on frame 0 of the close transition.
- **Shared-element selection indicators** (rail active pill, segmented control thumb): use `core.MatchID` (with `nextMotionMatchID` for per-instance widgets) + `ref.AnimateLayout(motionIndicatorLayoutAnim())` within the same layout root.
- **Endless animations** (`Loop` / `LoopOn` / infinite `KeyframeAnimation`): cap the outermost animation with `core.AtFrameRate` or set `KeyframeAnimation.FrameRate`. Use `motionLoopFPS` for active indicators and `motionPulseFPS` for slow pulses. A cap inside a sequence or parallel group has no effect.

## Mobile Haptics Hierarchy
- `HapticSelection`: light state changes (toggles, switches, reactions, poll votes, rail/header selection)
- `HapticMedium`: gesture threshold armed (swipe-to-reply commit threshold)
- `HapticHeavy`: long-press context menus and message selection mode
- `HapticSuccess` / `HapticError`: terminal outcomes (such as NFC verification)

## Hard Exclusions
- **No entrance or layout animations on virtualized `core.List` rows**: recycled cells flicker and break scroll anchoring. Rely on `core.List`'s native `AnimateFollowEnd` and `MaintainVisibleContentPosition`.
- **No decorative press bounce on desktop Libadwaita buttons**: desktop buttons communicate state through crisp background/border transitions rather than springy scale.
- **No hand-rolled `rAF` + `AfterFunc` exit state machines** for new UI when `core.Presence` or `StartingStyle`/`EndingStyle` covers the lifecycle.
