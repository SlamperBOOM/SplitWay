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
  banner-done:
    backgroundColor: "{colors.sheet-white}"
    textColor: "{colors.plan-ink}"
    rounded: "{rounded.control}"
    padding: "8px 12px"
  screen-head:
    backgroundColor: "{colors.sheet-white}"
    padding: "14px 24px"
  setup-sheet:
    backgroundColor: "{colors.sheet-white}"
    rounded: "{rounded.control}"
  lever:
    backgroundColor: "{colors.sheet-white}"
    textColor: "{colors.plan-ink}"
    padding: "12px 16px"
  lever-on:
    backgroundColor: "{colors.drafting-ground}"
  lever-digit-on:
    backgroundColor: "{colors.bar-ink}"
    textColor: "{colors.switch-yellow}"
    size: "26px"
  switch:
    backgroundColor: "{colors.sheet-white}"
    rounded: "10px"
    width: "34px"
    height: "20px"
  switch-on:
    backgroundColor: "{colors.bar-ink}"
  chip-missing:
    backgroundColor: "{colors.caution-wash}"
    textColor: "{colors.caution-text}"
    rounded: "3px"
    padding: "0 6px"
  row-confirm:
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

Scope of this record: the window shell, the Status screen, the app and tray icon, and the three setup screens (Profiles, Rules, Settings) are all built in this world. Status shows the route; the setup screens are the signal box behind it, where Rules throws the points with numbered levers beside a live plan of the chosen mode. UI copy is English; a Russian UI story is planned, and layouts must take strings about 40% longer (the plan already measures labels in its own font to clip them).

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
- **Switch Yellow** (switch-yellow): the points disc, the waiting lamp fill (with an ink ring), the active-tab underline, text selection, and the dark-theme focus ring. On the setup screens it is also the "set" mark: the digit of the thrown lever, the knob of a switch that is on, and the selected rule-list tab underline.

### Tertiary
- **Stop Red** (stop-red): blocked track and lamp (kill switch holding traffic), failed state lamp, service-stopped dot. Nothing else.

### Neutral
- **Drafting Ground** (drafting-ground): window background behind sheets.
- **Sheet White** (sheet-white): state bar, setup-screen head bands, setup sheets (mode sheet, rule sheet, profile list, import sheet, settings groups), inputs, secondary buttons, the done banner.
- **Pencil Ink** (pencil-ink): secondary text, track notes, station rule captions, summary labels, placeholders.
- **Sheet Rule** (sheet-rule): 1px dividers between sheet regions and list rows.
- **Idle Grey** (idle-grey): the dashed idle track, hollow lamp rings, input borders, scrollbars.
- **Bar Ink / Bar Text / Bar Muted**: the top bar and its tab labels. Bar Ink is also the box of the thrown lever's digit and the track of a switch that is on, because it stays dark in both themes and the yellow mark reads on it.
- **Caution Wash / Caution Text** and **Fault Wash / Fault Text**: warning and error banners and inline warnings. Caution also fills the "File not found" chip on an app rule and the replace-from-file confirmation.

### Named Rules
**The Signal Rule.** Green, yellow and red mean go, switch/wait and stop. They never decorate; a colour appears only when the state it names is true.

**The Red Is Rare Rule.** Stop red is reserved for blocked traffic, a failed connection and a stopped service. A Disconnected session is grey and ink, not red.

**The Set Box Rule.** A control that is thrown shows a switch-yellow mark on a Bar Ink box with an ink border: the lever digit, the switch knob. The box stays dark in both themes so the yellow always reads.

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

On the setup screens the screen title in the head band uses the Headline style. Lever labels and profile names step up to 700 / 15px; sheet headings (Import a profile, Startup, Diagnostics) are 16px; the empty-state heading is 18px. Second-line text (protocol · server, the rule list, row hints, the rule count) is 13px in pencil ink; lever hints, the add-row kind hint and the plan's apply note are 12.5px.

### Named Rules
**The Tabular Figures Rule.** `font-variant-numeric: tabular-nums` is set on the body; anything that counts or ticks inherits it.

