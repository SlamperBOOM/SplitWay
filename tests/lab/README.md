# Writing a Windows VM test for SplitWay

Give the tester **one unattended command in a prepared VM**. The runner checks
the result, restores temporary state and writes evidence to the host even on failure.

## Start here

| What are you testing? | Starting point | Entry point |
| --- | --- | --- |
| A build already installed | Ready snapshot with the expected service and test data | [009](run-009.ps1) checks the installed client. Verify its identity and version before changing state. |
| A new client build or its installation | Clean snapshot without SplitWay | [011 host preparation](prepare-011-client.ps1) creates the EXE. [011 guest runner](run-011-client.ps1) installs it through `-InstallerPath` and runs the checks. |
| A repeat on that exact installation | Same verified service, UI and engines, VPN disconnected | [011 guest runner](run-011-client.ps1) accepts `-UseInstalled` instead of `-InstallerPath`. Exclude installation from the result. |

For a new feature, reuse the **structure** of these scripts. Choose your own
version, inputs, paths, checks and hashes. The 011 preparation helper depends on
a specific offline kit. A fresh checkout can use the regular build described
below. Existing 008 packaging in the guest is specific to that historical suite.
Preserve existing commands when maintaining older tests.

| File to create in `tests/lab/` | Responsibility |
| --- | --- |
| `run-<feature>.ps1` | Guest entry point with `-VM`, `-LabRoot` and any required file arguments. Validate, run, clean up and report. |
| `test-<feature>.ps1` | Host tests with synthetic inputs. Exercise success, failure and missing evidence without touching the service or network. [Example](test-011-client.ps1). |
| `prepare-<feature>.ps1` | When a build needs staging, prepare it on the Windows host, verify the files, then print the complete guest command. |

The local files `HANDOFF.md` and `docs/test-lab.md` may provide machine-specific
paths and example commands. This guide applies even when those files are absent.

## 1. Decide what would prove the feature works

For each scenario write down the starting state, the action, the observable result
and what would make the observation inconclusive. Use a service response, an event,
an independent read-back or a measured packet count. A successful command alone
only proves that the command ran.

For example, [run-004.ps1](run-004.ps1) tests a change to an active routing rule.
It waits for `policy.applied` and checks what leaves the physical interface.

| Phase | Packets to the test address on the physical interface | LAN control packets |
| --- | ---: | ---: |
| Before adding the rule | More than zero | More than zero |
| With protection enabled | Zero | More than zero |
| After removing the rule | More than zero | More than zero |
| With protection restored and the engine stopped | Zero | More than zero |

A protected packet on that interface fails the test. An empty capture cannot prove
protection. Without the control traffic, record `incomplete`. Check recovery separately.

## 2. Provide one entry point

