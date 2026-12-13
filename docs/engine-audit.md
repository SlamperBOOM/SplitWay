# Windows engine review, 13 December 2026

**Decision.** Keep the four existing pins in this change. Review sing-box first before release.
Its executable embeds its own Go runtime. The application compiler update leaves that runtime unchanged.
The next OpenVPN bundle should be evaluated with its complete set of DLLs.
No engine was installed, launched or replaced during this review.

## What was measured

The local Windows checkout at base `5a9607e` contained all four release downloads and all
12 extracted files listed in [engines.lock](../engines/engines.lock). All 16 SHA-256 values
matched the lock. The table shows freshly computed digests. The version column comes from
Windows product resources where present. A dash means no product version was read.
The [MSI manifest](../installer/Splitway.wxs) determines what is packaged. The downloaded
archives, source archives and an unrelated cached AmneziaWG MSI are outside the installed
engine file set. AmneziaWG runs in the service and its Go dependencies belong to the
application scan.

| Pin | Local file under `engines/bin/<name>/` | Product version | Measured SHA-256 |
| --- | --- | --- | --- |
| sing-box 1.14.4 | `sing-box-1.14.4-windows-amd64.zip` | — | `99185d75d314a07dbba4a130c8ad986cbeb629a07927975636b341ca61f991df` |
| sing-box 1.14.4 | `sing-box.exe` | 1.14.4 (Go metadata) | `8f30682ee198855440d2a7fe070d5d3653793b2d01bb8c85eea88f93bbe7c8b9` |
| sing-box 1.14.4 | `libcronet.dll` | — | `3217c6260fbca5f16072e0b79735742f40109a63bb0ff88fd6b96dd6b54a2928` |
| openvpn 2.7.9-I001 | `OpenVPN-2.7.9-I001-amd64.msi` | — | `47abc38a15c217b848fe099332a8523500fcbf2ebf8a1eaa7d5648c6e75079aa` |
| openvpn 2.7.9-I001 | `openvpn.exe` | 2.7.9.0 | `0b9b5ad60279b912ae826da5e13a57750fdc918d9ec28b73f031aaffef8dd485` |
| openvpn 2.7.9-I001 | `libcrypto-3-x64.dll` | 3.6.5 | `53d5c80a68d4c57e0a7d2673a3193cb18c480c1a7c01804cc8a84b63a32ad699` |
| openvpn 2.7.9-I001 | `libssl-3-x64.dll` | 3.6.5 | `3c8902e9c694bfb851fad0e1258aafc16e1b2cd1b6ceac2ad922301fbb9a8489` |
| openvpn 2.7.9-I001 | `libpkcs11-helper-1.dll` | 1,31,0,0 | `fdd5d8247b1a9162038ba3bd8c8aa7c0e561d4ab60c4f190ecfefd175d0018b3` |
| openvpn 2.7.9-I001 | `vcruntime140.dll` | 14.29.30037.0 | `c51c64dfb7c445ecf0001f69c27e13299ddcfba0780efa72b866a7487b7491c7` |
| openvpn 2.7.9-I001 | `tapctl.exe` | 2.7.9.0 | `69f2e154a75ae48a981054eacddbf01657336df85b6eea779705505bf9da6b92` |
| ovpn-dco 2.8.15 | `ovpn-dco-win-2.8.15-amd64.zip` | — | `a12f690000b6d9232fa929f2e8a9a3a1f07aa99f29b821aac9d36e08528d5701` |
| ovpn-dco 2.8.15 | `ovpn-dco.inf` | — | `866994a81f5b953154f090159722ab3ca0061180751c804ca0e0a65d413ac022` |
| ovpn-dco 2.8.15 | `ovpn-dco.sys` | 2.8.15 | `fa51f612e982b7f9849af936636d2058398be06ab598668646d26311ef6a108b` |
| ovpn-dco 2.8.15 | `ovpn-dco.cat` | — | `0b9a174e90ad2cd365669b4ee129c61ef6126717e38cb7f6626d91154b069fbb` |
| wintun 0.14.1 | `wintun-0.14.1.zip` | — | `07c256185d6ee3652e09fa55c0b673e2624b565e02c4b9091c79ca7d2f24ef51` |
| wintun 0.14.1 | `wintun.dll` | 0.14.1 | `e5da8447dc2c320edc0fc52fa01885c103de8c118481f683643cacc3220dafce` |

These hashes identify the reviewed bytes. This check covers neither publisher signatures
nor the contents of a fresh installer. The source archives for the written offer were outside
this check.

## Applicability

