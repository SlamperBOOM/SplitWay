# Writing a Windows VM test for SplitWay

Design the default run so the tester prepares a disposable VM, pastes one command
and leaves it unattended. The script checks the outcome, restores temporary state
and writes a report on the host. Include enough detail to explain the result without the console.

Use [run-009.ps1](run-009.ps1) as the example for new scripts. Older scenarios
have their own arguments, exit codes and reporting formats. Preserve their existing
commands when adding an unattended mode.

## Portable core regression tests (008)

On the host, run the seven `test-*.ps1` fixture scripts in this directory
individually with Windows PowerShell 5.1. They use synthetic inputs.

For a disposable guest, stage [run-008.ps1](run-008.ps1), its 008 helpers,
run-004.ps1, run-dns.ps1 and run-backup.ps1 under `Lab\run\008\`.
The clean install scenario expects copies of the three JSON files from
[the v1 fixtures](../../internal/policy/testdata/v1/) beside the scripts.
Prefix each filename with `v1-` and preserve the original bytes. Keep the
test VPN profiles, proxy-links.txt and subscription-url.txt in the lab root.
The clean installer and upgrade kit are pinned to specific 1.0.1 artifacts.
Verify the build and update its SHA-256 values before testing a new candidate.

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

If the test installs a build, require `-InstallerPath`, verify the expected version,
and copy the installer to a unique local directory in the guest. Programs running
as another account may not see `\\tsclient`. For those programs use a short local
`-File` command. [run-backup.ps1](run-backup.ps1) shows how to stay within the
1,024-character limit of `CreateProcessWithLogonW` and verify the child identity.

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
Compare the staged files with the sources. Keep live VM checks out of PR CI.

Give the tester the required snapshot, inputs, shell privileges, known side effects
and one command with absolute paths for the script and every input. For example,
if the host lab is at `D:\Lab`, stage all four scripts
([runner](run-009.ps1), [backup](run-backup.ps1), [DNS](run-dns.ps1) and
[routes](run-004.ps1)) under `run\009`. Use a disposable standalone Hyper-V guest
with the test service running, VPN disconnected, a test AmneziaWG profile and the
host drive redirected. Keep the host VPN off. The full run changes test accounts,
profiles and routes and stops the test engine. Run in elevated Windows PowerShell
inside the guest.

```powershell
powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '\\tsclient\D\Lab\run\009\run-009.ps1' -VM -LabRoot '\\tsclient\D\Lab'
```

After the run, match the newest report to the intended feature, suite and build.
Read the stage logs, including skipped checks and cleanup. Report what passed,
what failed and what remains unverified. Keep the run IDs distinct when a focused
rerun supplements an earlier run.