- Keep reusable scripts in `tests/lab/`. Stage `run-<feature>.ps1` and its helpers
  together outside the checkout in `Lab\run\<feature>\`.
  A version suffix is useful when comparing builds. Keep real profiles, credentials
  and results outside Git.
- Use Windows PowerShell 5.1 syntax for the guest. Save scripts containing non-ASCII
  text as UTF-8 with a BOM. Resolve helper paths from `$PSScriptRoot`. Accept
  `-LabRoot` for inputs and pass a single per-run `-ResultsDirectory` to child scripts.
- Supply all inputs at launch. Avoid `Read-Host`, pauses, interactive elevation and
  confirmation dialogs. Put checks that require a human, such as a tray notification,
  behind an explicit interactive switch or in a separate manual script. Describe
  what to look for and record manual observations separately.
- Allow a focused rerun when stages are independent. For example, `-DnsOnly` skips
  backup and engine shutdown. Record the selected suite so its success cannot be
  mistaken for the result of a full run.

## 3. Check the VM before changing it

Identify the required snapshot, build, privileges, tools, profiles and network
conditions. Check the guest, permissions, service state and input paths before
changing settings. Verify that the output folder is writable. Stop with a useful
diagnostic if any required setup is wrong.

Use an isolated guest for installation, account changes, VPN connections, route
changes, firewall tests and packet capture. Use a dedicated test profile. Run
desktop checks as the signed-in user and elevated checks from an already elevated
shell. Test the installed version directly unless installation is part of the test.

Programs running as another account may not see `\\tsclient`. For those programs
use a short local `-File` command. [run-backup.ps1](run-backup.ps1) shows how to stay within the
1,024-character limit of `CreateProcessWithLogonW` and verify the child identity.

### When the guest needs a new build

**On the Windows host**

1. Select the intended version explicitly. With the release prerequisites and
   pinned engines ready, run [installer/build.ps1](../../installer/build.ps1)
   with `-Version` and a fresh `-OutputDirectory`. From a clean checkout with
   internet access, [build-installer.bat](../../build-installer.bat) accepts the
   version as its first argument. It replaces `installer/out`. Preserve any
   existing build you need before using that path.
2. Deliver the standard **SplitwaySetup.exe** produced from
   [Splitway.wxs](../../installer/Splitway.wxs) and [Bundle.wxs](../../installer/Bundle.wxs).
   Even an offline preparation helper must produce this WiX Burn bundle.
   Never install the client on the host.
3. Write the build metadata in the preparation script. The standard build
   removes its temporary `bin` directory and does not create `build.json`.
   For a runner modelled on 011, populate the fields below from the same
   build. Stage the EXE, metadata and helpers together with the runner.
4. If Windows MCP blocks packaging, report the failed step and provide a separate
   host preparation command for normal Windows PowerShell. A successful
   `-CheckOnly`, a partial MSI or an older EXE in `installer/out` does not prove
   the requested bundle exists. Mark the guest command as conditional until the
   host preparation succeeds.

| Field in the 011 example | Where to get it |
| --- | --- |
| `version` | Explicit target version. Check the finished EXE's `ProductVersion` against it. |
| `installerSha256` | SHA-256 of the final `SplitwaySetup.exe`. |
| `serviceSha256`, `uiSha256` | Save the two `SHA256=` values printed by [Assert-ReleaseBinary](../../installer/toolchain.ps1) for the service and UI before cleanup, or hash the exact prebuilt files used during offline packaging. |
| `coreSha256` | The `splitway-core.exe` entry under `binaries` in [engines.lock](../../engines/engines.lock). The upstream ZIP has a different hash. |

**Inside the disposable Windows 11 x64 guest**

1. For a fresh install, reject an existing installation or running client.
   Require an absolute `-InstallerPath` to `SplitwaySetup.exe` via the redirected
   drive. Use a separate explicit mode for a retest or upgrade.
2. Copy the EXE into a unique local directory restricted to administrators and
   SYSTEM. Check the local copy's `ProductVersion` and SHA-256 against the
   expected build before launching it. Reject missing or mismatched values.
   Never compile the client, run WiX or invoke the inner MSI with `msiexec` in
   a new guest test.
3. Start the staged EXE with `/quiet /norestart` from an already elevated shell.
   Set a timeout, record the native exit code and stop on failure. Keep raw
   setup logs in the guest and remove temporary files in `finally`.
4. Wait for `splitway-svc` to be running with a PID. Check its executable, the
   IPC server PID and the version returned by `hello`. Verify the expected file
   hashes and disconnected state before sending profile data. A successful
   installer exit alone cannot establish that the service is ready.

## 4. Bound the work and clean up

- Give each service call, process and state transition a deadline. Wait for the
  expected state or event. Log the last observed state on timeout.
- Check every native exit code immediately. Run child scripts in separate
  `powershell.exe -NoProfile -NonInteractive -File` processes and save
  `$LASTEXITCODE` before invoking another command.
- Retry only a known transient condition, with a limit and the first outcome in
  the report. One retry of an empty baseline is safe. Do not repeat destructive
  steps or turn a detected leak into a pass by retrying.
- Save the original settings. In `finally`, stop only the capture and processes
  owned by the run, restore settings, disconnect the test session and remove
  temporary accounts, profiles, policies and files. Report cleanup errors as
  failures. Keep the report when a step throws. Restore the VM snapshot before
  another independent run.

## 5. Measure network behavior when relevant

Changes to routing or the privileged service require a leak test. Observe both
a tunneled and a bypassed destination on the expected interfaces. Confirm that
the capture can see the control traffic before relying on any zero count. Stop
only a capture you started and still own.

For a runner that identifies its `pktmon` session by an ETL file, use a unique
file name and file-backed logging (`--log-mode circular`) on every attempt.
The `memory` mode can leave that name unavailable during the ownership check.
Confirm the name after startup and again before stopping. If ownership is
uncertain, do not issue a global stop. Fail the check, flag any unconfirmed
stop in the report and tell the operator to check `pktmon status` in the guest.
Report file cleanup separately. Test ownership loss and the retry with mocks.

After a live rule edit, wait for `policy.applied` and allow the engine to reload
its rule files before measuring the next request. For example, 011 waits for two
more fresh samples in the same session. End the measurement window before
converting captures so that processing time cannot inflate the byte count.

Start capture before connecting with a cold DNS cache. In Hyper-V, `pktmon`
with `--comp nics` and filtering by physical source address can avoid an empty
capture from a single adapter component. Keep raw ETL and pcapng files in a
temporary guest folder and delete them after extracting counts.

[run-dns.ps1](run-dns.ps1) uses fresh names for each policy. Check that the
capture sees physical outbound DNS questions before connection and a distinct
direct system lookup after connection in each policy mode. Count protected
names on the physical interface separately. A DNS answer or a match across
all adapters cannot establish which route the request used.

Record the network scope. If IPv6 is optional and there is no physical IPv6
route, report the omission and limit the conclusion to IPv4. If dual stack is
required, missing IPv6 evidence leaves the result incomplete. A route lookup
error is a failure. Leave the machine's network capabilities unchanged.

## 6. Preserve one result per run

Create `runs\<UTC timestamp>-<unique suffix>\` next to the entry point. Keep a
`report.json` and a short log per stage there. Record the run ID, mode, suite,
tested build, scope, exclusions, checks and exit codes. Include the failing step,
a safe error category and measured values. Keep older service errors separate
from events that occurred during the run. Never export credentials, profile
contents, full service logs or packet payloads.

| Exit code | Result | Meaning |
| --- | --- | --- |
| `0` | `pass` | All required checks in the selected scope have evidence. |
| `1` | `fail` | An assertion, execution, prerequisite or cleanup failed. |
| `2` | `incomplete` | A required observation is missing, for example a positive control. |

Failures take precedence over incomplete results, which take precedence over
success. Stop on failure. After an incomplete stage, continue only with independent
checks if cleanup succeeded. List optional skips with reasons. A missing report
or a run with no checks cannot establish success.

## 7. Hand off and review

On the host, parse every staged script with the target PowerShell version and test
safe parts with fixtures. Check a passing case, a failing case and missing evidence.
Compare source and staged script SHA-256 values, including helpers. For installation,
test rejection of the wrong version, a wrong hash, a relative path and a raw MSI.
Simulate a service startup timeout. Keep live VM checks out of PR CI.

Before handoff, state which machine runs each command. Supply a host command
only when preparation is still needed. Give the guest a complete copyable command
with `powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File`.
Use absolute UNC paths for the script, lab root, installer and other files, so
the working directory does not matter. Keep secrets in the lab input files.

Name the snapshot, version, required inputs, shell privileges and lasting changes.

For **an installed build**, if the host lab is at `D:\Lab`, stage all four scripts
([runner](run-009.ps1), [backup](run-backup.ps1), [DNS](run-dns.ps1) and
[routes](run-004.ps1)) under `run\009`. Use a disposable standalone Hyper-V guest
with the test service running, VPN disconnected, a test AmneziaWG profile and the
host drive redirected. Keep the host VPN off. The full run changes test accounts,
profiles and routes and stops the test engine. Run in elevated Windows PowerShell
inside the guest.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '\\tsclient\D\Lab\run\009\run-009.ps1' -VM -LabRoot '\\tsclient\D\Lab'
```

