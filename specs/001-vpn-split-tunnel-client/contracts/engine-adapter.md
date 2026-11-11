# Contract: Engine Adapter

Every protocol exit implements this Go interface in `internal/engine`. Nothing outside an adapter package may mention a protocol by name (Constitution II).

```go
type Adapter interface {
    // Prepare validates the profile, resolves binaries and server names; no other network side effects.
    Prepare(ctx context.Context, p profile.Profile, secrets Secrets) (Exit, error)
    // Start launches the engine and returns once the exit is usable or has failed; the returned
    // Exit is final (DNS pushed by an OpenVPN server is only known after connecting).
    Start(ctx context.Context) (Exit, error)
    Stop(ctx context.Context) error
    Events() <-chan Event   // StateChanged, Traffic, Error
}

// Exit tells the data plane how to reach the VPN.
type Exit struct {
    // Exactly one of the following is set.
    Outbound  json.RawMessage // native sing-box outbound (proxy protocols, after v1)
    Interface string          // OS adapter alias for a bind_interface direct outbound (OpenVPN, AmneziaWG)
    DNS       []netip.Addr    // resolver reachable only through this exit (FR-014)
    HasIPv6   bool            // drives FR-015
    ServerIPs []netip.Addr    // must always bypass the tunnel so the VPN can reach its server
}
```

## Behaviour rules

1. `Start` MUST fail with a typed error (`AUTH_FAILED`, `SERVER_UNREACHABLE`, `ENGINE_START_FAILED`) and leave no process, adapter, or filter behind.
2. `Stop` MUST be idempotent and MUST terminate child processes within 5 s, then force-kill.
3. `Events` MUST emit `StateChanged{Up}` only when the exit can carry traffic, and `StateChanged{Down, Reason}` on any unexpected drop. The session layer owns reconnect; adapters never retry on their own.
4. Adapters MUST NOT modify system routes, DNS, or firewall; only the platform layer does. For an `Interface` exit the platform layer adds a `0.0.0.0/0` (and `::/0` when `HasIPv6`) route with metric 9000 on that adapter, because Windows refuses `bind_interface` sockets on an adapter without a route (S-1, S-3), and removes it on disconnect and in recovery.
5. Secrets arrive as in-memory values and MUST NOT be written to logs or command lines (use config files with restrictive ACLs or stdin/management channels).
6. Sidecar binary hash MUST be verified against `engines/engines.lock` before launch.

## Implementations

| Package | Exit kind | Notes |
|---------|-----------|-------|
| `engine/singbox` | data plane | Hosts the data plane process in v1; the proxy protocols (VLESS, VMess, Trojan, Shadowsocks, kind `Outbound`) are deferred after v1 |
| `engine/awg` | `Interface` | amneziawg-windows tunnel service with `Table = off` (spike S-1) |
| `engine/openvpn` | `Interface` | `--route-nopull`, management interface on 127.0.0.1 for state and byte counts |

## Contract tests

`tests/contract/adapter_test.go` runs one suite against every adapter using a fake engine binary that can: start OK, fail auth, hang, exit unexpectedly, and ignore SIGTERM. Asserts rules 1-3 and that no process remains after `Stop`.
