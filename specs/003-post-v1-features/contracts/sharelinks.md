# Contract: proxy share links (feature 003, User Story 10)

`profile.Parse` accepts one `vless://`, `vmess://`, `trojan://`, `ss://` or `hysteria2://` (`hy2://`) link (surrounding
whitespace allowed, nothing else in the content). The parser is pure
(`internal/profile/sharelink.go`); golden cases live in `tests/testdata/sharelinks/`.
A profile of these protocols stores `ProxySettings` (no secrets) and one secret.

## Stored settings (`ProxySettings`)

| Field | Meaning | sing-box 1.14 outbound field |
|-------|---------|------------------------------|
| `server`, `port` | host name or IP from the link, 1-65535 | `server` (resolved IP, see below), `server_port` |
| `transport` | `""` (tcp), `ws`, `grpc`, `http` | `transport.type` |
| `path` | ws and http path, without `?ed=` | `transport.path` |
| `host` | ws Host header; http host list (comma separated in the link) | `transport.headers.Host` / `transport.host` |
| `earlyData` | ws `?ed=N` in the path | `transport.max_early_data`, `early_data_header_name: Sec-WebSocket-Protocol` |
| `serviceName` | grpc | `transport.service_name` |
| `security` | `""` (none), `tls`, `reality` | `tls.enabled`, `tls.reality.enabled` |
| `sni`, `alpn`, `fingerprint`, `insecure` | TLS details | `tls.server_name`, `tls.alpn`, `tls.utls.fingerprint`, `tls.insecure` |
| `realityPublicKey`, `realityShortId` | Reality | `tls.reality.public_key`, `tls.reality.short_id` |
| `flow` | VLESS: `""` or `xtls-rprx-vision` | `flow` |
| `cipher`, `alterId` | VMess `scy` (default `auto`), `aid` | `security`, `alter_id` |
| `method` | Shadowsocks method | `method` |
| `obfs` | Hysteria2: `""` or `salamander` | `obfs.type` (password from the secret `obfsPassword`) |

The adapter resolves `server` before connecting (IPv4 first), puts the IP in `server` and every
resolved address in `Exit.ServerIPs` (they bypass the tunnel). The name from the link stays the
TLS `server_name` (when `sni` is empty) and the ws/http Host (when `host` is empty).
Reality without `fp` uses `chrome` (sing-box needs uTLS for Reality). VLESS uses
`packet_encoding: xudp`. The exit resolver is 1.1.1.1 over TCP through the outbound.

## Secrets

`uuid` (VLESS, VMess; must be a UUID) and `password` (Trojan, Shadowsocks, Hysteria2), plus
`obfsPassword` for Hysteria2 with salamander obfuscation. They are stored in
the DPAPI secret store, never in settings, logs or errors. While connected they are also in the data plane's
`sing-box.json` in the service's work folder (SYSTEM and Administrators only), which is deleted
when sing-box stops.

The adapter has no process: traffic counters stay 0 (the GUI hides them for these protocols)
and a server that stops answering is not reported as a drop.

## Per scheme

- **VLESS** `vless://<uuid>@<host>:<port>?<query>#<name>`: `type` (`tcp`, `ws`, `grpc`, `http`,
  `h2`), `security` (`none`, `tls`, `reality`), `encryption` (`none` or absent), `flow`, `sni`,
  `alpn`, `fp`, `allowInsecure`/`insecure` (`1`/`true`), `pbk`, `sid`, `path`, `host`,
  `serviceName`, `headerType` (`none` or absent). `spx`, `mode` are ignored. Reality needs `pbk`.
- **VMess** `vmess://<base64 JSON>`: `ps` (name), `add`, `port`, `id`, `aid`, `scy`, `net`
  (`tcp`, `ws`, `grpc`, `h2`/`http`), `type` (`none` or absent), `host`, `path`, `tls` (`tls` or
  empty), `sni`, `alpn`, `fp`. `port` and `aid` may be numbers or strings.
- **Trojan** `trojan://<password>@<host>:<port>?<query>#<name>`: as VLESS without `flow` and
  `encryption`; `security` defaults to `tls`.
- **Shadowsocks** SIP002 `ss://<base64url(method:password)>@<host>:<port>/?<query>#<name>` or
  `ss://<method>:<password>@...` (percent-encoded), and the legacy
  `ss://<base64(method:password@host:port)>#<name>`. Methods: `2022-blake3-aes-128-gcm`,
  `2022-blake3-aes-256-gcm`, `2022-blake3-chacha20-poly1305` (password: base64 keys of 16, 32
  and 32 bytes, `:`-separated for multi-user), `aes-128-gcm`, `aes-192-gcm`, `aes-256-gcm`,
  `chacha20-ietf-poly1305`, `xchacha20-ietf-poly1305`.
- **Hysteria2** (added 2026-12-07, T145) `hysteria2://<auth>@<host>[:<port>]/?<query>#<name>` or
  `hy2://...`: the auth (`user:pass` kept whole) is the password; the port defaults to 443;
  `sni`, `insecure` (`1`/`true`), `alpn`, `obfs` (`salamander` or absent) with `obfs-password`.
  TLS is always on (`security: tls` in the settings, no uTLS). The outbound is sing-box
  `hysteria2` without bandwidth settings (BBR congestion control).

The name is the URL fragment (VMess: `ps`), percent-decoded and cut to 64 characters; without one,
the import file name, else the protocol name.

## Rejected (with the reason, nothing stored)

- Transports `xhttp`/`splithttp`, `kcp`, `quic`, `httpupgrade` and any other: "transport X is not
  supported".
- `ssr://`, `hysteria://` (v1), `tuic://`: "protocol not supported in this version".
- Hysteria2 port hopping (a port list or range in the address, or `mport`), `obfs` other than
  `salamander`, salamander without `obfs-password`, and `pinSHA256` (sing-box pins the public
  key, not the certificate hash the link carries).
- A `flow` other than `xtls-rprx-vision`, a `security` other than the three above, a tcp
  `headerType` other than `none`, VLESS `encryption` other than `none`.
- Shadowsocks plugins, stream ciphers and `none`; a 2022 key of the wrong length.
- A missing or malformed host, port, UUID or password; more than one link in the content.