For **a clean installation**, this example assumes the 011 host helper has
prepared the 1.0.12 kit, including `build.json`, under `D:\Lab`. Use a standalone
Hyper-V guest outside a domain, with a physical IPv4 default route, VPN off,
`pktmon` idle and the host D drive redirected. In `-LabRoot`, supply one HTTPS
subscription URL in `subscription-url.txt`. If that file is absent, the runner uses
the first link in `proxy-links.txt`. Use elevated Windows PowerShell 5.1.
The client stays installed after the run.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '\\tsclient\D\Lab\run\011-client-1.0.12\run-011-client.ps1' -VM -LabRoot '\\tsclient\D\Lab' -InstallerPath '\\tsclient\D\Lab\run\011-client-1.0.12\SplitwaySetup.exe'
```

When the tester reports completion, open the `CustomVPNClient-lab` project via
Windows MCP. Select the latest matching `run\<feature[-version]>\runs\<id>\`
by time, mode, suite, script revision and build. If the report is absent, identify the last stage
with a log. An installation failure leaves the feature checks untested.
Read the stage logs, including skipped checks and cleanup. Report what passed,
what failed and what remains unverified. Keep the run IDs distinct when a focused
rerun supplements an earlier run.

## Windows security checks (026)

Use the installed-client snapshot from [027–028](#run-the-automated-027-and-028-checks)
with Splitway 1.4.270, automatic connection off, and the UI closed.
The [clipboard probe](probe-026.go.in)
runs the new Windows clipboard code in a separate process. The installed UI on
this snapshot still uses the old code. No setup or release key is needed.

[Host preparation](prepare-026.ps1) reads the original installed build record
from `run\027-028\build.json` or `-InstalledBuildPath`. It compiles the probe
using a Go test overlay, runs [synthetic tests](test-026.ps1) under Windows
PowerShell 5.1 and verifies the kit in `run\026`. Skip preparation if the kit
is already staged. A changed build needs its own record and matching snapshot.

1. Use a disposable standalone Windows 11 x64 Hyper-V guest, signed in to
   Explorer. Redirect drive D and disable RDP clipboard sharing. Use a test
   account with Windows clipboard history enabled. Leave the guest clipboard
   empty or holding only the exact command below. No second device is needed.
2. Keep the host and guest VPNs off. The default check needs no VPN profile,
   IPv6 route, service connection or packet capture.
3. In elevated Windows PowerShell 5.1 as the signed-in user, run this once.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab\run\026\run-026.ps1' -VM -UseInstalled -LabRoot '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab'
```

