# UI task: declutter the four tabs

**Apply with**: the impeccable skill, one surface at a time (`/impeccable` with the target view named; Operate mode; refinement inside the established Track Plan world, not a new world).

**Depends on**: [tasks.md](tasks.md) T001-T045 (service side of feature 004). Status, Profiles (except the policy select) and Settings can start before; Rules and the profile row's policy select cannot.

**Decided in**: the shape session of 2026-12-08. Every decision below was confirmed by the user. Mocks, rendered on the real `frontend/src/styles.css` in the dark theme at 960x640: `.impeccable/mocks/tabs/*.view.html` (sources `*.html`, rebuilt with `node .impeccable/mocks/tabs/inline.js <src> <out>`). Short record: `.impeccable/mocks/tabs/choices.md`.

## Principles (apply to every tab)

- Each tab answers one question and owns its answer; nothing is shown in two tabs:
  - **Status**: what is happening now (connect, the plan, checking a target, traffic).
  - **Profiles**: which servers I have and how each one connects (policy, kill switch, fallback, source).
  - **Rules**: the policies: their type and their rules.
  - **Settings**: how the app itself behaves.
- Family first: connecting and checking must be obvious; developer tools stay one or two clicks away, not on view.
- Hide what is rare (disclosure, menus, windows); do not delete functions. Every action that exists today stays reachable, except those removed on purpose below.
- The Track Plan world is unchanged: tokens, Segoe UI Variable with tabular figures, the signal colours (green go, yellow switch/wait, red stop only), hairline or heavy tracks, 4px controls, flat sheets with 1px rules.
- Russian strings up to 40% longer than English; truncate only with a tooltip. Light and dark; 100% and 150% scaling; keyboard and screen reader as today.

## New shared component: the in-app window

Used by "Add profile", "Save backup", "Restore backup" and the Rules help.

