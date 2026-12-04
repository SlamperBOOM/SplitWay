# CustomVPNClient user guide

CustomVPNClient connects Windows 11 to your own AmneziaWG or OpenVPN server and decides, per
site, address, or application, which traffic goes through the VPN and which goes directly
through your own internet connection (split tunneling).

The client has two parts: a background service that does the networking (installed once, with
administrator rights) and the window you work in. If the service is stopped, the window says
so, offers **Start service**, and hides **Connect**.

## Install and remove

Run `CustomVPNClientSetup.exe` and confirm the administrator prompt. It installs the service
and the window with everything they need for both protocols, and adds CustomVPNClient to the
Start menu. No separate OpenVPN or AmneziaWG program is installed: the client carries its own
copies, plus the OpenVPN network driver (ovpn-dco) and its own network adapter `cvpn-ovpn`. An
OpenVPN or AmneziaWG program you installed yourself is left alone and not used.

To remove it, use **Settings → Apps → CustomVPNClient**. This removes the client, its adapter,
and the ovpn-dco driver, unless another OpenVPN on the computer uses that driver. Your profiles
and rules stay in `%ProgramData%\CustomVPNClient`.

Version 0.1 installed OpenVPN and AmneziaWG as separate programs. Updating keeps them installed
(you may use them for other things); remove them in Apps if you don't.

Licences of the included components, and where to get the source of the GPL ones, are in the
`licenses` folder of the install folder (`README.txt`, `SOURCE-OFFER.txt`).

## Profiles

- **Import**: paste the configuration text or choose the file. Supported: AmneziaWG and
  WireGuard `.conf` files, Amnezia `vpn://` exports, and OpenVPN `.ovpn` files (including
  inline certificates and `auth-user-pass` credentials).
- Keys and passwords are stored encrypted by Windows (DPAPI) and are readable only by the
  service. They never appear in the window, in the profile list, or in the logs.
- You can rename and delete a profile, and switch its kill switch on or off.

## Connecting

Choose a profile and press **Connect**. The status shows the state (Connecting, Connected,
Reconnecting), the active profile, and live traffic. An error stays on screen until you
dismiss it.

## Split tunneling

Each profile uses a policy. A policy has a mode and two rule lists:

| Mode | Effect |
|------|--------|
| Off | Everything goes through the VPN. |
| Blacklist | Everything goes through the VPN except the targets in the blacklist, which go directly. |
| Whitelist | Only the targets in the whitelist go through the VPN; everything else goes directly. |

Both lists are kept when you switch modes. Several profiles can share one policy, or a new
policy can share the lists of another one.

### Rule kinds

| Kind | Example | Matches |
|------|---------|---------|
| Domain | `example.com` | This name only. |
| Wildcard domain | `*.example.com` | Every subdomain, not `example.com` itself. |
| IP address | `203.0.113.7` | This address. |
| Address range | `198.51.100.0/24` | Every address in the range. |
| Application | `C:\Program Files\App\app.exe` | Every program in that folder and its subfolders. |

An application rule covers its folder, not only the one file: two programs installed in the
same folder share their rules. Exception: a program directly in a drive root, directly in a
top-level folder, or under `C:\Windows\` matches only itself. A rule whose program no longer
exists stays in the list and is marked with a warning.

When several rules match, the most specific one decides: application, then IP address, then
domain, then wildcard domain (the longer one wins), then address range (the narrower one
wins).

### Applying changes

A rule change applies within seconds without reconnecting. It affects new connections only:
connections that are already open keep their route until they close. A change of mode, of the
local network option, or of the kill switch reconnects the session.

### Import, export, and "Test a target"

- **Import** reads a text file with one rule per line and either appends to the list or
  replaces it. Lines that are not valid are skipped and reported with their line numbers.
- **Export** saves the list in the same format.
- **Test a target** shows, for a domain, IP address, or program, whether it would go through
  the VPN or directly, and which rule decides.

## Limits of domain rules

- **Domain rules work by addresses.** The client resolves the domain and routes its addresses
  (and the name, when it can see it in the connection). Other sites that share an address with
  it, for example sites behind the same CDN, follow the same rule. "Test a target" warns when
  it finds a shared address.
- **Wildcard domains** are learned from DNS answers: a subdomain is matched once something on
  the computer looks it up.
- **Not covered**: programs that use their own encrypted DNS (DNS over HTTPS inside a browser,
  for example) or connect to hard-coded IP addresses. Their traffic is not seen as that domain.
  Use an IP address, range, or application rule for them.
- Names that go directly are resolved by your own network's DNS server; names that go through
  the VPN are resolved by the VPN's DNS server.

## Local network

**Keep the local network reachable** lets printers, file servers (NAS), your router, and other
devices on private addresses (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, link-local,
multicast, and their IPv6 counterparts) stay reachable while connected. These addresses then always go directly, even if a whitelist
names a range inside them.

## Kill switch

The kill switch is set per profile.

- **On**: while connected, no program can send traffic directly past the client's rules. If the
  connection drops, the client reconnects on its own; during that time sites that the policy
  sends directly keep working, and everything that should go through the VPN is blocked until
  the VPN is back. Nothing that should be tunneled leaks.
- **Off**: if the connection drops, traffic goes directly through your own connection until the
  VPN is back.

Reconnecting starts at once after a drop, a network change (another Wi-Fi, cable plugged in),
or waking from sleep, then retries after 1, 2, 4 ... seconds, at most one minute apart. A
rejected login stops retrying and shows the error. **Stop reconnecting** ends the attempts.

If the service stops unexpectedly, Windows restarts it. With the kill switch on, the block stays
in place until the restarted service cleans up, so nothing leaks in between. To clean up by
hand, run `vpnsvc.exe --repair` as administrator.

## IPv6

If the VPN server gives no IPv6 address, the client blocks IPv6 traffic while connected, so
nothing leaves directly over IPv6.

## Settings

- **Start with Windows**: starts the app in the tray (notification area) when you sign in;
  click the tray icon to open the window. Off by default.
- **Connect the last used profile on start**: when the service starts (normally at boot), it
  connects the profile you connected last. Off by default.

## Logs

**Export logs…** saves the service logs to a text file for troubleshooting. Keys, passwords,
and share links are removed from them. The logs are kept in
`%ProgramData%\CustomVPNClient\logs` (readable by administrators only).
