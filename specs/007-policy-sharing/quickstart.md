# Verification: Bulk Domain Import and Policy Sharing

## Bulk text import

1. Open a policy and choose the paste action in the rule-file menu. Paste `challenges.cloudflare.com, statsigapi.net, featuregates.org, sentry.io, intercom.io, intercomcdn.com`. Confirm six added rules.
2. Paste `SENTRY.IO, , invalid host, *.example.net # shared, comment` followed by a line containing `192.0.2.0/24`. Confirm one duplicate, two additions and an error on line 1, entry 3. Check that the wildcard comment is `shared, comment`.
3. Repeat with a CRLF text file containing those lines and `app:C:\Tools\My, App\app.exe # local, path`. Verify the app path is parsed as one rule. Exercise append and confirmed replace. Confirm that a plain-text export can still be imported.

## Policy file

1. Create a whitelist with a commented domain, wildcard, IP, CIDR and app rule, and apply a preset such as the bundled Russian IP ranges to a separate test policy. Export both. The whitelist reports one app omission before it can be saved.
2. Import both files into a clean store with networking offline. Check the names, types, rule order, comments and preset groups. The destination policy has its own IDs, appears selected and has no profile assigned. Import the whitelist twice and verify both copies exist.
3. Try a policy file with an unsupported version, an application rule, and invalid JSON. Each reports an error and leaves the number of policies unchanged. Exercise file-dialog cancellation for both operations.

## Windows lab

Use the capture and egress checks in `docs/test-lab.md`. Start with a connected blacklist profile and a known target that currently tunnels. Append its domain from the pasted list. Keep the session connected and confirm the target now bypasses while an unlisted control target still tunnels. Then import a whitelist with a known tunneled target, confirm import alone does not change the active route, explicitly assign it, and verify after reconnect that the listed target tunnels and the unlisted control bypasses. Use targets with distinct, resolvable public IPs. The lab script pins each target, measures its public IPv4 directly and through an empty blacklist, then checks the expected exit after each policy change. The two baseline exit addresses must differ for each target. When pktmon records packets on the exit interfaces, the script also checks for unexpected interfaces. Splitway-Rules is the ingress TUN shared by both exits. If no egress packets are captured, the report records that the verdict comes from the HTTPS probes. Keep the report, pktmon diagnostics and any capture files together in the run folder.

## Verification status

- The `internal/rules` and `internal/policy` suites and the targeted `TestIPCPolicyShare` and `TestIPCRulesImportCommaDomains` tests passed. They cover bulk parsing, policy validation, file round trips, rollback after a failed policy write, and the IPC router with temporary stores.
- `go vet ./...` and `npm.cmd --prefix frontend run typecheck` passed. Lint reported zero issues on lines changed relative to `HEAD` and six diagnostics on existing code in `internal/platform/windows/network_profile.go` in the full run.
- `go test ./...` returned access errors for named pipes, the Windows autostart registry key and ICMP. It also reported failures in `TestSecureDir` (an unexpected DACL) and `TestTesterDelays` (no latency result for the direct loopback target).
- The initial host run of the mock frontend timed out on the loopback address. The later Windows VM run recorded PASS for the native dialogs.
- Hyper-V's `Get-VM -Name CVPN-Lab` failed through CIM during host diagnostics.
- 2026-12-10, Windows VM, Splitway 1.0.1 (report from 22:52:52): the bulk-import checks passed and the operator recorded PASS for the native dialogs. The lab script expected the wrong IPC code for the invalid app rule (the service maps it to `RULE_INVALID`). The scenario now checks that code and confirms the policy count stays the same. Both direct probes returned a public IPv4 address, but the capture contained zero packet records, so neither routing scenario ran.
- 2026-12-10, Windows VM, Splitway 1.0.1 (automated run from 23:07:34): all eight IPC checks reached before the network phase passed, including invalid app and version rejection with an unchanged policy count. Both direct probes returned a public IPv4 address, but the PCAPNG again contained zero packet records. The live blacklist, unassigned import and assigned whitelist routing checks are still pending.
- 2026-12-10, Windows VM, Splitway 1.0.1 (run from 23:26:40): all 22 automated checks passed. HTTPS observed the listed target bypass and the control tunnel after the live blacklist edit. Both exits stayed the same after importing the whitelist without assigning it. After assignment and reconnect, the listed target tunneled and the control bypassed. PktMon counters saw traffic on the guest Ethernet and OpenVPN DCO adapters, but all five PCAPNG exports contained zero packets. The feature owner accepted the HTTPS exit checks for T018 and waived per-probe packet capture.
