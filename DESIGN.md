---
name: CustomVPNClient
description: A Windows VPN client whose home screen is a railway track plan of where traffic goes.
colors:
  drafting-ground: "#f1f2ee"
  sheet-white: "#ffffff"
  plan-ink: "#15171a"
  pencil-ink: "#4f544d"
  sheet-rule: "#d7d9d3"
  idle-grey: "#868a82"
  signal-green: "#1f9d5a"
  signal-green-text: "#146b3c"
  switch-yellow: "#f0b400"
  stop-red: "#c92a22"
  bar-ink: "#15171a"
  bar-text: "#e4e6e1"
  bar-muted: "#a6aaa3"
  caution-wash: "#fbefc8"
  caution-text: "#574000"
  fault-wash: "#fbe2df"
  fault-text: "#8c1c15"
typography:
  headline:
    fontFamily: "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, system-ui, sans-serif"
    fontSize: "22px"
    fontWeight: 700
    lineHeight: 1.2
    letterSpacing: "-0.01em"
    fontFeature: "tnum"
  title:
    fontFamily: "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, system-ui, sans-serif"
    fontSize: "16px"
    fontWeight: 700
    fontFeature: "tnum"
  body:
    fontFamily: "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, system-ui, sans-serif"
    fontSize: "14px"
    fontWeight: 400
    lineHeight: 1.45
    fontFeature: "tnum"
  station:
    fontFamily: "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, system-ui, sans-serif"
    fontSize: "13px"
    fontWeight: 600
    fontFeature: "tnum"
  label:
    fontFamily: "Segoe UI Variable Text, Segoe UI Variable, Segoe UI, system-ui, sans-serif"
    fontSize: "12px"
    fontWeight: 400
    fontFeature: "tnum"
rounded:
  control: "4px"
  lamp: "50%"
spacing:
  xs: "8px"
  sm: "12px"
  md: "14px"
  lg: "16px"
  gutter: "24px"
components:
  button-primary:
    backgroundColor: "{colors.plan-ink}"
    textColor: "{colors.drafting-ground}"
    rounded: "{rounded.control}"
    padding: "7px 16px"
  button-secondary:
    backgroundColor: "{colors.sheet-white}"
    textColor: "{colors.plan-ink}"
    rounded: "{rounded.control}"
    padding: "7px 16px"
  button-secondary-hover:
    backgroundColor: "{colors.drafting-ground}"
  button-link:
    textColor: "{colors.plan-ink}"
    padding: "7px 6px"
  button-link-hover:
    textColor: "{colors.pencil-ink}"
  input:
    backgroundColor: "{colors.sheet-white}"
    textColor: "{colors.plan-ink}"
    rounded: "{rounded.control}"
    padding: "7px 10px"
  top-bar:
    backgroundColor: "{colors.bar-ink}"
    textColor: "{colors.bar-text}"
    height: "48px"
    padding: "0 24px"
  nav-tab:
    textColor: "{colors.bar-muted}"
    padding: "0 14px"
  nav-tab-active:
    textColor: "{colors.bar-text}"
  state-bar:
    backgroundColor: "{colors.sheet-white}"
    padding: "14px 24px"
  banner-warn:
    backgroundColor: "{colors.caution-wash}"
    textColor: "{colors.caution-text}"
    rounded: "{rounded.control}"
    padding: "8px 12px"
  banner-error:
    backgroundColor: "{colors.fault-wash}"
    textColor: "{colors.fault-text}"
    rounded: "{rounded.control}"
    padding: "8px 12px"
  lamp:
    rounded: "{rounded.lamp}"
    size: "16px"
  lamp-small:
    rounded: "{rounded.lamp}"
    size: "10px"
---

# Design System: CustomVPNClient

## Overview

**Creative North Star: "The Track Plan"**

The window is a railway drafting sheet. This PC sits at the left as an ink block; a set of points (a yellow switch disc) splits its line into a VPN track and a Direct track; every target the user checks lands as a station on the track it actually takes, captioned with the rule that put it there. State is read the way a signalman reads a panel: lamps in fixed cells, track weight and colour, never a power button, shield or "Protected" gradient.

