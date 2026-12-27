# Splitway user guide

[Русская версия](user-guide.ru.md)

Splitway connects Windows 11 to your AmneziaWG, WireGuard or OpenVPN server, or to a
VLESS, VMess, Trojan, Shadowsocks or Hysteria2 proxy, and decides, per site, address, or
application, which traffic goes through the VPN and which goes directly through your own
internet connection (split tunneling).

The client has two parts: a background service that does the networking (installed once, with
administrator rights) and the window you work in. If the service is stopped, the window says
so, offers **Start service**, and hides **Connect**.

## Install and remove

Download the Windows installer only from [SplitWay releases](https://github.com/SlamperBOOM/SplitWay/releases).
The installer is unsigned, so Windows may show **Unknown publisher**. For in-app
updates, SplitWay verifies the Ed25519 signature on the update manifest, then
checks the installer's version, size and SHA-256.

Run `SplitwaySetup.exe` or the identical versioned EXE and approve the Windows prompt.
It installs the service and the window with everything they need for both protocols,
and adds Splitway to the Start menu. Leave **Create a desktop shortcut** selected
to also add it to the desktop. No separate
OpenVPN or AmneziaWG program is installed: the client carries its own copies, plus the OpenVPN
network driver (ovpn-dco). No network adapter is added: see
[Network adapters](#network-adapters). An OpenVPN or AmneziaWG program you installed yourself is
left alone and not used.

To update, run the new `SplitwaySetup.exe` over the installed one. Setup closes the
window and the tray icon if they are running (the VPN service is stopped and started again);
press **Launch** at the end to open the window again.

To remove it, use **Settings → Apps → Splitway**. This removes the client and the
ovpn-dco driver, unless another OpenVPN on the computer uses that driver. Your profiles,
keys, rules, settings and logs stay in `%ProgramData%\Splitway` unless you tick **Also
delete my profiles, keys, rules, settings and logs** before pressing **Uninstall**.

Splitway was called CustomVPNClient up to version 0.3.4. Remove CustomVPNClient in **Settings →
Apps** before installing Splitway: setup refuses while it is installed. Profiles are not carried
over by themselves (they stay in `%ProgramData%\CustomVPNClient` unless you delete them at
uninstall). To keep them, save a backup in CustomVPNClient first (**Settings → Backup**) and
restore it in Splitway: its `.cvpnbackup` files open as they are.

Licences of the included components, and where to get the source of the GPL ones, are in the
`licenses` folder of the install folder (`README.txt`, `SOURCE-OFFER.txt`).

### Network adapters

- `Splitway-Rules` is the split-tunneling adapter used during a VPN session.
- `Splitway-AmneziaWG` is the adapter used while an AmneziaWG profile is connected.
- The installer creates `Splitway-OpenVPN`. Splitway reuses it across connections and clears
  the tunnel settings at disconnect. The adapter stays in Network Connections until uninstall.

The ovpn-dco driver that OpenVPN needs stays installed and is removed with the program. If it was
removed by hand, connecting an OpenVPN profile says the driver is missing: repair the installation
in **Settings → Apps → Splitway**. VLESS, VMess, Trojan, Shadowsocks and Hysteria2 need
nothing installed.

## Profiles

- **Import**: paste the configuration text or choose the file. Supported: AmneziaWG and
  WireGuard `.conf` files, Amnezia `vpn://` exports, and OpenVPN `.ovpn` files (including
  inline certificates and `auth-user-pass` credentials).
- **Proxy links**: paste one `vless://`, `vmess://`, `trojan://`, `ss://` or `hysteria2://`
  (`hy2://`) link. Supported: VLESS (tcp, ws, grpc, http/2; TLS or Reality), VMess, Trojan,
  Shadowsocks with AEAD or 2022 methods, and Hysteria2 (optionally with salamander obfuscation).
  XHTTP, KCP and QUIC transports, Shadowsocks plugins, Hysteria2 port hopping and certificate
  pinning, `ssr://`, `hysteria://` (v1) and `tuic://` are refused with the reason. These
  profiles run inside the routing engine, so split tunneling and the kill switch work as for the
  other protocols; the status shows no traffic counters for them.
- **Clipboard**: when the window comes to the front and the clipboard holds a `vpn://` link or a
  config, a banner offers to import it. Nothing is sent before you press **Import**; **Dismiss**
  hides the offer for that clipboard content until the app restarts. **From clipboard**, or
  Ctrl+V on Profiles outside a text field, imports an external profile. SplitWay ignores its
  own marked copies.
- Windows encrypts stored keys and passwords with DPAPI. The profile list hides them.
- You can rename and delete a profile, and switch its kill switch on or off.
- **Latency**: **Check latency** measures every profile and shows the result next to the
  protocol. A VLESS, VMess, Trojan, Shadowsocks or Hysteria2 profile, and the connected profile,
  get a real request through them (to `www.gstatic.com/generate_204`, the handshake included), so the
  number is the delay a connection actually has. An AmneziaWG or OpenVPN profile that is not
  connected can only be pinged: it shows "ping N ms" (three pings, the median). Nothing is sent
  until you press the button.
- **Backup profile**: a profile can name another profile as its backup. When the profile fails to
  reconnect three times in a row, the backup is connected instead and a notification says so. The
  kill switch stays on during the switch.

### Subscriptions

Under **Subscriptions** on Profiles, paste the `https://` link your provider gave you (a Happ
`happ://add/…` link works too; encrypted `happ://crypt…` links do not). The app fetches it,
creates one profile per link, and shows the title, the traffic used, the expiry date and the last
refresh. Links it cannot run are listed with the reason. The subscription is refreshed on the
provider's schedule (24 hours unless the provider says otherwise; after a failure, an hour later)
and with **Refresh**. A refresh keeps each profile's name, policy and kill switch; profiles whose
links are gone are removed, the connected one only after you disconnect. **Delete** removes the
subscription and, if you leave the box ticked, its profiles. Windows encrypts the stored link.

### Transfer access

On **Profiles**, open the menu for the item you want to share.

- **Copy subscription link** copies the original HTTPS address with all its parameters.
  Anyone with it can access the entire subscription.
- **Copy configuration** on a profile in that subscription copies a single importable link
  without the subscription address, other profiles or local rules. The provider may use
  the same keys or passwords on several servers.
- **Show QR code** grants the same access to anyone who scans it. Keep the screen private.
  Press Esc to close the code or wait 60 seconds. If the code is too large, use the copy
  command separately.

Check the name and scope, confirm in SplitWay and approve the helper in Windows (UAC).
Canceling in SplitWay skips UAC. Canceling either prompt or showing a QR code leaves
the clipboard unchanged.

After copying, paste the link in the destination app. Windows excludes this copy from
clipboard history and cloud sync. Any app with access to the current clipboard can still
read and save the link. Overwrite it with harmless text when done. The exclusion applies
only to the copy made by SplitWay.

## Connecting

Choose a profile and press **Connect**. The status shows the state (Connecting, Connected,
Reconnecting), the active profile, and live traffic. An error stays on screen until you
dismiss it.

## Tray icon and notifications

Closing the window keeps the app in the tray (notification area). The tray icon shows the
state: green when connected, yellow while connecting or reconnecting, red when the connection
failed or the kill switch is blocking traffic, grey when disconnected, and a separate look when
the service is not running. Hover it for the state and profile; click it to open the window.

Right-click it for the menu:

- **Connect <profile>** (when disconnected) connects the profile you used last.
- **Disconnect**, and **Cancel reconnect** while it is reconnecting.
- **Profiles** connects another profile; the one in use is ticked.
- **Start service** appears when the service is not running.
- **Open** and **Quit**. Quit disconnects and stops the VPN service, unless **Keep VPN running
  after Quit** is on in Settings: then only the window and the tray icon close and the service
  keeps the connection.

The app shows a Windows notification when the connection drops (and says whether the kill
switch now blocks traffic), when it comes back, and when a connect fails. Connecting and
disconnecting yourself, and each new reconnect attempt, stay quiet. Turn them off with
**Settings → Notifications**. This switch also controls failover and release notifications.

To check delivery, enable notifications and click **Send notification**. If Windows accepts the
message but no banner appears, press **Win + N** to open Notification Center. In Windows
**System → Notifications**, check the main switch, banners for SplitWay and Do not disturb.

## Updates

The two automatic GitHub checks in **Settings → Updates** are independent and off by default.
**Check for updates** shows the result below the button and includes skipped stable releases.
The automatic check runs at most once every 24 hours. **Later** hides the banner until the
next successful check. **Skip this version** remembers your choice across restarts. Clicking
the Windows notification opens the release dialog. **Open on GitHub** opens the release page
in your browser. You choose when to run the installer.

Open **Rules → Preset catalog** and select **Check for preset updates** to check all
local presets on GitHub. You can do this even when automatic checks are off. Checking
leaves the setting, saved versions and policies unchanged.

**Update preset** saves the selected version locally. Review the changes for each
connected policy and choose **Update policies** to apply them together. Cancel keeps
the current rules. When there are unapplied changes, **Pending policy changes** shows
the saved version. **Update policies…** reopens the preview without a network request.

A retired preset stays in the catalog. In a policy, a short note links back to the catalog.
Its rules remain active after a restart. Each policy remembers its expanded groups during
the session.
**Disconnect** affects only the selected policy.

## Split tunneling

A policy is a type plus one list of rules. A profile uses one policy, or none:

| Profile's policy | Effect |
|------------------|--------|
| None | Everything goes through the VPN. New and imported profiles, and profiles from a subscription, start without a policy. |
| Blacklist | Everything goes through the VPN except the targets in the list, which go directly. |
| Whitelist | Only the targets in the list go through the VPN; everything else goes directly. |

Several profiles can use the same policy: a rule you add applies to all of them. Changing a
policy's type keeps its rules and changes what they mean. A policy that a profile uses cannot be
deleted; the message names the profiles. Deleting a policy deletes its rules.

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

You can paste a path copied with Explorer's "Copy as path": the quotes around it are removed.

In a blacklist, programs covered by an application rule use IPv4 only while the VPN server
gives an IPv6 address. Windows looks up names for every program through the VPN, so such a
program would otherwise try IPv6 on a network that may have none and hang; the client refuses
that IPv6 at once and the program falls back to IPv4.

Traffic that a program hands to a Windows service is not matched by the program's rule: the
Microsoft Store, Windows Update and background downloads (BITS) run inside `svchost.exe`. Use
domain or address rules for them.

When several rules match, the most specific one decides: application, then IP address, then
domain, then wildcard domain (the longer one wins), then address range (the narrower one
wins).

### Applying changes

A rule change applies within seconds without reconnecting. It affects new connections only:
connections that are already open keep their route until they close. A change of a policy's
type, of the profile's policy, or of the kill switch reconnects the session.

### Import and export

- In the rule list's **File** menu, **Paste domains…** appends domains from pasted text. Separate
  hostnames or wildcard hostnames with commas or line breaks.
- **Import…** adds rules from a text file. **Replace from file…** replaces the list after
  confirmation. A text file can mix comma-separated domain rows and single-rule rows.
  SplitWay reports invalid entries by line and by position within a comma-separated row.
- **Export…** saves the rule list as text.

Use **Export policy…** to share the selected policy as a `.splitway-policy` file. The file
includes the policy name, type, network rules and applied preset rules. If the policy has
application rules, SplitWay shows how many it will omit before saving. Choose **Import
policy…** to create a new policy from that file, then assign it to a profile from the
Profiles tab.

### Ready-made lists

**Presets…** offers lists that come with the client:

- **Russian sites directly** (`ru-direct`, for the blacklist): banks, government services,
  shops, mail, maps and media that refuse foreign addresses, plus the `.ru`, `.su` and `.рф`
  zones. Hand-picked.
- **Russian IP ranges directly** (`ru-ip`, for the blacklist): the IPv4 ranges registered to Russia,
  built from the RIPE NCC delegation statistics. About 8,700 ranges; a range can also hold
  foreign services.
- **Services blocked in Russia** (`blocked-in-ru`, for the whitelist): services blocked or slowed
  in Russia, with their CDN domains. Hand-picked.

Each list shows its version (a date), its rule count, and the mode it is made for. In a list of
the other mode it works backwards, and the picker warns about it.

- **Add to list** adds the preset's rules to the shown list. Your own rules stay, and a rule you
  already have stays yours. Applying the preset again replaces its rules with the current
  version.
- The preset's rules show as one line, "N rules from the preset …", folded. **Show** lists
  them with a *preset* badge. **Remove preset** removes only its rules.
- A list holds up to 5,000 rules of your own and up to 20,000 rules with presets.
- **Export** writes preset rules like your own rules. Imported back, they count as your own.
- The limits of domain rules below apply to presets too: an address shared with a listed site
  follows the list.

### Check where a site goes

The field under the plan on **Status** shows, for a site, IP address or program, whether it
goes through the VPN or directly, and which rule decides. Paste a whole link if you like
(`https://www.example.com/page?x=1`): the client checks its host. **Choose app…** picks a
program.

## Limits of domain rules

- **Domain rules work by addresses.** The client resolves the domain and routes its addresses
  (and the name, when it can see it in the connection). Other sites that share an address with
  it, for example sites behind the same CDN, follow the same rule. The check on Status warns
  when it finds a shared address.
- **Wildcard domains** are learned from DNS answers: a subdomain is matched once something on
  the computer looks it up.
- **Not covered**: programs that use their own encrypted DNS (DNS over HTTPS inside a browser,
  for example) or connect to hard-coded IP addresses. Their traffic is not seen as that domain.
  Use an IP address, range, or application rule for them.
- Names that go directly are resolved by your own network's DNS server; names that go through
  the VPN are resolved by the VPN's DNS server.

## Local network

Printers, file servers (NAS), your router, and other devices on private addresses
(`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, link-local, multicast, and their IPv6
counterparts) are always reachable directly, on every profile, with or without a policy and with
the kill switch on. There is no setting for it. Exceptions, which go through the VPN:

- the VPN's own subnet and its DNS server, when they use a private address;
- a private range or address that a whitelist names.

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
hand, run `splitway-svc.exe --repair` as administrator.

## IPv6

If the VPN server gives no IPv6 address, the client blocks IPv6 traffic while connected, so
nothing leaves directly over IPv6. If it gives one, IPv6 goes through the VPN like IPv4, except
for programs bypassed by an application rule (see Rule kinds).

## Settings

- **Start with Windows**: starts the app in the tray (notification area) when you sign in;
  click the tray icon to open the window. Off by default.
- **Connect the last used profile on start**: when the service starts, it connects the profile
  you connected last. Off by default.
- **Keep VPN running after Quit**: Quit closes only the app; the VPN service keeps the connection
  and starts with Windows (before anyone signs in). Off by default: Quit disconnects and stops the
  service, and opening the app starts it again.
- **Notifications**. See [Tray icon and notifications](#tray-icon-and-notifications). On
  by default.
- **Language**: English or Russian; by default the Windows display language. The window, the tray
  menu and notifications switch at once. Names, codes and paths stay as they are; a service error
  with a code the app does not know is shown in English.
- **Backup**. The profiles and keys belong to this computer. The service only allows export
  from an elevated Windows administrator session. A standard account or an administrator
  running without elevation receives an access error and no file. **Save…** writes profiles with their keys, policies, rule lists and settings to one
  `.splitway-backup` file encrypted with a password of at least 10 characters; keep the password, it
  cannot be recovered. **Restore** reads such a file: **Merge** adds it next to what you have
  (clashing names get " (2)"), **Replace** disconnects and removes everything first. Subscriptions
  are not in a backup; their profiles come back as ordinary ones.

## Logs

**Export logs…** saves the service logs to a text file for troubleshooting. Keys, passwords,
and share links are removed from them. The logs are kept in
`%ProgramData%\Splitway\logs` (readable by administrators only).
