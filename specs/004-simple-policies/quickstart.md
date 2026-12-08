# Quickstart: Simple Policies and an Always-Reachable Local Network

Run the bundle in the Windows 11 lab VM with the host VPN off. Disconnect Splitway in the VM before starting. To exercise migration, take a VM snapshot with Splitway 0.4.2 (or another v1 build installed under the Splitway name) and some v1 policies already assigned to profiles. The installer upgrades the VM in place.

Put `run-004.ps1` and `SplitwaySetup.exe` in `<lab>\run\004\`. From an elevated PowerShell in the lab root, run:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\run\004\run-004.ps1
```

Use `-ProfileName 'Name'` to select an existing AmneziaWG profile. By default, the script selects the first AmneziaWG profile or imports the first `.conf` or `.vpn` in the lab root. Use `-LabRoot 'C:\path\to\lab'` if the bundle is in a different location, or `-SkipInstall` to check a build that is already installed. An elevated shell is required for installation, service restarts and packet capture.

The report is `<lab>\results\004-<timestamp>.txt`. `FAIL` makes the script exit with code 1. `SKIP` identifies checks whose prerequisites were absent. Share the report after the run. The acceptance check on the developer's existing data still needs its own Q4 result.

Configs and links are read from the lab folder only; nothing from there is copied into the repository.

## Q1 No policy, kill switch on, LAN reachable (SC-001, US2 scenario 1-2)

1. Import an AmneziaWG profile; it has no policy (US1 scenario 4). Turn the kill switch on.
2. Connect.
3. Expect: the public address is the VPN exit's; the LAN gateway (and any LAN host given in `<lab>\lan-host.txt`) answers ping and TCP; the exit's DNS server answers a query through the tunnel (its route goes through the tunnel adapter, not the physical one).

## Q2 Whitelist naming a private range (US2 scenario 3)

1. Create a policy "Q2" of type whitelist with one private CIDR. Put a range served behind the VPN in `<lab>\vpn-private-range.txt` to choose it. The default route-lookup target is `10.250.0.0/16`.
2. Give it to the profile and connect.
3. Expect: traffic to the named range takes the tunnel (route lookup through the TUN); the LAN gateway still answers directly.

## Q3 Leak test (SC-002)

For each of: no policy, a blacklist with one public address, a whitelist with one public address:

1. While disconnected, use `pktmon` to confirm that the physical adapter sees both public probe addresses. IPv6 probes run when the VM has a working public IPv6 baseline and the capture sees both IPv6 probes. The script chooses addresses outside the profile's VPN endpoint and DNS routes.
2. Connect with the kill switch on in each mode. Capture packets from the physical network addresses while probing both addresses, browsing three sites and resolving three names.
3. Expect: without a policy, neither probe goes directly. With a blacklist, only the listed probe goes directly. In both cases the capture also checks all other destinations against the local ranges and VPN server addresses. With a whitelist, only the unlisted probe goes directly.

## Q4 Upgrade keeps the rules (SC-003)

1. The script reads policy names, active rules and profile assignments from the VM's v1 service into memory. For the developer's separate Q4 check, record these values with the installed client (`policy.list`, `rules.list.get`, `profile.list`).
2. Install the new build over it.
3. Expect: blacklist and whitelist policies keep their name, type and rules; profiles on a mode-off policy now have no policy; the service log shows `converted policies to version 2` once, and not on the next start.

## Interface smoke test after the script

1. **Status:** connect and disconnect. Check the kill-switch indicator, traffic totals and the result of testing one domain or app.
2. **Profiles:** expand a profile with Enter, change its policy and clear it again. Open Add profile, browse its three tabs and press Esc. Check that focus returns to Add profile and that subscription profiles appear under their provider.
3. **Rules:** create a temporary policy, add a domain with the find-or-add field, switch its type and check that the rule stays. Assign the policy to a profile and check that deletion is disabled. Clear the assignment and delete the temporary policy.
4. **Settings:** open the save and restore dialogs, check keyboard focus and cancel. If you have a v1 backup, check that it produces the older-version message.
5. Repeat the layout check at 960×640 in the light and dark Windows themes and at 100% and 150% display scaling. Check the Russian labels for clipping and visible keyboard focus.

## Results

- 2026-12-08, VM, build 0.4.3 (`004-20261208-203932.txt`): upgrade from 0.4.2 succeeded. The two profiles' assignments passed the migration check. The conversion was logged once and did not run again after a service restart. The v1 baseline had no blacklist or whitelist policies, so the upgrade did not exercise active-rule preservation.
- 2026-12-08, VM, build 0.4.3 (`004-20261208-204709.txt`, `004-20261208-204736.txt`): the first Q1 connection failed verification and the retry connected. Q1 passed for the gateway and exit DNS. The optional LAN device test was skipped. In Q2 the private range moved from Ethernet to `Splitway-Rules` and the gateway remained direct. Q3 remains open because the capture contained zero packet records; the VM had no working public IPv6 baseline.
- 2026-12-08, VM, build 0.4.3 (`004-20261208-205724.txt`, `004-20261208-205803.txt`): the first Q1 connection failed after three UDP DNS verification timeouts to the VPN resolver. The retry connected and answered both exit DNS checks, and the gateway remained direct. The public IPv4 check failed; the report did not record whether the probe timed out or returned the same address. Q2 passed again. In Q3, PktMon selected the NetVsc adapter but itself reported zero captured packets with no filters, so the IPv4 leak result is inconclusive. The public IPv6 probe was skipped for lack of direct IPv6 connectivity.
