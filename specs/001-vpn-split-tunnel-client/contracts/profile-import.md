# Contract: Profile Import

`profile.import` receives raw `content` (file text or a pasted share link). The importer detects the format, validates, splits secrets from settings, and returns a Profile or a specific error. Nothing is stored on error (FR-002).

## Accepted formats

| Protocol | Input | Required content |
|----------|-------|------------------|
| AmneziaWG | `.conf` (WireGuard INI with obfuscation keys) | `[Interface]` PrivateKey, Address; `[Peer]` PublicKey, Endpoint; obfuscation keys (Jc, Jmin, Jmax, S1-S4, H1-H4, I1-I5 as the server version requires) |
| OpenVPN | `.ovpn` with inline `<ca>`, `<cert>`, `<key>`, `<tls-auth>`/`<tls-crypt>` or username/password | `remote`, `ca`; auth method |
| VLESS | `vless://uuid@host:port?params#name` | uuid, host, port; transport and security params (TLS, Reality, ws, grpc) |
| VMess | `vmess://base64(json)` | id, address, port |
| Trojan | `trojan://password@host:port?params#name` | password, host, port |
| Shadowsocks | `ss://base64(method:password)@host:port#name` and SIP002 form | method, password, host, port |

## Validation rules

- Reject unknown protocol, malformed encoding, missing required fields, ports outside 1-65535, unsupported cipher/transport.
- OpenVPN: reject directives that run commands or scripts (`up`, `down`, `route-up`, `tls-verify`, `auth-user-pass-verify`, `script-security >= 2`, `plugin`, `setenv` of those) and directives that change system routing (`redirect-gateway` is filtered at launch, see [engine-adapter.md](engine-adapter.md)). Rationale: the privileged service must not run attacker-supplied commands (Constitution V).
- AmneziaWG: obfuscation values are range-checked (Jc 1-128, 0 <= Jmin < Jmax < 1280 per Amnezia docs); a plain WireGuard config without obfuscation is accepted but flagged "no obfuscation".
- Names: from the fragment/`name` field or file name; made unique with a numeric suffix on collision.
- Secrets (private keys, passwords, UUIDs/tokens) go to the encrypted store and are replaced by `secretRef`; the returned Profile contains none.
- Size limit 1 MiB per import.

## Error messages

Specific and actionable, for example `line 12: unsupported directive "up" (scripts are not allowed)`, `vless: missing uuid`, `amneziawg: Jmin must be smaller than Jmax`.

## Tests (written first)

Golden-file tests in `internal/profile/*_test.go` over `tests/testdata/profiles/{valid,invalid}/`: one valid sample per protocol and transport variant, and at least five invalid samples per protocol including the script-injection cases above.
