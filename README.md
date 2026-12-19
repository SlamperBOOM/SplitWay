![Splitway](docs/splitway-banner.png)

A Windows 11 VPN client for your own server or VPN provider. Choose which domains, IP ranges,
and applications go through the VPN, and see why a target is routed that way.

*По-русски:* клиент VPN для Windows 11 с раздельным туннелированием по доменам, IP-адресам и
программам. [Руководство пользователя на русском](docs/user-guide.ru.md); интерфейс на русском
и английском.

## Features

- **Protocols.** AmneziaWG (including 3.1) and WireGuard `.conf`, Amnezia
  `vpn://` exports, OpenVPN `.ovpn`, and proxy share links: VLESS (TLS, Reality; tcp, ws, grpc,
  http/2), VMess, Trojan, Shadowsocks (AEAD, 2022) and Hysteria2.
- **Split tunneling.** A profile can share a blacklist or whitelist policy with other profiles.
  A blacklist sends listed traffic directly. A whitelist sends listed traffic through the VPN.
  A profile without a policy tunnels internet traffic. Local network access stays direct, with
  exceptions for VPN DNS, tunnel subnets, and private ranges explicitly included in a whitelist.
  Rule edits apply without reconnecting.
- **Ready-made lists.** Russian sites, Russian IP ranges (from RIPE NCC data), and services blocked
  in Russia. Import presets into a policy alongside your own rules.
- **Connection protection.** A per-profile kill switch uses Windows Filtering Platform to block
  tunneled traffic during a drop. The client reconnects after drops, network changes, and sleep,
  and cleans up network state after a crash.
- **Subscriptions.** Happ-style subscription URLs with title, traffic and expiry, refreshed on
  the provider's schedule; profiles keep their settings across refreshes.
- **Proxy traffic.** On the Status tab, see upload and download speeds and totals for the
  current proxy connection, including profiles from subscriptions. Only data sent through
  the proxy counts. Direct traffic and separate latency checks are excluded. Totals reset
  on reconnect. Your provider reports subscription usage separately.
- **Latency and failover.** Real delay through proxy profiles and the connected tunnel, ping for
  the others; an optional backup profile after three failed reconnects.
- **Tray and notifications.** Connect, switch and disconnect from the tray; notifications when the
  connection drops, comes back or fails; optional start with Windows and connect on start.
- **Encrypted backup.** Profiles, keys, policies, rule lists and settings in one file, AES-256-GCM
  under an Argon2id key from your password.
- **Private.** Splitway collects no telemetry. Keys and passwords are stored with Windows DPAPI.
- **Self-contained.** The installer includes the protocol engines and network drivers. Setup
  creates `Splitway-OpenVPN`. The client reuses it across connections and removes it on uninstall.

## Requirements

- Windows 11 x64.
- Administrator rights once, to install the service.
- Your own VPN server or a provider's configuration: the client does not come with servers.

## Install

Run `SplitwaySetup.exe` from a GitHub release or a Windows installer workflow artifact.
Windows SmartScreen may ask you to confirm because the installer is unsigned.

- **Install** installs the app and service for everyone on this PC. Clear **Create a desktop
  shortcut** if you only want the Start menu shortcut.
- **Update** appears when you run a newer installer. Setup shows both versions and keeps
  your profiles, settings and desktop shortcut preference.
- **Repair** is available when you run the installer for the installed version again.
- **Uninstall** is available in Windows **Settings → Apps → Installed apps → Splitway**.
  Your data stays on this PC by default. To permanently remove profiles, keys, rules,
  settings and logs for everyone on this PC, select **Also delete** before uninstalling.

In **Settings → Updates**, enable **Check for SplitWay updates** to check GitHub for stable
releases at most once every 24 hours. An offer opens the release in your browser, skips that
version, or hides the offer until the next successful check. Click a Windows update
notification to open the release dialog. Use **Check for updates** for a one-time GitHub
check that includes skipped versions. The result appears under the button. Run the downloaded
installer when you are ready. **Settings → Notifications → Send notification** lets you
check Windows delivery independently of release checks.

**Check for rule preset updates** controls automatic checks. In **Rules → Preset catalog**,
**Check for preset updates** checks all local presets immediately, even when automatic
checks are off. **Update preset** saves a selected version locally. Review changes for
each connected policy and choose **Update policies** to apply them together. Cancel
preserves the current rules. **Pending policy changes** appears only while local differences
remain. **Update policies…** reopens the preview without a network request. A retired
preset has a note linking back to the catalog. Its rules stay active until disconnected.

Usage: [user guide](docs/user-guide.md) ([на русском](docs/user-guide.ru.md)).

## How it works

- `splitway-svc.exe` is a Windows service running as LocalSystem. It runs the engines, applies the
  kill switch, stores profiles and keys, and provides a local named pipe for the interface.
- `splitway-ui.exe` is the unprivileged window and tray icon (Wails v3, React). It only talks to the
  service over the pipe and checks GitHub when you enable updates.
- AmneziaWG runs inside the service through `amneziawg-go` and Wintun. OpenVPN runs
  as a separate `openvpn.exe` with the ovpn-dco driver; sing-box runs as a separate process and
  does the routing: a TUN adapter takes the traffic and sends each connection to the VPN exit or
  directly, by the policy's rules. Proxy protocols are sing-box outbounds.
- The pinned engine binaries are listed with their SHA-256 in `engines/engines.lock`; the build
  refuses any file that does not match.