[The runner](run-026.ps1) defaults to `Clipboard`. The legacy `-Suite All` now
also selects only the clipboard checks. It verifies the hashes of the two scripts
and the probe before running it. It checks both synthetic links, the exclusion
format, the SplitWay marker and import suppression. It simulates approval,
denial and QR generation. The [history check](clipboard-026.ps1) compares the
pasted text after the writer exits and removes only its own test entries.

The local history must contain both controls (`SW026-START` and `SW026-END`)
and neither synthetic link. A link in history or a cleanup error fails the
run even if a control is missing. Cross-device sync is excluded from 026.
The Windows clipboard exclusion format remains mandatory for both links.
Use only synthetic data. The automated test simulates UAC and generates
a QR image without opening the real dialogs.

See `run\026\runs\<id>\report.json` and the stage logs. Exit codes are 0 for
the selected checks passing, 1 for a failure including cleanup, and 2 for
missing evidence such as a disabled history or an absent control.

### Separate IPv6 task

Only an explicit `-Suite IPv6` runs the [IPv6 check](network-026.ps1).
Use one self-contained test `.ovpn` at the lab root, working IPv4 and IPv6 on
both the physical connection and the VPN, Windows Firewall on and pktmon idle
without filters. This check uses direct DNS controls, two IPv6 addresses of
`www.cloudflare.com` and HTTPS requests to its trace endpoint. It verifies
the service path, SHA-256, PID, IPC owner, version and installed binaries.

The network check creates a temporary OpenVPN profile, whitelist
and outbound firewall rule, stops only the verified service child, and follows
Connected → Reconnecting → Connected with the kill switch on. A single
file-backed capture spans connection through recovery. Positive controls
include direct traffic, unique DNS lookups, tunnel socket addresses and
distinct HTTPS exits. [Packet counts](packets-026.ps1) cover protected IPv6
traffic and protected DNS over IPv4 and IPv6. No physical IPv6 route, missing
controls or an unobservable tunnel leave the check incomplete.

If capture ownership is lost, check `pktmon status` in the guest. The runner
removes its temporary data, local captures and firewall rule. Service logs
and the last profile reference may remain. Reset the snapshot after testing.

## Run the automated 027 and 028 checks

