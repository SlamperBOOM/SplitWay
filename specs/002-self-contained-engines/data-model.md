# Data Model: Self-Contained Engines

No user data format changes: profiles, secrets, rule lists, policies and settings are read exactly as in feature 001 (spec Assumptions). The entities below are build and install metadata.

## Engine lock entry

Schema in [contracts/engines-lock.md](contracts/engines-lock.md).

| Field | Type | Validation |
|-------|------|------------|
| name | string | unique in the lock |
| version | string | non-empty |
| url, sha256 | string | sha256 is 64 hex chars; required before any download |
| extract | `zip` \| `msi` | required when `binaries` is set |
| binaries | map path → sha256 | base names unique within the entry |
| source | list of {url, sha256} | required when `license` names GPL |
| license, note, provisional | as 001 | |

Entries in this feature: `sing-box` (unchanged), `openvpn` (six files from the MSI), `ovpn-dco` (driver files), `wintun` (one DLL). `amneziawg` is removed.

## AmneziaWG UAPI configuration (in memory only)

Built by `awg.BuildUAPI(AWGSettings, Secrets)` from the stored profile. Never written to disk or logs.

| Source (profile INI key) | UAPI key | Conversion |
|--------------------------|----------|------------|
| PrivateKey (secret) | `private_key` | base64 → hex |
| Jc, Jmin, Jmax, S1-S4 | `jc`, `jmin`, `jmax`, `s1`-`s4` | as written |
| H1-H4 | `h1`-`h4` | as written (number or range `a-b`) |
| I1-I5 | `i1`-`i5` | as written |
| HeaderProtectionKey (secret) | `header_protection_key` | base64 → hex |
| RekeyAfterTime, RekeyTimeout, RejectAfterTime, KeepaliveTimeout, MaxHandshakeAttempts | `rekey_after_time`, `rekey_timeout`, `reject_after_time`, `keepalive_timeout`, `max_handshake_attempts` | as written (range allowed) |
| RandomTrailers, DisableCookies (`on`) | `random_trailers`, `disable_cookies` | `on` → `true` |
| [Peer] PublicKey | `public_key` | base64 → hex |
| [Peer] PresharedKey (secret) | `preshared_key` | base64 → hex |
| [Peer] Endpoint | `endpoint` | resolved server IP from Prepare + port |
| [Peer] PersistentKeepalive | `persistent_keepalive_interval` | as written (range allowed) |
| (fixed) | `replace_peers=true`, `replace_allowed_ips=true`, `allowed_ip=0.0.0.0/0` (+ `::/0` with an IPv6 address) | |
| Address | not UAPI | set on `cvpn-awg` through `winipcfg` |
| MTU | not UAPI | `tun.CreateTUN` mtu (0 → 1420) |
| DNS | not UAPI | returned in `Exit.DNS` (unchanged) |

Validation: the stored profile is re-validated with `profile.Parse` first (as `BuildConf` did); unknown keys cannot reach UAPI. Key order follows the 001 `keyOrder`. Golden tests cover a real-shaped 3.1 profile (documentation addresses, generated keys), a plain WireGuard profile, and the IPv6 case.

## Driver record

Registry `HKLM\SOFTWARE\CustomVPNClient`:

| Value | Type | Meaning |
|-------|------|---------|
| DcoDriver | REG_SZ | published driver package name (`oemNN.inf`) from `pnputil /add-driver` |
| DcoDriverShared | REG_DWORD | 1 when the package was already in the store at install time |

Uninstall decision (pure, test-first): delete the package only if `DcoDriverShared` is unset, no other `ovpn-dco` device exists, and `HKLM\SOFTWARE\OpenVPN` is absent.

## Adapters

| Name | Created by | Lifetime | Removed by |
|------|------------|----------|------------|
| `cvpn-awg` | service (`tun.CreateTUN`) per connect | until disconnect or service exit | `Stop`; Wintun on process exit |
| `cvpn-ovpn` | `vpnsvc install`, recreated by the OpenVPN adapter before start if missing | persistent | `vpnsvc uninstall` |
| `OpenVPN Data Channel Offload` | official OpenVPN (0.1.x era) | not ours | never; only the client's metric-9000 route on it is removed once |
