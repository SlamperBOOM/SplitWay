# Contract: engines.lock (version 2)

`engines/engines.lock` pins every engine file the client ships. It is read strictly (unknown fields fail) by `tools/fetchengines` at build time and by the service before each use (`Lock.VerifyBinary`). Extends the 001 format; existing fields keep their meaning.

```json
{
  "engines": [
    {
      "name": "openvpn",
      "version": "2.7.9-I001",
      "url": "https://swupdate.openvpn.org/community/releases/OpenVPN-2.7.9-I001-amd64.msi",
      "sha256": "<hash of the MSI>",
      "extract": "msi",
      "license": "GPL-2.0; separate process only",
      "binaries": {
        "openvpn.exe": "<sha256>",
        "libcrypto-3-x64.dll": "<sha256>",
        "libssl-3-x64.dll": "<sha256>",
        "libpkcs11-helper-1.dll": "<sha256>",
        "vcruntime140.dll": "<sha256>",
        "tapctl.exe": "<sha256>"
      },
      "source": [
        { "url": "https://swupdate.openvpn.org/community/releases/openvpn-2.7.9.tar.gz", "sha256": "<sha256>" },
        { "url": "https://github.com/OpenVPN/openvpn-build/archive/refs/tags/<tag>.tar.gz", "sha256": "<sha256>" }
      ]
    },
    {
      "name": "ovpn-dco",
      "version": "2.8.15",
      "url": "https://github.com/OpenVPN/ovpn-dco-win/releases/download/2.8.15/ovpn-dco-win-2.8.15-amd64.zip",
      "sha256": "<sha256>",
      "extract": "zip",
      "license": "MIT",
      "binaries": { "win11/ovpn-dco.inf": "<sha256>", "win11/ovpn-dco.sys": "<sha256>", "win11/ovpn-dco.cat": "<sha256>" }
    },
    {
      "name": "wintun",
      "version": "0.14.1",
      "url": "https://www.wintun.net/builds/wintun-0.14.1.zip",
      "sha256": "<sha256>",
      "extract": "zip",
      "license": "Wintun prebuilt binaries licence",
      "binaries": { "wintun/bin/amd64/wintun.dll": "<sha256>" }
    }
  ]
}
```

## Fields

| Field | Required | Meaning |
|-------|----------|---------|
| `name`, `version`, `url`, `sha256`, `license`, `note`, `provisional` | as 001 | unchanged |
| `extract` | yes when `binaries` is set | `zip`: read members from the archive; `msi`: administrative extract (`msiexec /a <msi> /qn TARGETDIR=<temp>`), then pick members by base name anywhere in the extract |
| `binaries` | yes for shipped engines | key = path inside the archive (`zip`) or base name (`msi`); value = SHA-256 of that file. The installed file name is the key's base name |
| `source` | yes for GPL components | upstream source archives matching the shipped binaries, with hashes; printed into the written offer (research R6), never downloaded by the client |

## Rules

1. `fetchengines` fails on any hash mismatch, on a missing member, and on an entry with `binaries` but no `extract`.
2. The installer takes only files listed in `binaries`, from `engines/bin/<name>/` after a successful fetch.
3. The service verifies the hash of every file it runs or loads (`openvpn.exe` and its DLLs, `tapctl.exe`, `wintun.dll`, the driver `.inf` before `pnputil`) against this lock immediately before use, by base name within that engine's entry; a mismatch is `ENGINE_START_FAILED` naming the file (FR-004).
4. The `sing-box` entry is unchanged (its `extract` becomes `zip`). The `amneziawg` entry is removed: the AmneziaWG core is a Go module pinned by `go.sum`.
