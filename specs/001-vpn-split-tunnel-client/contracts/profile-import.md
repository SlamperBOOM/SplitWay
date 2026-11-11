# Contract: Profile Import

`profile.import` receives raw `content` (file text or a pasted share link). The importer detects the format, validates, splits secrets from settings, and returns a Profile or a specific error. Nothing is stored on error (FR-002).

## Accepted formats

v1 accepts AmneziaWG and OpenVPN only. The VLESS, VMess, Trojan, and Shadowsocks rows below are specified for a later version; in v1 they MUST be rejected with `protocol not supported in this version`.

| Protocol | Input | Required content |
|----------|-------|------------------|
| AmneziaWG | `.conf` (WireGuard INI with obfuscation keys) | `[Interface]` PrivateKey, Address; `[Peer]` PublicKey, Endpoint; obfuscation keys (Jc, Jmin, Jmax, S1-S4, H1-H4, I1-I5 as the server version requires); 3.1 keys `HeaderProtectionKey` (secret), `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts` (number or range `a-b`), `RandomTrailers`, `DisableCookies` (`on`/`off`); `PersistentKeepalive` may be a range |
| AmneziaWG (Amnezia app export) | `vpn://` + base64url of Qt qCompress (4-byte big-endian length + zlib) JSON | container `amnezia-awg` or `amnezia-awg2`; the embedded `awg.last_config.config` text is parsed as the `.conf` above after `$PRIMARY_DNS`/`$SECONDARY_DNS` are replaced by `dns1`/`dns2`; name from `description`. Other containers are rejected with `container "X" is not supported in this version`. Decompressed size counts against the 1 MiB limit |
| OpenVPN | `.ovpn` with inline `<ca>`, `<cert>`, `<key>`, `<tls-auth>`/`<tls-crypt>` or username/password | `remote`, `ca`; auth method |
| VLESS | `vless://uuid@host:port?params#name` | uuid, host, port; transport and security params (TLS, Reality, ws, grpc) |
| VMess | `vmess://base64(json)` | id, address, port |
| Trojan | `trojan://password@host:port?params#name` | password, host, port |
| Shadowsocks | `ss://base64(method:password)@host:port#name` and SIP002 form | method, password, host, port |

## Validation rules

- Reject unknown protocol, malformed encoding, missing required fields, ports outside 1-65535, unsupported cipher/transport.
- OpenVPN uses an **allow-list**: any directive not listed is rejected with `line N: unsupported directive "X"`. Rationale: the service runs as SYSTEM, and directives that run commands, write files (`log`, `log-append`, `writepid`, `status`), read files by path, include files (`config`), or pick devices must never reach `openvpn.exe` (Constitution V). A deny-list is not acceptable because any directive it misses becomes a privilege-escalation path.
  - Allowed (passed through): `client`, `dev tun`, `proto`, `remote`, `remote-random`, `resolv-retry`, `nobind`, `persist-key`, `persist-tun`, `remote-cert-tls`, `verify-x509-name`, `cipher`, `data-ciphers`, `data-ciphers-fallback`, `auth`, `tls-version-min`, `tls-cipher`, `tls-ciphersuites`, `key-direction`, `compress` (no args or `lz4`/`lz4-v2`), `reneg-sec`, `ping`, `ping-restart`, `keepalive`, `connect-retry`, `connect-timeout`, `tun-mtu`, `mssfix`, `fragment`, `sndbuf`, `rcvbuf`, `auth-nocache`, `auth-user-pass` (no file argument; credentials come from the secret store), `http-proxy` and `socks-proxy` (host and port only), `verb`, `mute`, `explicit-exit-notify` (optional count 1-5), `tls-client`, `ncp-ciphers` (deprecated; rewritten to `data-ciphers` when that is absent). The last three were added 2026-11-08 after a real OpenVPN Access Server profile.
  - Allowed only as inline blocks: `<ca>`, `<cert>`, `<key>`, `<tls-auth>`, `<tls-crypt>`, `<tls-crypt-v2>`. The same directives with a file path are rejected with `file references are not allowed; embed the content inline`.
  - `<auth-user-pass>` inline block (two lines: username, password; OpenVPN 2.6+ syntax) carries the credentials for `auth-user-pass`; both go to the secret store. `auth-user-pass` without this block is rejected, because `profile.import` has no other channel for credentials in v1. (Added 2026-11-08 during T037.)
  - Unknown inline blocks (for example `<connection>`) are rejected with `unsupported inline block <name>`.
  - Accepted but ignored (never passed on; the client controls them): `redirect-gateway`, `route`, `route-ipv6`, `route-gateway`, `dhcp-option`, `block-outside-dns`, `pull`, `pull-filter`, `topology`, `ifconfig`, `setenv`, `ignore-unknown-option` (both only affect scripts or unknown options, which never reach the engine).
  - Adding a directive to the allow-list needs a contract change and a test.
- AmneziaWG: obfuscation values are range-checked (Jc 1-128, 0 <= Jmin < Jmax < 1280 per Amnezia docs); a plain WireGuard config without obfuscation is accepted but flagged "no obfuscation".
- Names: from the fragment/`name` field or file name; made unique with a numeric suffix on collision.
- Secrets (private keys, passwords, UUIDs/tokens) go to the encrypted store and are replaced by `secretRef`; the returned Profile contains none.
- Size limit 1 MiB per import.

## Error messages

Specific and actionable, for example `line 12: unsupported directive "up" (scripts are not allowed)`, `vless: missing uuid`, `amneziawg: Jmin must be smaller than Jmax`.

## Tests (written first)

Golden-file tests in `internal/profile/*_test.go` over `tests/testdata/profiles/{valid,invalid}/`: one valid sample per protocol and transport variant, and at least five invalid samples per protocol including the script-injection cases above.