- A flat sheet centred over a scrim (`color-mix(in srgb, #000 55%, transparent)`) that covers the whole window, top bar included. No shadow; 1px border in `--idle`; 4px radius; `--sheet` background.
- Head: title (18px, bold) and a close button "✕" with an accessible name. Optional tabs under the head use the existing `list-tab` style (yellow inset underline). Footer: a 1px rule, secondary actions on the left, "Cancel" (link) and the primary action on the right.
- Esc and ✕ close it; focus moves into it on open, is trapped inside, and returns to the button that opened it; `role="dialog"`, `aria-modal="true"`, labelled by the title.
- It must sit above sticky elements (the rule table's sticky bar and header).
- DESIGN.md records it as the one exception to the Flat Sheet Rule ("Nothing floats"): a window, not a floating card, and still without a shadow.

## Status (mock `status.html`, variant B)

- Remove the bottom summary row (mode, rule list, kill switch, received, sent).
- Session totals move under the live rates in the traffic chart key: "Received 953 KB/s" with "total 1.7 GB" under it; the same for sent.
- Kill switch becomes a small lamp with words in the state line under the heading, after the profile, protocol and session time: "Kill switch on" (lamp green) or "Kill switch off" (hollow lamp).
- The track plan gets shorter (about 240px instead of about 290px), so the whole tab fits 960x640 without scrolling, chart included.
- The plan's Direct track note follows the new model: with no policy it reads "Local network only"; with a blacklist "N rules · <policy name> + local network"; the "+ local network" note is always there now (the option is gone).
- Unchanged: the state bar with the profile picker and Connect/Disconnect, the check field with "Choose app…", stations, every session state.

## Profiles (mock `profiles.html`, variant B with add window D1)

- Header: title, the count line ("3 profiles · one connects at a time"), "Check latency" (secondary) and "Add profile…" (primary).
- One sheet grouped by source:
  - "Added manually" first, then one group per subscription.
  - A subscription group header carries the provider name, "subscription · 31.2 of 186.3 GB · until 28.12.2026", "Update" and a "···" menu with "Delete subscription" (with today's inline confirmation and its "also delete its profiles" choice).
  - An update error shows in the group header in the warning style ("Update failed: HTTP 502"); a subscription with no profiles shows "No profiles yet" under its header.
  - Links a subscription could not use stay reachable from the group header (today's "1 link cannot be used" disclosure).
- A profile row: lamp (go / hollow / blocked as today), name, "protocol · host:port", latency ("38 ms", "—" when unknown), state in words ("Connected") and a disclosure chevron. Nothing else.
- Removed from the row: mode and rule set, the kill switch switch, Connect (connecting happens only on Status).
- Clicking a row (or Enter/Space on it) expands one detail strip:
  - "Rules" select: "None — everything through the VPN" first, then every policy by name.
  - Kill switch switch.
  - "Fallback" select.
  - For subscription profiles, "From subscription <name>".
  - "Rename" and "Delete", with today's inline rename and confirmation.
  - One row is expanded at a time; the row background is the ground tint, never a side stripe.
- Changing Rules or Kill switch on a connected profile reconnects it (service rule); say so in the strip's status line, as the Rules screen does today.
- "Add profile…" opens the in-app window with three tabs:
  - **File**: "Choose file…" and the accepted formats line.
  - **Link or text**: textarea with the placeholder listing `vpn://, vless://, vmess://, trojan://, ss://, hy2://` or a whole config, "From clipboard" on the left of the footer, "Import" as the primary.
  - **Subscription**: `https://` field and "Add subscription".
  - Invalid input shows today's messages with line numbers inside the window. After a successful import the window closes and the new profile's row is highlighted briefly and scrolled into view.
- The clipboard offer banner in the shell stays as it is.

## Rules (mock `rules.html`, variant B)

The tab edits policies, not profiles. A policy is a type (blacklist or whitelist) plus one rule list, and can be used by several profiles.

- Left column (about 260px):
  - Every policy as a row: name, a type badge ("Blacklist" / "Whitelist"), the rule count, and its use ("2 profiles", the profile's name when there is one, "not used").
  - The selected row has the ground tint.
  - Below the list, "+ New policy" asks for a name and a type in the in-app window, creates the policy and selects it.
- Right side, the selected policy:
  - Name as a heading with "Rename" and "Delete". Delete is disabled while profiles use the policy; its tooltip names them, matching the service refusal.
  - Type: a two-part switch "Blacklist | Whitelist" (selected part: ink box with yellow text, the Set Box Rule) with one sentence of what it does ("From the list: direct; everything else: through the VPN"), and a round "?" button.
  - "Used in profiles: Home — Amsterdam, Provider NL — Amsterdam" as links that open Profiles with that row expanded.
  - The rule sheet, described below.
  - Changing the type reconnects profiles that use the policy and are connected; show that in a fixed note slot (Fixed Slot Rule), as today's plan note.
- The rule sheet:
  - Sticky bar with one field "Find or add" (placeholder "Find or add: domain, IP, range"), "Application…", "Ready lists…" and "File ▾".
  - "File ▾" holds "Import…", "Replace from file…" and "Export…".
  - Then the rule table, as today.
- The find-or-add field:
  - Typing filters the table and the count reads "0 of 128".
  - When nothing matches and the text is a valid rule, a first table row appears: "+ <kind detected: Domain / Subdomains / IP / Range> example.com — no matches", a comment field and "Add".
  - Enter adds it. Invalid text shows the reason in that row instead of "Add".
  - Applications come only from "Application…".
  - The domain hint about shared addresses (today's `rule-hint`) shows under the bar while the field has focus and the text is a domain.
- The "?" button opens the help window "How the modes work":
  - One row per mode: "No policy", "Blacklist", "Whitelist". Each row has a short line and a small track plan of that mode (heavy track = everything else, ticks = the listed rules; same drawing as Status).
  - Footer: "Local network devices (printer, NAS, router) are always reachable directly. Exceptions: the VPN's own subnet and ranges a whitelist names."
- Empty states: no policies yet ("No policies yet. A profile without a policy sends everything through the VPN." and "+ New policy"); a policy with no rules (today's empty rule text); a whitelist with no rules keeps today's yellow warning.
- Removed from this tab:
  - The profile select.
  - The track plan of the mode and the three mode levers ("Off" is now "no policy", chosen on Profiles).
  - The local network checkbox.
  - The blacklist/whitelist list tabs.
  - The "used by" policy line and the "list shared with" note.
  - The "Test a target on Status" footer link.

## Settings (mock `settings.html`, variant A)

- Three sheets:
  - **General**: start with Windows, connect on start, keep the VPN on exit, notifications, interface language.
  - **Backup**: "Save copy" with "Save…", "Restore from copy" with "Restore…".
  - **Diagnostics**: "Logs" with "Export logs…".
- One short hint line per row:
  - Start with Windows: "Open in the tray when you sign in."
  - Connect on start: "To the last profile."
  - Keep the VPN on exit: "The VPN keeps running without the window."
  - Notifications: "When the connection drops, comes back or fails."
  - Interface language: "The window, the tray menu and notifications."
  - Save copy: "Profiles with keys, policies and settings in one encrypted file."
  - Restore from copy: "Merge with what you have, or replace everything."
  - Logs: "For troubleshooting. Keys and passwords are removed."
- "Save…" opens the in-app window "Save copy":
  - Explanation line.
  - Password field ("at least 10 characters") and repeat field; today's validation messages.
  - "Save…" then asks for the file.
- "Restore…" opens the in-app window "Restore from copy":
  - "Choose file…" with the chosen file name.
  - Password field.
  - Two radio choices: "Merge — add to what you have" and "Replace — disconnect and delete everything first".
  - "Restore".
  - Today's wrong-password and damaged-file messages, plus the new "older version" message from the service.
- The inline password fields on the page are removed.

## Frontend code changes the new service needs

- `frontend/src/api.ts`:
  - `Mode` stays `"off" | "blacklist" | "whitelist"` for plans.
  - Add `PolicyMode = "blacklist" | "whitelist"`.
  - `Policy` becomes `{ id, name, mode: PolicyMode, listId }`.
  - `createPolicy(name, mode)`.
  - Add `deletePolicy(id)`.
  - `setProfilePolicy(profileId, "")` clears the policy.
  - Delete `blacklistListId`, `whitelistListId`, `allowLocalNetwork`.
- `frontend/src/dev/wails-mock.ts`: policies "Banks and government" (blacklist, 128 rules, used by two profiles), "Work" (whitelist, 2 rules), "Streaming" (whitelist, 14 rules, not used); one profile with no policy; `DeletePolicy`, `CreatePolicy(name, mode)`, `SetProfilePolicy` with `""`; the backup "older version" error.
- `frontend/src/views/ModePlan.tsx`: becomes the small plan of the help window (three modes), or is replaced by the Status `TrackPlan` with a compact size; it no longer takes `localNetwork`.
- `frontend/src/views/Policy.tsx` and `Rules.tsx`: rebuilt for the Rules layout above; presets compare their `mode` with the policy's type (today's `presets.modeWarning`).
- `frontend/src/views/Profiles.tsx`, `Subscriptions.tsx`: merged into the grouped list; the import sheet moves into the add window.
- `frontend/src/views/Status.tsx`, `TrafficChart.tsx`: summary row removed, totals in the key, kill switch in the state line.
- `frontend/src/views/Settings.tsx`: three sheets, two backup windows.
- `frontend/src/i18n.ts`:
  - Add the new strings in `en` and `ru`; `ru` must keep every key (the type check enforces it).
  - Delete the keys no screen uses any more (local network, mode levers "Off", list tabs, "shared with", "check on Status", summary labels).
  - Russian wording used in the mocks is the reference.

## DESIGN.md and surface briefs

- DESIGN.md:
  - Add the in-app window component and its exception to the Flat Sheet Rule.
  - Rules: replace "live plan of the chosen mode beside numbered levers" with the policy list, the type switch and the help window.
  - Status: the summary row is gone.
  - Profiles: the grouped list and the expandable row.
  - Refresh the sidecar with `/impeccable document` afterwards.
- `.impeccable/surfaces/frontend-src-views-policy-tsx.md` and `frontend-src-views-status-tsx.md`: their decisions from 003 are superseded by this file. Rewrite their direction contracts when the build starts.

## Done when

- Every tab matches its chosen mock in composition at 960x640, in light and dark, at 100% and 150%.
- Every action listed in Principles is reachable; the removed items above are gone.
- Keyboard: tabs, the expandable profile rows, the policy list, the find-or-add field and every in-app window work without a mouse; focus is always visible.
- `npm run build` (includes `tsc --noEmit`) passes; the mock mode (`npm --prefix frontend run mock`) shows every state listed below.
- States checked:
  - No profiles; no policies; a policy with no rules; an empty whitelist.
  - A subscription with an update error; a subscription with no profiles.
  - A profile with a missing app rule; the service stopped.
  - Import with invalid lines; restore of an old backup.
  - Russian strings at 150%.
- The impeccable finish review has run and DESIGN.md is updated.