The mode is Operate: a dense, quiet 960x640 desktop tool in the Windows 11 idiom. One grotesque (Segoe UI Variable) with tabular figures, no web fonts. The sheet is flat; depth comes from the ink top bar over a pale ground and from white sheets ruled off with hairlines. Colour is signal, not decoration: green means the VPN carries traffic, yellow means the points or a waiting state, red means blocked or failed. Dark theme follows Windows through `prefers-color-scheme`: the ground turns to ink and the tracks to light lines; the focus ring turns switch-yellow.

Scope of this record: only the window shell and the Status screen are built in this world. Profiles, Rules and Settings inherit the tokens and controls but keep their pre-world layout (sections as sheets with an ink top rule); their full restyle is pending. UI copy is English; a Russian UI story is planned, and layouts must take strings about 40% longer (the plan already measures labels in its own font to clip them).

**Key Characteristics:**
- Two line weights: a hairline (1.5px) and a heavy track (6px). The heavy track carries "everything else".
- Signal palette on a drafting ground: green go, yellow switch/wait, red stop, grey idle.
- Lamps in fixed cells report state; text says the same thing beside them.
- Flat sheets, 4px square-ish controls, standard Windows-like inputs and buttons.
- Light and dark from the OS, no in-app theme switch.

## Colors

A near-neutral drafting palette (warm grey ground, near-black ink) with three railway signal colours used only to report state. Dark-theme values live in the sidecar and in `frontend/src/styles.css`.

### Primary
- **Plan Ink** (plan-ink): tracks at rest, rules, the This PC block, primary button fill, station ticks, the light-theme focus ring. The voice of the sheet.

### Secondary
- **Signal Green** (signal-green): the VPN track and its lamp when connected, the state-bar lamp when connected, the service dot when running, kill-switch "On" lamp. **Signal Green Text** (signal-green-text) is the text-safe variant.
- **Switch Yellow** (switch-yellow): the points disc, the waiting lamp fill (with an ink ring), the active-tab underline, text selection, and the dark-theme focus ring.

### Tertiary
- **Stop Red** (stop-red): blocked track and lamp (kill switch holding traffic), failed state lamp, service-stopped dot. Nothing else.

### Neutral
- **Drafting Ground** (drafting-ground): window background behind sheets.
- **Sheet White** (sheet-white): state bar, inputs, secondary buttons, legacy section sheets.
- **Pencil Ink** (pencil-ink): secondary text, track notes, station rule captions, summary labels, placeholders.
- **Sheet Rule** (sheet-rule): 1px dividers between sheet regions and list rows.
- **Idle Grey** (idle-grey): the dashed idle track, hollow lamp rings, input borders, scrollbars.
- **Bar Ink / Bar Text / Bar Muted**: the top bar and its tab labels.
- **Caution Wash / Caution Text** and **Fault Wash / Fault Text**: warning and error banners and inline warnings.

### Named Rules
**The Signal Rule.** Green, yellow and red mean go, switch/wait and stop. They never decorate; a colour appears only when the state it names is true.

**The Red Is Rare Rule.** Stop red is reserved for blocked traffic, a failed connection and a stopped service. A Disconnected session is grey and ink, not red.

## Typography

**Body Font:** Segoe UI Variable Text (with Segoe UI Variable, Segoe UI, system-ui)
**Mono Font:** Cascadia Mono (with Consolas), for inline `code` only

**Character:** One Windows grotesque for everything, tabular figures on the whole document so counters, bytes and session time never jitter. Hierarchy comes from weight (400 / 600 / 700) and a few sizes, not from a second family.

### Hierarchy
- **Headline** (700, 22px, 1.2, -0.01em): the session state in the state bar ("Connected"), and the empty-state heading.
- **Title** (700, 16px): track titles ("VPN", "Direct") at the track ends. The brand in the top bar is 700 at 15px.
- **Body** (400, 14px, 1.45): all UI copy, banners, check result (max 90ch), controls.
- **Station** (600, 13px): station names and the This PC label in the plan; track notes use 13px at 400.
- **Label** (400, 12px): summary-row labels, station rule captions, service status, tags.

