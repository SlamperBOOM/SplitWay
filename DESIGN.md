---
name: Splitway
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

# Design System: Splitway

<!-- impeccable:design-map -->
Name: Splitway
Colors: primary: plan-ink #15171a; secondary: signal-green #1f9d5a; tertiary: stop-red #c92a22; neutral: drafting-ground #f1f2ee; secondary: signal-green-text #146b3c; secondary: switch-yellow #f0b400 (+11 more in the sidecar)
Fonts: Segoe UI Variable Text (headline, title, body, station, label)
Spacing: xs 8px, sm 12px, md 14px, lg 16px, gutter 24px
Radius: control 4px, lamp 50%
North Star: "The Track Plan"
Rules:
- The Signal Rule. Green, yellow and red mean go, switch/wait and stop.
- The Red Is Rare Rule. Stop red is reserved for blocked traffic, a failed connection and a stopped service.
- The Set Box Rule. A control that is thrown shows a switch-yellow mark on a Bar Ink box with an ink border: the lever digit, the switch knob.
- The Tabular Figures Rule. `font-variant-numeric: tabular-nums` is set on the body; anything that counts or ticks inherits it.
- The No Web Fonts Rule. The type is the OS's own Segoe UI Variable.
- The Fixed Slot Rule. A note that answers a control inside a plan sheet gets a reserved slot that is always there: the Status check result (40px minimum), the apply-note line under the mode plan.
- The Flat Sheet Rule. Nothing floats.
- The Two Weights Rule. A track is either hairline or heavy, nothing in between, and the heavy one is the route that carries everything else.
- The Gap At The Points Rule. The route the points are not set for starts 20% along its curve, leaving a visible gap at the switch.
Don't:
- Don't use the category's round power button, shield icon or "Protected" gradient.
- Don't turn the window into a dark dispatcher console; dark mode follows Windows only.
- Don't add drop shadows or floating cards.
- Don't use stop red for a merely disconnected state.
- Don't load web fonts or add a second type family for display.
- Don't mark a selected lever, row or tab with a coloured side bar or stripe; use the ground tint, the set box or the inset underline.
Do:
- Do report state with a lamp in a fixed cell plus words; keep green, yellow and red for go, switch/wait and stop.
- Do draw routes at one of two weights: hairline (1.5px) or heavy track (6px), heavy for the route carrying everything else.
- (+9 more)
Map: frontend/src/styles.css
Map: tools/mkicon
Full: .impeccable/design-full.md (read a section when you need its detail)