**The No Web Fonts Rule.** The type is the OS's own Segoe UI Variable. Nothing is downloaded.

## Layout

A fixed desktop window (designed at 960x640, opened at 960x720 so Status fits with its speed chart) in a column: a 48px ink top bar, then the Status panel filling the rest. The Status screen stacks full-width bands with a 24px side gutter: state bar (white, 14px 24px, hairline rule below), optional banners, the track plan (flex-grows, about half the height, SVG 292px tall, width from a ResizeObserver with a 520px floor), the check form, a check-result line with a reserved 40px min height so the summary does not jump, the speed chart band, and a five-column summary row ruled top and bottom with ink hairlines.

Rhythm is 8 / 12 / 14 / 16 / 24px. Below 720px the summary drops to three columns and the brand hides.

The setup screens (Profiles, Rules, Settings) share one anatomy: a white head band like the state bar (14px 24px, sheet-rule below) holding the h1 title, an optional one-line subtitle or policy line, and head fields at the right (the Rules profile select); then full-width sheets on the drafting ground with the same 24px gutter, 14px apart, and 24px of ground below the last one. Sheets are white with a 1px sheet-rule border and a 4px radius. Rules stacks the mode sheet, the rule-list tabs and the rule sheet, then a footer line; Profiles stacks the profile list and the import sheet; Settings stacks its groups.

Below 760px the setup screens fold: the mode sheet puts the levers under the plan (rule on top instead of on the left), each profile row takes two lines, and the import sheet stacks file over paste.

**The Fixed Slot Rule.** A note that answers a control inside a plan sheet gets a reserved slot that is always there: the Status check result (40px minimum), the apply-note line under the mode plan. The plan and its controls never move when the note arrives. (Screen-level banners and notes above the sheets still come and go.)

Inside the plan, positions are geometric constants: the points at x=156, VPN track at y=82, Direct at y=210, a minimum 118px between stations, and the track ends (lamp, title, note) taking 27% of the width clamped to 170..250px. Stations on the VPN track hang their labels above it; Direct-track labels sit below.

## Elevation & Depth

Flat. There are no drop shadows anywhere. Depth is tonal: the ink top bar sits over a pale drafting ground, white sheets sit on the ground and are separated by 1px sheet rules or ink hairlines. The only `box-shadow` in the system is an inset 3px underline used as the active-tab marker, which is a line, not an elevation. The setup screens reuse it for the rule-list tabs and add one more inset line: a 1px sheet rule under the sticky rule-table header, which keeps its rule while rows scroll beneath.

### Named Rules
**The Flat Sheet Rule.** Nothing floats. Separate regions with a rule or a tone change, never a shadow.

## Shapes

Square-ish controls: buttons, inputs, selects, banners and tags all use a 4px radius. Lamps are circles (16px in the state bar, 10px inline, r=9 at track ends) with a 2px ring. Top-bar tabs are square with no radius. Tracks are open SVG paths: a cubic curve from the points to each track, then a straight run to the lamp. Two small exceptions to the 4px corner: the switch is a pill (34x20, 10px radius, 1.5px frame) and the lever digit box and the "File not found" chip use 3px. Levers themselves are square cells ruled off by sheet rules inside their sheet.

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
- **Setup screens:** Connect on a profile row, the rule file tools (Import…, Replace from file…, Export…, at 6px 12px), Browse…, Import pasted and Export logs… are secondary. Primary is kept for the one committing action of a form or confirmation (Add, Save, Create, Choose file…, Delete profile, Choose file and replace). Rename, Delete, Cancel and Open Status are links; Remove in a rule row is a **quiet link** (pencil ink, 2px 6px, ink on hover or focus).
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
Full-width wash strips (4px radius, 8px 12px) with text first and an optional link action at the right. Three kinds:
- **Warn** (caution wash): kill-switch and service notices, policy warnings, an empty whitelist in whitelist mode ("no traffic uses the VPN until you add rules"), an import with invalid lines (each listed by line number, at most 50, in a 160px scrolling list), and the replace-from-file confirmation.
- **Error** (fault wash): failures, with Dismiss. Role alert.
- **Done** (sheet white, 1px sheet-rule border, ink text): a clean result, such as an import that added and skipped rules with no invalid lines. Role status.