### Named Rules
**The Tabular Figures Rule.** `font-variant-numeric: tabular-nums` is set on the body; anything that counts or ticks inherits it.

**The No Web Fonts Rule.** The type is the OS's own Segoe UI Variable. Nothing is downloaded.

## Layout

A fixed desktop window (designed at 960x640) in a column: a 48px ink top bar, then the Status panel filling the rest. The Status screen stacks full-width bands with a 24px side gutter: state bar (white, 14px 24px, hairline rule below), optional banners, the track plan (flex-grows, about half the height, SVG 292px tall, width from a ResizeObserver with a 520px floor), the check form, a check-result line with a reserved 40px min height so the summary does not jump, and a five-column summary row ruled top and bottom with ink hairlines.

Rhythm is 8 / 12 / 14 / 16 / 24px. Below 720px the summary drops to three columns and the brand hides. Non-Status panels are centred at max 820px with 24px padding (legacy, pending restyle).

Inside the plan, positions are geometric constants: the points at x=156, VPN track at y=82, Direct at y=210, a minimum 118px between stations, and the track ends (lamp, title, note) taking 27% of the width clamped to 170..250px. Stations on the VPN track hang their labels above it; Direct-track labels sit below.

## Elevation & Depth

Flat. There are no drop shadows anywhere. Depth is tonal: the ink top bar sits over a pale drafting ground, white sheets sit on the ground and are separated by 1px sheet rules or ink hairlines. The only `box-shadow` in the system is an inset 3px underline used as the active-tab marker, which is a line, not an elevation.

### Named Rules
**The Flat Sheet Rule.** Nothing floats. Separate regions with a rule or a tone change, never a shadow.

## Shapes

Square-ish controls: buttons, inputs, selects, banners and tags all use a 4px radius. Lamps are circles (16px in the state bar, 10px inline, r=9 at track ends) with a 2px ring. Top-bar tabs are square with no radius. Tracks are open SVG paths: a cubic curve from the points to each track, then a straight run to the lamp.

Line vocabulary: the plan's tracks and the summary rules are either a hairline (1.5px) or a heavy track (6px); the This PC lead-in is heavy. Supporting strokes sit outside that pair by function: control and divider borders are 1px, station ticks 2.5px (4px when selected), the waiting track 3px dashed, tab underlines 3px.

### Named Rules
**The Two Weights Rule.** A track is either hairline or heavy, nothing in between, and the heavy one is the route that carries everything else. The waiting dashed track is the only exception, because it is a moving signal, not a route.

**The Gap At The Points Rule.** The route the points are not set for starts 20% along its curve, leaving a visible gap at the switch. The route the points are set for joins it.

## Components

### Buttons
Plain, confident Windows buttons.
- **Shape:** 4px radius, 1px ink border, 7px 16px padding, weight 600, no wrap.
- **Primary:** ink fill with ground-coloured text; one per bar (Connect or Disconnect on the active profile). Hover mixes 15% ground into the ink.
- **Secondary:** sheet-white fill, ink text and border; hover goes to the ground tone. Used for Check, Choose app, and Disconnect of a non-selected session.
- **Link:** no fill or border, underlined (3px offset), weight 500; hover turns pencil-ink. Used for Dismiss and Clear plan; inside banners it inherits the banner colour.
- **Disabled:** 45% opacity.
- **Focus:** 2px solid focus ring at 2px offset (ink in light, switch yellow in dark).

### Inputs / Fields
- **Style:** sheet-white, 1px idle-grey border, 4px radius, 7px 10px padding; placeholders in pencil ink. Checkboxes and radios use ink as the accent colour.
- **Focus:** the shared 2px focus ring.

