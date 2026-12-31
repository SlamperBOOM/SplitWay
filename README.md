![Splitway](docs/splitway-banner.png)

# Splitway — VPN client with split tunneling for Windows 11 and Ubuntu

[Русский](README.ru.md) · [Download](https://github.com/SlamperBOOM/SplitWay/releases) · [Windows setup](#install) · [Ubuntu setup (beta)](docs/guides/ubuntu.md) · [User guide](docs/user-guide.md)

Splitway is an open-source VPN client. Route individual apps, domains or IP ranges through
the VPN and keep other traffic on your regular connection. You can also tunnel by default
and make exceptions. Check which rule applies to a destination in the app.

Import a configuration from your server or VPN provider. Splitway supports WireGuard,
AmneziaWG, OpenVPN and proxy links such as VLESS with Reality. The interface is available
in English and Russian.

**По-русски** · [Как настроить VPN для отдельных программ и сайтов](README.ru.md) · [Руководство пользователя](docs/user-guide.ru.md)

## Guides

- **Setup** · [Ubuntu Desktop](docs/guides/ubuntu.md) · [Move from AmneziaVPN](docs/guides/amnezia-import.md)
- **Profiles** · [AmneziaWG](docs/guides/amneziawg.md) · [WireGuard](docs/guides/wireguard.md) · [VLESS Reality](docs/guides/vless-reality.md)
- [Split tunneling by application and domain](docs/guides/split-tunneling.md)
- **Routing** · [Use presets](docs/guides/presets.md) · [Check a route](docs/guides/check-route.md)

## Ubuntu Desktop

The Linux beta shares the React interface and profile formats with the Windows client. It targets
Ubuntu 24.04 and 26.04 LTS on x86-64. [Linux setup and testing](packaging/linux/README.md) covers
the Debian package, systemd service, Linux application rules and the single-file VM test.
The following sections cover the Windows installer, system requirements and integration with Windows.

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
- **Latency and failover.** Splitway measures connection latency for proxies and the active tunnel.
  It uses ping for other profiles. After three failed attempts to reconnect, it can switch to a backup profile.
- **Tray and notifications.** Connect, switch and disconnect from the tray; notifications when the
  connection drops, comes back or fails; optional start with Windows and connect on start.
- **Encrypted backup.** Profiles, keys, policies, rule lists and settings in one file, AES-256-GCM
  under an Argon2id key from your password.
- **Private.** Splitway collects no telemetry. Keys and passwords are stored with Windows DPAPI.
- **Self-contained.** The installer includes the protocol engines and network drivers. Setup
  creates `Splitway-OpenVPN`. The client reuses it across connections and removes it on uninstall.

## Requirements

- Windows 11 x64.
- Administrator approval to install the service, share access or export a backup with keys.
- Your own VPN server or a provider's configuration: the client does not come with servers.

## Install

Download `SplitwaySetup-X.Y.Z.exe` from [Releases](https://github.com/SlamperBOOM/SplitWay/releases).
The release also contains the identical `SplitwaySetup.exe` for automatic updates.
The Windows installer is unsigned, so Windows may show **Unknown publisher**.
Use the project's release page for the first installation. For later updates,
SplitWay verifies the signed update manifest and checks the installer against it.

- **Install** installs the app and service for everyone on this PC. Clear **Create a desktop
  shortcut** if you only want the Start menu shortcut.
- **Update** appears when you run a newer installer. Setup shows both versions and keeps
  your profiles, settings and desktop shortcut preference.
- **Repair** is available when you run the installer for the installed version again.
- **Uninstall** is available in Windows **Settings → Apps → Installed apps → Splitway**.
  Your data stays on this PC by default. To permanently remove profiles, keys, rules,
  settings and logs for everyone on this PC, select **Also delete** before uninstalling.

In **Settings → Updates**, turn on **Check for SplitWay updates** to check GitHub for stable
releases. The first check runs when the client can reach its service. After a successful
response the next check is due in six hours, including when you skip a version. A network
failure triggers a retry after 15 minutes, then once an hour. A longer GitHub rate limit
takes precedence. Restarting SplitWay or opening its window keeps the same schedule.
**Check for updates** runs a one-time check even when automatic checks are off. It includes
skipped versions and leaves the schedule unchanged.

Install the first version with a trusted update key manually. With a trusted key and a signed
update manifest, choose **Download update** or enable **Download updates in the background**.
Background downloads are off by default and require automatic checks. The client requests
the signed manifest and full installer from GitHub without sending VPN profiles or rules.
It checks the Ed25519 signature, version, file size and SHA-256 before marking the installer
ready. If the key or release files are missing, use **Open on GitHub** to view the release.

**Installation interrupts the VPN.** Select **Install…** and confirm **Install and restart
SplitWay** when ready. Windows may ask for administrator approval. Closing the window or
quitting from the tray never starts setup. If you cancel the Windows prompt, keep using
the current version. If verification fails, retry the download. After setup the client
checks both the UI and service versions. If the client fails to reopen, start SplitWay
from the Start menu or run the official installer to repair the installation.

**Check for rule preset updates** uses a separate 24-hour interval. In **Rules → Preset catalog**,
**Check for preset updates** checks all local presets immediately, even when automatic
checks are off. **Update preset** saves a selected version locally. Review changes for
each connected policy and choose **Update policies** to apply them together. Cancel
preserves the current rules. **Pending policy changes** appears only while local differences
remain. **Update policies…** reopens the preview without a network request. A retired
preset has a note linking back to the catalog. Its rules stay active until disconnected.

Usage: [user guide](docs/user-guide.md) ([на русском](docs/user-guide.ru.md)).

## Transfer access on Windows

Use **Copy subscription link** for the entire subscription or **Copy configuration**
for one profile in it. Copying a profile leaves out the subscription URL and local rules. Your
provider may reuse credentials across servers. Choose **Show QR code** to display
access without copying a link. Anyone with the link or a scan of the code can use it.

Check the name and scope before you confirm. Windows requests administrator approval
for the helper. Canceling either prompt or showing a QR code leaves the clipboard unchanged.
Windows excludes links copied by SplitWay from clipboard history and cloud sync.
Apps that read the current clipboard can still save the link. After pasting, overwrite
it with harmless text. SplitWay skips its own copies when offering to import a profile.

**Settings → Backup → Save…** requires elevated administrator rights to export this
PC's keys. See the [transfer instructions](docs/user-guide.md#transfer-access).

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

Both installer scripts take an optional `X.Y.Z` version. Without an argument they read
[installer/VERSION](installer/VERSION). Use the same version on both platforms. Each component
must be a decimal integer without leading zeros. Windows Installer limits the three components
to 255, 255 and 65535 respectively. The following examples use `1.4.2`.

### Ubuntu x86-64

From the repository root, run the [Linux build script](build-installer.sh) as a regular user.

```bash
bash build-installer.sh 1.4.2
```

The script writes `installer/out/splitway_1.4.2_amd64.deb`. The package manager and the
client's About page show the same version. See [Linux installation](packaging/linux/README.md)
for dependencies, group membership and the separate QA runner.

### Windows x64

Run the [Windows build script](build-installer.bat) from a checkout with internet access.

```powershell
.\build-installer.bat 1.4.2
```

The batch file reuses installed Go (the exact version in `go.mod`), Node.js 24.23.0 or later with
npm, Zig 0.15.2, and WiX 5.0.2 with its matching extensions. Zig compiles and tests the small
Windows DLL that restores focus to the installer after UAC approval. The client does not need
Zig. If WiX needs to be installed, the script can use an existing .NET SDK with a compatible
runtime. Missing tools go into a temporary directory that the script removes after the build.
The script installs the frontend packages, fetches the pinned engines and writes
`installer/out/SplitwaySetup-1.4.2.exe` and the identical `installer/out/SplitwaySetup.exe`.
It stamps the UI, service, update helper, MSI and installer bundle with the supplied version.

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
Both installers use the exact Go patch version from [go.mod](go.mod). The Windows build
checks the compiler metadata of the UI, service and update helper before WiX runs.

Run [Build installers](.github/workflows/installer.yml) manually in GitHub Actions.

- Leave `tag` empty to build both installers with [installer/VERSION](installer/VERSION).
  The versioned artifacts are available for one day. This run needs no signing secrets.
- To prepare a draft, select the default branch and enter a tag such as `v1.4.2`.
  An existing tag must point to the selected commit. Both builds and package checks must
  pass before the workflow signs the update manifests. Review the draft before publishing.

Restrict the GitHub **release** environment to the default branch and require review.
Store `SPLITWAY_UPDATE_SEED` only in this environment. It is the Base64-encoded
32-byte Ed25519 seed matching the public key in [manifest.go](internal/selfupdate/manifest.go).

The release job checks the downloaded packages and copies the versioned Windows
installer to `SplitwaySetup.exe`. It signs `update.json` and `update-linux-amd64.json`
with Ed25519. Before creating the draft, it verifies both copies of the Windows
installer against the build's SHA-256 and checks the version, file name, size and
SHA-256 in the Windows manifest. Do not modify the files after signing.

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