Inside the rule sheet a file banner takes the full toolbar width.

### Speed Chart (Status)
A band between the check result and the summary row (`TrafficChart.tsx`): a 190px key column on the left, a 64px plot on the right; below 720px the key folds into one row above the plot. It plots the last 5 minutes (300 one-second samples from `session.traffic`, newest at the right edge) on one axis in bytes per second. Received is a 2px Signal Green line over a 22% green area; Sent is an ink hairline, so identity never rests on colour alone. One recessive `--rule` grid line at a round 1-2-5 maximum, labelled inside the plot top left; an `--ink-2` baseline; "5 min ago" and "now" under it in 12px pencil ink. The key shows each series' swatch, name and current speed; hovering the plot moves an ink cursor line and the key shows that second's speeds and "N s ago". The SVG is `role=img` with a sentence giving the current and highest speeds. History starts with the session and clears when it ends or the counters restart; before the first samples the plot reads "Waiting for traffic…" or "Speed appears while connected."

### Summary Row
A definition list in five equal columns between two ink hairlines: 12px pencil-ink labels over 600-weight values, ellipsised. A small lamp marks the kill switch. Empty values show an em dash.

### Track Plan (signature)
The SVG plan described in Layout. Track looks: **go** (green, heavy, green lamp), **wait** (ink 3px dashed 10/6, marching at 0.8s linear, yellow lamp), **blocked** (red line, red lamp, red note), **idle** (grey dashed 8/6, hollow lamp), **ink** (plain ink at rest). Stations are keyboard-reachable buttons (Enter/Space) with a tick across the track, a 600-weight name and a 12px rule caption, both clipped by measuring in the plan's own font with a tooltip for the full text; the selected station thickens its tick and underlines its name. When a track has more checks than fit, a "+N" link before the first station pages back through earlier ones and wraps to the newest. New stations fade in over 0.45s on the shared ease `cubic-bezier(0.16, 1, 0.3, 1)`. A screen-reader paragraph states both tracks and where the points are set. With no checks, the plan shows a one-line hint in pencil ink.

### App and Tray Icon
The plan in miniature on a plan-ink tile (13/64 corner radius, 1px pencil-ink rim so it holds on a dark taskbar): a light stem from the left, the yellow points with an ink ring, the heavy track up and away, and the thin track below starting after a gap. Two drawings: 64-grid for 32px and up, a 16-grid redraw with straight runs on whole pixels for 24px and down. The tray icon uses the 16-grid drawing and follows the Status lamp: **go** (green heavy track), **wait** (yellow, connecting or reconnecting), **blocked** (red, kill switch holding traffic or connection failed), **off** (points set for Direct: the lower track heavy in bar text, the upper thin grey), **down** (service not reachable: every line thin idle grey, the points unlit). Its tooltip names the state, so colour is never the only signal. Sources and the generator are in `tools/mkicon` (`go run ./tools/mkicon`).

### Setup Screen Head
The white head band of Profiles, Rules and Settings: the h1 at headline size, then a muted subtitle ("2 profiles · one connects at a time") or, on Rules, the policy line (Policy select at 3px 8px, max 220px, then "Used by …" ellipsised with a tooltip). Head fields sit at the right (label in pencil ink, select max 280px); the Rules profile select appears only when there is more than one profile. Wraps when the title needs the room.

### Mode Plan and Levers (Rules)
One white sheet split into the plan column and a 272px lever column, divided by a sheet rule.

