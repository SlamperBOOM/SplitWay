#!/usr/bin/env bash
# Build time only. Copy exactly the pinned ELF and its copyright file. Never
# install a distribution VPN package, launcher, systemd unit or maintainer script.
set -euo pipefail
umask 022
case "$1" in
    openvpn)
        archive=pool/main/o/openvpn/openvpn_2.6.19-0ubuntu0.24.04.5_amd64.deb
        sha=c8b4ef6ea618971ee679b360cccae1109487ca98d6d6b8032030480fb564e290
        binary=./usr/sbin/openvpn
        hash=db7640c3fa4b694a029b3507fd45b9a362a7b6a63e8e4d3431327544dbbe29a6
        license=./usr/share/doc/openvpn/copyright
        ;;
    wg)
        # Test fixture only. SplitWay itself links the WireGuard engine in Go.
        archive=pool/main/w/wireguard/wireguard-tools_1.0.20210914-1ubuntu4_amd64.deb
        sha=19790a3203a12791bfaf622ea000780a7558de858766100d52f802079d44c400
        binary=./usr/bin/wg
        hash=db75235c853de9bb1c20df798ab86c9a3bc4bdf3fc66758e1aaed6f5e23973a8
        license=./usr/share/doc/wireguard-tools/copyright
        ;;
    *) exit 64 ;;
esac
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
if [[ -n "${SPLITWAY_UBUNTU_POOL:-}" ]]; then
    cp "$SPLITWAY_UBUNTU_POOL/$archive" "$stage/engine.deb"
else
    curl -fsSL --proto '=https' --proto-redir '=https' "https://archive.ubuntu.com/ubuntu/$archive" -o "$stage/engine.deb"
fi
printf '%s  %s\n' "$sha" "$stage/engine.deb" | sha256sum --check -
dpkg-deb --fsys-tarfile "$stage/engine.deb" > "$stage/engine.tar"
tar -xOf "$stage/engine.tar" "$binary" > "$stage/program"
tar -xOf "$stage/engine.tar" "$license" > "$stage/copyright"
printf '%s  %s\n' "$hash" "$stage/program" | sha256sum --check -
test -s "$stage/copyright"
install -m 755 "$stage/program" "$2"
install -m 644 "$stage/copyright" "$3"