Start with a clean, standalone Windows 11 x64 Hyper-V snapshot without Splitway.
Keep the host and guest VPNs off. Use an enhanced session with drive D redirected,
an interactive Explorer desktop, WebView2, working IPv4 internet, Windows Firewall
and an idle pktmon. Use only disposable test profiles. The lab root must contain
one self-contained `.ovpn` and `proxy-links.txt` with a working supported proxy
on the first non-comment line. Add one AmneziaWG `.vpn` or `.conf` if available.
Use different public IPv4 exits for the primary, backup and direct connection.

On the Windows host, run [prepare-027-028.ps1](prepare-027-028.ps1) with Windows
PowerShell 5.1 and Git available. The host needs internet access for the pinned
toolchain and dependencies. Pass `-LabRoot` to change the default lab directory.
The script tests the runners, builds version 1.4.270 from the current working tree
in a temporary directory, builds the offline UI probe and stages the verified kit.
`-CheckOnly` runs synthetic tests without building or staging.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File .\tests\lab\prepare-027-028.ps1
```

After **Ready**, copy the single command it prints into elevated Windows
PowerShell 5.1 in the guest as the signed-in desktop user. Leave the session
unlocked and let the test window run without interacting with it.

- [028](check-028.ps1) runs a separate Wails test binary built with the same
  React assets. It simulates notification activation and tray actions, checks
  the dialog in three window states and uses a signed offline download. It stops
  before installation. Windows toast delivery and physical clicks remain manual.
- [027](check-027.ps1) exercises the installed service. It verifies both exit
  addresses, blocks outbound traffic for the installed OpenVPN engine, then
  tests initial unavailability and an established connection dropping. The
  second case stops only the verified service child. The test checks three
  retries, one switch, a 15-second bound, the backup exit and a physical
  connection attempt during recovery. When timing cannot be proven it records
  `incomplete`. It can try up to three proxy links if the backup is unavailable.
- The [IPv4 route check](run-011-client.ps1) separately verifies the tunneled
  and direct paths with pktmon, socket evidence and positive controls. Follow
  the manual steps below to examine every packet during a handoff.

[The runner](run-027-028.ps1) writes stage logs, child evidence and
`runs\<id>\report.json` in the staged directory. A failed stage stops the run.
For a focused retest after successful cleanup replace `-InstallerPath <path>`
with `-UseInstalled -Suite 027` or `-UseInstalled -Suite 028`. The client,
service logs and last profile reference may remain. Restore the clean snapshot
between independent runs and after any cleanup failure.

## Manual checks for failover and update visibility (027 and 028)

Use a disposable Windows 11 x64 guest with the candidate build installed and
the host VPN off. Verify the service and UI hashes against the build record.
Record these observations separately from automated results. Restore the
snapshot between independent runs.

### Failover and leakage (027)

Use two lab profiles with distinct, independently verified exit addresses.
Set B as the backup of A, enable the kill switch on both and use the same split
policy. Choose two controlled IPv4 HTTPS targets, one tunneled and one bypassed.
Follow the [capture requirements](#5-measure-network-behavior-when-relevant).
Start the capture in an elevated guest console before connecting. Verify both
targets on the physical interface before protection and keep a LAN control
active during the test.

1. Make only A unavailable at the lab server before connecting. In a separate
   run, connect A, verify its exit and then stop responses from A.
2. In both runs, count three failed reconnect attempts on A, excluding the
   initial request. Measure from the third failure to verified Connected on B.
   Expect at most 15 seconds, one `session.failover` from A to B, one switch
   notification when enabled, and B selected in the window and tray.
3. Check that the tunneled target never appears on the physical interface
   during retries or handoff. On B, confirm its packets on the TUN and its
   exit address at the server. Confirm the bypass target on the physical
   interface with the original exit address. Missing controls are inconclusive.
4. Repeat with A restored before the third failure, then with manual disconnect
   and with a manual profile switch. None should trigger a pending failover.
   With both servers down and B pointing to A, expect a reason and no return
   to A. Restore the servers, disconnect and clean up captures and profiles.

### Update visibility (028)

Use a signed lab release newer than the installed candidate, with automatic
checks enabled and background downloads off. Run the UI as the signed-in user.
Repeat with the window open, minimized and hidden in the tray.

1. Ignore the notification. Open the window normally and verify the version
   and tray entry. Clicking the notification should open that release once.
2. Choose Later. The tray entry must remain. Reopen the window several times
   and expect one reminder only after the next successful scheduled check.
   Repeat with update notifications muted and expect no toast.
3. Click the tray entry twice during a transfer. Verify a single download
   and the same progress, cancel it, retry and wait for verification. A click
   now offers installation with separate confirmation. Decline installation.
   For a release without signed assets, check for an explanation and a link.
4. Skip the release, restart and verify that neither the tray nor the window
   offers it. A manual check should still find it. Publish the next version
   to the local lab feed and verify that the next scheduled check offers it.

## Test notification preferences (019)

On the Windows host, [test-019-core.ps1](test-019-core.ps1) runs the Go tests for
notification routing, settings, release activation and backup. It needs cached Go
modules. Use `-Offline` with the prepared vendor tree in `tools/lab/015-go`.

To rebuild the standalone probe, choose a new lab root on a redirected drive.
Run these commands from the SplitWay checkout in Windows PowerShell 5.1.

```powershell
$kit = 'D:\Lab\run\019'
.\tests\lab\prepare-019.ps1 -OutputDirectory $kit
.\tests\lab\test-019.ps1 -ProbeDirectory $kit
```

[Preparation](prepare-019.ps1) also accepts `-Offline`. It builds the regular
GUI package with a [test entry point](driver-019.go.in) via Go's overlay,
writes hashes and prints the guest command. The [host checks](test-019.ps1)
exercise the probe with a recording sender and reject incorrect or missing
history. The probe EXE may also stay in the host build folder. Stage the two
scripts and `build.json` together and pass the EXE's redirected path in `-ProbePath`.

Use a clean standalone Windows 11 x64 Hyper-V snapshot with notifications
enabled, no SplitWay installation and the host drive redirected. Keep VPN off
on both machines. Run the printed command in a non-elevated Windows PowerShell
5.1 console as the signed-in Explorer user. No credentials or profiles are needed.

The [guest runner](run-019.ps1) verifies the local copy, uses a temporary app ID
and compares eight entries in Windows notification history with their expected
titles, activation data and the probe's counters. It checks callbacks to the UI
even when delivery is muted. It clears the test history and removes its temporary
registration and files. Only the report and stage logs should remain under
`run\019\runs\<id>\`. Exit codes are 0 for pass, 1 for failure and 2 for missing
observations. The probe simulates events, focus and denied permission. It does
not verify VPN connectivity, banner visibility, sound or a physical click.

## Test a self-update (016)

On the Windows host, use 64-bit Windows PowerShell 5.1 with Git on PATH and
internet access for build dependencies. Run [prepare-016.ps1](prepare-016.ps1)
from any directory. Add `-CheckOnly` to test the scripts and source selection
without building. The default command builds both WiX bundles.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File 'D:\Projects\Vibecoded\SplitWay\tests\lab\prepare-016.ps1'
```