- **Mode plan:** the Track Plan reduced to the chosen mode, 156px tall, width from a ResizeObserver with a 420px floor. This PC block and lead-in, the points at x=118, the VPN track above and the Direct track below, each ending in a lamp (r=8), a title and a clipped note with a tooltip. The heavy track is the route "everything else" takes (VPN in Off and Blacklist, Direct in Whitelist); the other starts after a gap at 22% of its curve. Up to 5 ink ticks (2.5px) on the listed track stand for the rules of the list the mode uses. The VPN track uses the go look, Direct the ink look; in Off mode with the local network off, Direct has nothing to carry and uses the idle look. Notes say what rides each track ("Everything else + local network", "12 rules · Work list", "No rules: nothing uses the VPN").
- **Under the plan:** the "Keep the local network reachable" checkbox, then the apply-note slot.
- **Levers:** a radiogroup of three full-height cells, Off, Blacklist and Whitelist, numbered 1-2-3, each a 26px digit box (1.5px pencil-ink frame, 700 13px) beside a 700 15px label and a 12.5px hint. Arrow keys move the selection and throw the lever, as native radios do; only the thrown lever is in the tab order. Hover tints a lever with the ground. The thrown lever keeps the ground tint and its digit box turns Bar Ink with an ink border and a switch-yellow digit. There is no side bar or stripe on the selected lever; the tint and the set box carry it. Focus ring inset 3px.
- **Rule-list tabs:** Blacklist rules and Whitelist rules under the mode sheet, square, 8px 14px, pencil ink; the selected tab is ink with the 3px switch-yellow inset underline, and the list the mode uses carries a 12px "in use" mark.

### Apply-Note Slot
One fixed line under the plan, `role=status`. At rest it holds the pencil-ink explanation that mode and local-network changes reconnect and rule edits apply live; when a note arrives ("Applied to the connection in 38 ms (12 rules).", "Reconnecting to apply the change…") the same line turns ink at 600. The slot never appears or disappears, so the plan and the levers never move under the cursor.

### Switch
A checkbox drawn as a lever in its frame (`role=switch`): a 34x20 pill with a 1.5px pencil-ink frame on sheet white and a 12px pencil-ink knob at the left. When on, the track turns Bar Ink with an ink border and the knob slides 13px right and turns switch yellow. Bar Ink keeps the set box dark in both themes. Knob and fill move over 0.2s on the shared ease. Used for each profile's Kill switch and the Settings toggles; always beside a text label.

### Rule Table (Rules)
A white sheet joined to the list tabs (no top border, bottom corners 4px).
- **Toolbar (sticky to the top of the scroll area, ink hairline below):** a search field with a live count ("N rules", or "N of M" while searching), "Shared with …" in pencil ink (ellipsised at 24ch, tooltip naming every policy an edit reaches) when another policy uses the list, and the file tools Import…, Replace from file… and Export… at the right.
- **Add row** under the toolbar: Type select, target field (growing), Browse… for applications, an optional comment field, Add. The kind hint (what an application or domain rule really covers) shows only while the add row has focus, and the target field reads it as its description.
- **Header:** 12px 600 pencil-ink column labels, sticky directly under the toolbar through `--bar-h`, measured from the toolbar's height so banners and the hint never let rows slide under it.
- **Columns:** fixed layout, so they hold still while a search filters rows: Type 120px, Target, Comment 30%, action 88px. Type in 13px pencil ink, the target at 600 wrapping anywhere, the comment in pencil ink. Rows are 6px 8px with sheet rules between them; hover tints a row with the ground.
- **Missing app:** a target whose executable is gone carries a "File not found" chip (caution wash and text, 12px 600, 3px radius) with an outlined 14px SVG warning triangle, and a tooltip.
- **Remove** is a quiet link at the row's right.
- **Footer:** below the sheet, a pencil-ink line points to the check on Status, with an Open Status link.

