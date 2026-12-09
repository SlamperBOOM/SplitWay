# Test lab (task T007a)

Quickstart runs (T053, T072, T079, T089, T101, T106) and the leak suite (`tests/leak`)
change routes and firewall filters, so run them only in this lab. Keep secrets outside the
repository. The original spike scripts (T008–T011) are available in Git history.

## What is needed

| Item | Purpose | Who provides |
|------|---------|--------------|
| Windows 11 x64 VM with a clean snapshot | Runs the service, engines, and leak tests as administrator; revert after each run | User |
| Probe server reachable directly and through the VPN | Returns the caller's source IP over HTTP, so tests can tell tunneled from bypassed traffic. Two addresses or names, so one can be bypassed and one tunneled | User (or two public "what is my IP" services, quickstart.md) |
| AmneziaWG 3.1 server + client `.conf` | US1 | User (existing server) |
| OpenVPN server + client `.ovpn` with inline certificates | US1 | User (existing server) |

## Layout outside the repository

```text
CustomVPNClient-lab\        (sibling of the repo, or any path outside it; ignored by git)
├── awg31.conf              AmneziaWG 3.1 client config
├── openvpn.ovpn            OpenVPN client config, certificates inline
└── probe.txt               probe URLs, one per line (direct-only, tunnel-only)
```

## VM preparation

1. Install Windows 11 x64, apply updates, take snapshot `clean`.
2. Install Go 1.26+, Git, and Node.js; clone the repository; run `go run ./tools/fetchengines`.
3. Copy `CustomVPNClient-lab\` into the VM (shared folder or manual copy).
4. Take snapshot `ready`. Revert to `ready` before every lab run.