Preparation tests the update code, creates a temporary signing key, pins the
public key in a temporary source tree and signs the 1.3.161 manifest. The test
client reads release responses from local files and records update phases in its
cache. Keep these builds in the lab. They cannot authenticate production updates.
Preparation preserves previous reports and replaces the named kit files only
after the build and offline verification succeed. Wait for `Ready`.

### Try the desktop update yourself

Use a clean standalone Windows 11 x64 Hyper-V guest with the host D drive
redirected. Leave VPN off on both machines. In elevated Windows PowerShell
5.1, under the account running Explorer, run the command below. This mode
needs no profile, subscription, internet access or packet capture. Keep
the drive connected for the report.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab\run\016\run-016.ps1' -VM -LabRoot '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab' -InstallerPath '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab\run\016\A\SplitwaySetup.exe' -Demo
```

1. The script installs 1.3.160, sets the language to Russian and opens the
   standard desktop client. Skip the welcome screen and wait for the 1.3.161
   banner. Leave the offer open.
2. To download manually, leave background downloads off and choose Details
   and then Download update in the banner. To test a background download,
   enable it in Settings under Updates. SplitWay reads the signed release,
   downloads the installer and verifies it. The lab feed
   tries a guest file symlink to the installer on the redirected drive so
   you can see the transfer. If unavailable, it uses the checked local copy,
   which may finish quickly. On a transfer error wait for the console to
   announce the local copy, then retry in the app.
3. In Details choose Install and confirm the restart. To test cancellation,
   decline the Windows UAC prompt and check that 1.3.160 stays open.
   Choose Retry, confirm installation again and approve UAC. The installed
   helper runs the verified local bundle. Look for version 1.3.161 in the
   reopened window.

The script observes the original client for up to 30 minutes. On upgrade it
checks the new window, startup result, installed files, service and shortcuts.
The `016-demo` report under `run\016\runs\<id>` records observed phases.
A timeout or closing the client before installation leaves the observation
incomplete. The app, settings, cache and lab feed stay in the guest.
Do not combine `-Demo` with `-Interactive`.

#### Repeat the demo after uninstalling SplitWay

Uninstall SplitWay in the disposable guest and wait for setup to exit.
Repeat the same command. If you have removed the lab feed or changed kits,
append `-Repeat` to `-Demo`. This explicitly allows preserving leftover
folders even when the previous feed cannot be identified. The runner
still rejects a running client, registered product, service, shortcuts,
nonempty installation folder or linked data directory.

After verifying the kit, the runner renames any remaining directories in
place. It appends `.lab016-<id>` to each name and records the suffix and
folder labels in the report. The next download starts with an empty cache.

- `FEED` is `%ProgramFiles%\SplitwayLab016`.
- `CACHE` is `%LOCALAPPDATA%\Splitway\updates`.
- `DATA` is `%ProgramData%\Splitway`. It can contain profiles and settings.

The previous data stays in the guest. Restore the clean snapshot after
testing. The acceptance modes still require a fresh snapshot for each run.

### Run the acceptance checks

Use a **clean** Windows 11 x64 Hyper-V snapshot outside a domain, with the
host D drive redirected, an IPv4 default route, VPN off on both machines and
`pktmon` idle. In the lab root provide one test HTTPS URL in
`subscription-url.txt`, or remove that file to use the first link in
`proxy-links.txt`. Run the following in elevated Windows PowerShell 5.1 under the
same account as the standard Explorer desktop.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab\run\016\run-016.ps1' -VM -LabRoot '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab' -InstallerPath '\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab\run\016\A\SplitwaySetup.exe'
```