### Profile Rows (Profiles)
One white sheet, a row per profile, ruled by sheet rules. The list is a grid and every row is a subgrid of it, so lamps, names, rules, switches and actions line up down the list: a 16px lamp cell, the name (700 15px, ellipsised) over "protocol · server" in 13px pencil ink, the mode over "N rules · list" (tooltip names the policy), the Kill switch, then the actions. While a profile is running the actions start with its state word (600, right-aligned in 92px; green text when connected, red when reconnecting with the kill switch holding traffic) in place of Connect; otherwise Connect is a secondary button. Rename and Delete are links; Delete is disabled while the profile runs, with a tooltip saying why. Rename turns the name cell into an inline field with Save and Cancel, and the name then spans the rules column too. Below 760px a row takes two lines: name and actions, then the rules and the Kill switch.

**Import sheet:** "Import a profile" over two columns split by a sheet rule: a Choose file… button with the accepted formats in 13px pencil ink, and a paste form (a 3-row textarea and a secondary Import pasted).

### Settings
Groups as white sheets (Startup, Diagnostics), each a 16px heading over rows ruled by sheet rules. A row is a 600 label with a one-line 13px pencil-ink hint under it and the control at the right edge, 24px away: a switch for options, a secondary button for actions (Export logs…). A result note sits at the foot of its group as a pencil-ink status line.

### Inline Confirmations
The native confirm() and prompt() are gone; confirmation and naming happen in place.
- **Row confirm:** under the row it concerns, spanning from the name column to the end, a 1px ink-bordered 4px box (8px 12px) with the question, the primary committing button and a Cancel link. Role alert. Used to delete a profile ("Its keys and passwords are removed too. This cannot be undone.").
- **Replace confirm:** a warn banner in the rule toolbar that names the count and the list being replaced before a file is even chosen; only shown when the list has rules.
- **Inline form:** a sheet-white banner with a 1px ink border for naming something new (a new policy), label at 600, field, primary Create, Cancel link.
- **Rename:** inline in the row (see Profile Rows).

### Empty States
Quiet text, no illustration. No profiles: an 18px "No profiles yet" heading with one line saying what to import, above the import sheet; on Rules the same heading says rules belong to a profile's policy and offers Open Profiles as a primary button. An empty rule list is a pencil-ink line in the sheet ("No rules in this list yet. Add one above or import a text file."), and a search with no match says so with the query. An empty whitelist in whitelist mode is a warn banner, because it changes where traffic goes.

### Motion
State transitions only: switch 0.2s, tab underline 0.2s, track colour and weight 0.3s, station fade 0.45s, the marching dashes on a waiting track. `prefers-reduced-motion: reduce` turns all animation and transitions off.

## Do's and Don'ts

### Do:
- **Do** report state with a lamp in a fixed cell plus words; keep green, yellow and red for go, switch/wait and stop.
- **Do** draw routes at one of two weights: hairline (1.5px) or heavy track (6px), heavy for the route carrying everything else.
- **Do** keep sheets flat and separate regions with 1px sheet rules, ink hairlines or a tone change.
- **Do** use Segoe UI Variable with tabular figures and 4px controls in the Windows idiom.
- **Do** define every colour as a custom property with a dark value under `prefers-color-scheme: dark`.
- **Do** give every SVG interactive element a role, a keyboard handler, an accessible name and a visible focus ring.
- **Do** honour `prefers-reduced-motion` by removing animation and transitions.
- **Do** open every setup screen with the white head band and put its content in white sheets (1px sheet rule, 4px radius) on the ground with the 24px gutter.
- **Do** confirm destructive or overwriting actions inline, beside what they affect, naming what is lost; never with a native confirm() or prompt().
- **Do** show a thrown lever or switch with the set box: Bar Ink, ink border, switch-yellow mark.
- **Do** keep long lists usable: sticky toolbar and header, a fixed table layout, a live "N of M" count while searching.

### Don't:
- **Don't** use the category's round power button, shield icon or "Protected" gradient.
- **Don't** turn the window into a dark dispatcher console; dark mode follows Windows only.
- **Don't** add drop shadows or floating cards.
- **Don't** use stop red for a merely disconnected state.
- **Don't** load web fonts or add a second type family for display.
- **Don't** mark a selected lever, row or tab with a coloured side bar or stripe; use the ground tint, the set box or the inset underline.
