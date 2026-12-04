# Contract: vpnsvc install, uninstall, repair, and start-up cleanup

`vpnsvc.exe` commands run as SYSTEM: from MSI deferred custom actions (`install`, `uninstall`) or by an administrator (`repair`). Start-up cleanup runs inside the service before it accepts IPC. Every path is fixed relative to the executable; nothing comes from the GUI (Constitution V).

## `vpnsvc install`

In this order; any failure exits non-zero with a message naming the step and cause (FR-006), and the MSI rolls back:

1. Register the service (unchanged from 001).
2. Verify `engines\ovpn-dco\ovpn-dco.inf` against `engines.lock`.
3. `pnputil /add-driver <inf> /install`; parse the published name (`oemNN.inf`) and store it in `HKLM\SOFTWARE\CustomVPNClient\DcoDriver`. If pnputil reports the package is already in the store, store that published name too, and mark `DcoDriverShared=1`.
4. Create the adapter `cvpn-ovpn` with `engines\openvpn\tapctl.exe create --hwid ovpn-dco --name cvpn-ovpn` unless an adapter with that name exists.

Re-running `install` (upgrade, repair from Apps) is idempotent.

## `vpnsvc uninstall`

Best effort; never fails the MSI (unchanged `Return="ignore"`):

1. Stop and delete the service (001).
2. Delete the adapter `cvpn-ovpn` (`tapctl.exe delete cvpn-ovpn`).
3. Delete the driver package (`pnputil /delete-driver <stored name>`, no `/force`) only when all hold:
   - `DcoDriverShared` is not set;
   - no other device with hardware ID `ovpn-dco` exists;
   - `HKLM\SOFTWARE\OpenVPN` does not exist.
   Otherwise leave it (FR-006). Remove the registry values either way.
4. The profile data folder is kept (001).

The decision in step 3 is a pure function of those three inputs and is unit-tested first.

## Start-up cleanup and `vpnsvc repair` (FR-007, FR-008)

Removes what a crash or the previous version left:

- Kill processes whose image path is one of the client's own engine paths (`engines\sing-box\sing-box.exe`, `engines\openvpn\openvpn.exe`). Never a process started from any other path.
- Remove the metric-9000 exit routes on `cvpn-awg`, `cvpn-ovpn` and the 0.1.x adapter `OpenVPN Data Channel Offload` (only routes the client adds: prefix `0.0.0.0/0` or `::/0` with metric 9000).
- Delete the 0.1.x tunnel service `AmneziaWGTunnel$cvpn-awg` through the service manager if it exists.
- Remove WFP filters of the client's provider (001, unchanged).
- `cvpn-awg` needs no step: Wintun deletes it when the service process ends (verified in spike S-A; if not, close it by name here).