### Navigation
- **Top bar:** ink band, 48px, brand at left, WAI-ARIA tabs (arrow-key roving), service status at right with a 7px dot (green running, red stopped).
- **Tabs:** square, 0 14px padding, bar-muted text; hover bar-text; the selected tab is bar-text at 600 with a 3px switch-yellow inset underline that eases in. Focus ring is switch yellow, inset 4px.

### State Bar
White band: a 16px lamp, the state as the screen's h1 with a one-line ellipsised subtitle (profile, protocol, session time, or attempt and reason), then the profile select (max 300px) and the primary action at the right. Live region: polite.

### Lamps
A circle in a fixed cell. **Off:** hollow, 2px idle ring. **Go:** filled green. **Wait:** filled switch yellow with an ink ring. **Blocked:** filled red. Always paired with text that names the state.

### Banners
Full-width wash strips (4px radius, 8px 12px) with text first and an optional link action at the right. Warn (caution wash) for kill-switch and service notices, error (fault wash) for failures. Role status or alert.

### Summary Row
A definition list in five equal columns between two ink hairlines: 12px pencil-ink labels over 600-weight values, ellipsised. A small lamp marks the kill switch. Empty values show an em dash.

### Track Plan (signature)
The SVG plan described in Layout. Track looks: **go** (green, heavy, green lamp), **wait** (ink 3px dashed 10/6, marching at 0.8s linear, yellow lamp), **blocked** (red line, red lamp, red note), **idle** (grey dashed 8/6, hollow lamp), **ink** (plain ink at rest). Stations are keyboard-reachable buttons (Enter/Space) with a tick across the track, a 600-weight name and a 12px rule caption, both clipped by measuring in the plan's own font with a tooltip for the full text; the selected station thickens its tick and underlines its name. When a track has more checks than fit, a "+N" link before the first station pages back through earlier ones and wraps to the newest. New stations fade in over 0.45s on the shared ease `cubic-bezier(0.16, 1, 0.3, 1)`. A screen-reader paragraph states both tracks and where the points are set. With no checks, the plan shows a one-line hint in pencil ink.

### App and Tray Icon
The plan in miniature on a plan-ink tile (13/64 corner radius, 1px pencil-ink rim so it holds on a dark taskbar): a light stem from the left, the yellow points with an ink ring, the heavy track up and away, and the thin track below starting after a gap. Two drawings: 64-grid for 32px and up, a 16-grid redraw with straight runs on whole pixels for 24px and down. The tray icon uses the 16-grid drawing and follows the Status lamp: **go** (green heavy track), **wait** (yellow, connecting or reconnecting), **blocked** (red, kill switch holding traffic or connection failed), **off** (points set for Direct: the lower track heavy in bar text, the upper thin grey), **down** (service not reachable: every line thin idle grey, the points unlit). Its tooltip names the state, so colour is never the only signal. Sources and the generator are in `tools/mkicon` (`go run ./tools/mkicon`).

### Motion
State transitions only: tab underline 0.2s, track colour and weight 0.3s, station fade 0.45s, the marching dashes on a waiting track. `prefers-reduced-motion: reduce` turns all animation and transitions off.

## Do's and Don'ts

### Do:
- **Do** report state with a lamp in a fixed cell plus words; keep green, yellow and red for go, switch/wait and stop.
- **Do** draw routes at one of two weights: hairline (1.5px) or heavy track (6px), heavy for the route carrying everything else.
- **Do** keep sheets flat and separate regions with 1px sheet rules, ink hairlines or a tone change.
- **Do** use Segoe UI Variable with tabular figures and 4px controls in the Windows idiom.
- **Do** define every colour as a custom property with a dark value under `prefers-color-scheme: dark`.
- **Do** give every SVG interactive element a role, a keyboard handler, an accessible name and a visible focus ring.
- **Do** honour `prefers-reduced-motion` by removing animation and transitions.

### Don't:
- **Don't** use the category's round power button, shield icon or "Protected" gradient.
- **Don't** turn the window into a dark dispatcher console; dark mode follows Windows only.
- **Don't** add drop shadows or floating cards.
- **Don't** use stop red for a merely disconnected state.
- **Don't** load web fonts or add a second type family for display.