- **sing-box.** `go version -m` reports Windows amd64, Go 1.26.10, module v1.14.4,
  revision `c005f35300ce76427dc285481ec5695f5b179cd2`, x/net v0.57.0,
  gRPC v1.79.1 and klauspost/compress v1.19.1. The 10 December audit reported
  27 binary findings for this digest. This review had no fresh vulnerability database
  in the Windows sandbox. The [binary scanner](https://github.com/golang/vuln/blob/v1.11.0/internal/vulncheck/binary.go#L106-L115)
  can fall back to module versions when symbols are missing. The number of reachable
  findings under SplitWay's generated configuration remains unknown. The published
  [SOCKS advisory](https://github.com/SagerNet/sing-box/security/advisories/GHSA-r5hm-mp3j-285g)
  affects versions before 1.5.0-rc.5. The current pin is outside that range.
  Compare the exact Windows build of [1.14.9](https://github.com/SagerNet/sing-box/releases/tag/v1.14.9),
  published 11 December, against this baseline before choosing an upgrade. Its notes
  do not establish which of the 27 entries it addresses.
- **OpenVPN.** [2.7.10](https://github.com/OpenVPN/openvpn/releases/tag/v2.7.10)
  describes CVE-2026-142094 for server or authenticated TAP traffic,
  CVE-2026-135412 for mbedTLS and CVE-2026-142125 for non-Windows DNS scripts.
  SplitWay uses a [Windows DCO client](../internal/engine/openvpn/config.go),
  [accepts only TUN](../internal/profile/openvpn.go) and bundles OpenSSL.
  The notes do not establish direct exposure to these three issues in that configuration.
  Verify certificate handling, interactive management and adapter recovery with the
  replacement MSI before adopting its six files together.
- **OpenSSL.** Both DLLs report 3.6.5. The [3.6 advisories](https://openssl-library.org/news/vulnerabilities-3.6/)
  reviewed here list affected ranges ending before 3.6.5 for CVE-2026-35189,
  CVE-2026-54875 and CVE-2026-84784, among others. This pair meets those fixed versions.
- **Drivers.** The [DCO 2.8.15 release](https://github.com/OpenVPN/ovpn-dco-win/releases/tag/2.8.15)
  fixes a data channel failure after hibernation introduced in 2.8.14. The package matches
  that release version. [Wintun](https://www.wintun.net/) lists the pinned 0.14.1.
  Validate the catalog signature, the actual installed driver version and resume traffic
  on a clean Windows guest. File hashes alone cannot establish the running driver version.
- **Other dependencies.** The helper DLL reports file version 1.0.0.0 and product
  version 1,31,0,0. [pkcs11-helper 1.31.0](https://github.com/OpenSC/pkcs11-helper/releases/tag/pkcs11-helper-1.31.0)
  includes a deserialization fix. The public GitHub advisory feeds for
  [pkcs11-helper](https://github.com/OpenSC/pkcs11-helper/security/advisories) and
  [DCO](https://github.com/OpenVPN/ovpn-dco-win/security/advisories) returned no entries
  in this check. Coverage remains incomplete for the [VC runtime](https://learn.microsoft.com/en-us/cpp/windows/latest-supported-vc-redist)
  and libcronet. The latter has no readable PE product version. The Go wrapper's
  Windows module revision `c10c03c318db` does not identify a Chromium security patch level.
  Obtain vendor build information for those DLLs when reviewing the next bundle.

## Repeat for each version or byte change

1. Compare upstream signatures and checksums for the release candidate with the reviewed
   lock change. Record the Windows architecture, compiler metadata, module versions,
   file hashes and advisory sources with the date.
2. Run this read-only check from the repository root with the engine cache populated.
   Keep the scanner output and database date separate from the application source scan.
   Treat a failed scan as incomplete. On findings, distinguish version matches from
   symbols and verify applicability against the generated configuration.

   ```powershell
   $ErrorActionPreference = 'Stop'
   $lock = Get-Content -Raw engines/engines.lock | ConvertFrom-Json
   foreach ($engine in $lock.engines) {
       $base = Join-Path 'engines/bin' $engine.name
       $archive = Join-Path $base ([uri]$engine.url).Segments[-1]
       if ((Get-FileHash -Algorithm SHA256 $archive).Hash -ne $engine.sha256) { throw $archive }
       foreach ($entry in $engine.binaries.PSObject.Properties) {
           $file = Join-Path $base ([IO.Path]::GetFileName($entry.Name))
           if ((Get-FileHash -Algorithm SHA256 $file).Hash -ne $entry.Value) { throw $file }
           (Get-Item $file).VersionInfo | Select-Object FileName, FileVersion, ProductVersion
       }
   }
   go version -m engines/bin/sing-box/sing-box.exe
   if ($LASTEXITCODE) { throw 'Missing Go metadata' }
   govulncheck -mode=binary engines/bin/sing-box/sing-box.exe
   if ($LASTEXITCODE) { throw 'Review binary findings or scanner failure before release' }
   ```

3. Rebuild through [build.ps1](../installer/build.ps1). For a changed artifact, run
   [installer](../tests/lab/run-installer.ps1), [adapter](../tests/lab/run-adapter.ps1)
   and [dual-stack leak checks](test-lab.md) on a fresh VM. Record the installed versions,
   signatures, pass or fail evidence and any residual uncertainty before release.