- [The runner](run-016.ps1) installs 1.3.160, sets up a synthetic profile and
  rule, then watches the standard desktop client download 1.3.161. It checks
  the cached bytes against the signed kit. [The offline probe](driver-016.go.in)
  corrupts private copies and exercises cancellation and failure codes with a
  callback that never executes an installer.
- In unattended mode the elevated runner starts the verified downloaded EXE
  and reopens the GUI through Explorer. It verifies the new GUI's startup
  result, service identity, shortcuts, saved data and schedule. It also checks
  that Burn rejects a real downgrade and that 1.3.161 still works.
- To test the actual helper and UAC instead, append `-Interactive` on a fresh
  snapshot. Follow the prompts in the console. Confirm the update
  in the client, decline UAC, then retry and approve it. Record what you saw
  separately. Unattended mode only simulates the cancellation result.
- The [route test](run-011-client.ps1) temporarily connects the lab profile,
  changes routes and captures packets for direct and tunneled IPv4 HTTPS.
  The scripts remove their fixtures and captures. The installed client,
  service logs and last profile reference may remain. Restore the snapshot
  before the next run.

Review `run\016\runs\<id>\report.json`, the stage logs and
`routes\report.json` in the same run. Exit codes are 0 for pass, 1 for
failure and 2 for incomplete evidence. If a timeout or loss of capture
ownership is reported, check the guest for an active setup, VPN or packet
capture before resetting it.

## Portable core regression tests (008)

On the host, run the relevant 008 fixture scripts individually with Windows
PowerShell 5.1. They use synthetic inputs.

For a disposable guest, stage [run-008.ps1](run-008.ps1), its 008 helpers,
run-004.ps1, run-dns.ps1 and run-backup.ps1 under `Lab\run\008\`.
The clean install scenario expects copies of the three JSON files from
[the v1 fixtures](../../internal/policy/testdata/v1/) beside the scripts.
Prefix each filename with `v1-` and preserve the original bytes. Keep the
test VPN profiles, proxy-links.txt and subscription-url.txt in the lab root.
The clean installer and upgrade kit are pinned to specific 1.0.1 artifacts.
Verify the build and update its SHA-256 values before testing a new candidate.