## Repository layout

- `cmd/vpnsvc`: the service; `cmd/vpnui`: the GUI backend; `frontend/`: the GUI (React, Vite)
- `internal/`: everything else, testable without administrator rights (profiles, rules and
  policies, sing-box config compiler, engines, WFP planner, IPC, session manager, backup,
  subscriptions)
- `installer/`: WiX 5 MSI and setup bundle
- `rules/presets/`: the ready-made lists (generated by `tools/presets`)
- `tests/`: contract and integration tests, golden files, leak tests and lab scripts for a VM
- `docs/`: user guides

## Publish rule presets

Edit `tools/presets/src` and run `go run ./tools/presets` from the repository root (or pass
`-ripe FILE` for a local copy of the RIPE statistics). The generator uses Git history to keep
an unchanged preset's version and increment the version of a changed preset. Run
`go run ./tools/presets -check` and commit the TXT files and index together. For an already
committed candidate, pass `-base REF` with the last published revision.

To withdraw a preset, remove its TXT file and index entry in the same commit and remove its
input from the generator. To restore an ID, use a checkout with the full publication history,
restore that input, and regenerate. The restored preset advances the last published number
even when it reuses the same rules.

## Build from source

On 64-bit Windows, run from a checkout with internet access:

```powershell
.\build-installer.bat
```

The batch file reuses installed Go (the exact version in `go.mod`), Node.js 24.23.0 or later with
npm, Zig 0.15.2, and WiX 5.0.2 with its matching extensions. Zig compiles and tests the small
Windows DLL that restores focus to the installer after UAC approval. The client does not need
Zig. If WiX needs to be installed, the script can use an existing .NET SDK with a compatible
runtime. Missing tools go into a temporary directory that the script removes after the build.
The script installs the frontend packages, fetches the pinned engines,
and writes `installer/out/SplitwaySetup.exe`. The default version is **1.0.0**.
Pass a version as the first argument to stamp both executables, the MSI, and the installer bundle.

Run `./tools/check.ps1` with `golangci-lint` on `PATH` to check the Go code, frontend types, and
license notices.

After changing `go.mod` or the frontend dependencies, regenerate the licence notices:

```powershell
go run ./tools/notices
```

## Windows VM tests

Start with the [script authoring guide](tests/lab/README.md). It covers installed builds,
clean installation, unattended runs and report review. Build `SplitwaySetup.exe` on the host.
Run installation and tests that change routes or firewall filters only in a disposable VM.

## Check a pull request

Opening or updating a PR does not start GitHub Actions. After reviewing the proposed
code, the repository owner can open **Actions → PR CI → Run workflow**, keep the
default branch selected, enter the open PR number, and click **Run workflow**.
Only the owner can start the test job or re-run it.

[PR CI](.github/workflows/ci.yml) tests the PR head at the time of the run, including
PRs from forks. The run summary links to the exact commit. Check the result in
Actions. A later run resolves the PR again and may pick up newer commits.

The Windows job runs the rule editor tests, builds the frontend, downloads the pinned
sing-box for tests, runs the Go tests, and compiles the service and UI executables.
The temporary binaries stay on the runner. This workflow has read-only repository
access and no installer or release steps.

## Release

The manual [installer workflow](.github/workflows/installer.yml) runs its own checks
on the selected release revision. It records module matches separately from reachable
vulnerabilities. A failed symbol scan, scanner error or failed check blocks packaging.
The installer uses the exact Go patch version from [go.mod](go.mod) and checks the compiler
metadata of both executables before WiX runs.

Run [Build installers](.github/workflows/installer.yml) manually in GitHub Actions. Leave `tag`
empty to get `SplitwaySetup.exe` as a workflow artifact, available for one day. Enter a tag such
as `v1.0.0` to build that version and attach the installer to a draft GitHub release.

## Service commands

```powershell
splitway-svc install     # register the service and prepare the OpenVPN driver and adapter
splitway-svc uninstall
splitway-svc --repair    # clean up leftover VPN network state
```

## License

Copyright (C) 2026 SlamperBOOM

Splitway is free software, licensed under the GNU General Public License version 3 or
(at your option) any later version: see [LICENSE](LICENSE). As an additional permission under
GPL-3.0 section 7, you may combine it with the Wintun library (`wintun.dll`, WireGuard LLC's
Prebuilt Binaries License) and convey the result; the full text is in
[licenses/README.txt](licenses/README.txt).

The setup ships third-party components under their own licences, listed in
[licenses/README.txt](licenses/README.txt):

- separate programs: sing-box (GPL-3.0-or-later), OpenVPN (GPL-2.0) with OpenSSL (Apache-2.0),
  pkcs11-helper (BSD) and the Microsoft Visual C++ runtime; the ovpn-dco driver (MIT); Wintun
  (prebuilt binaries licence). The source of the GPL programs is offered in
  [licenses/SOURCE-OFFER.txt](licenses/SOURCE-OFFER.txt).
- code compiled into the executables: Go modules such as amneziawg-go, wireguard-windows and
  Wails, the Go standard library, and React, all MIT or BSD, listed with their licence texts in
  [licenses/THIRD-PARTY-NOTICES.txt](licenses/THIRD-PARTY-NOTICES.txt).

Splitway is not affiliated with or endorsed by the sing-box, OpenVPN, AmneziaWG or
WireGuard projects. All product names belong to their owners.
