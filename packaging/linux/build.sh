#!/usr/bin/env bash
# Build the Ubuntu amd64 package on Linux. No root privileges or active VPN required.
set -euo pipefail
umask 022
cd "$(dirname "$0")/../.."
if (( $# == 0 )); then
    # build-lab.sh expects the QA package and version from the checked-in control.
    version=$(awk '$1 == "Version:" {print $2; exit}' packaging/linux/control)
    [[ $version =~ ^([0-9]+\.[0-9]+\.[0-9]+)~beta([0-9]+)-[0-9]+$ ]]
    client_version="${BASH_REMATCH[1]}-linux-beta${BASH_REMATCH[2]}"
    out=build/bin
elif (( $# == 1 )) && [[ $1 =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    version=$1
    client_version=$version
    out=installer/out
else
    echo 'Usage: bash packaging/linux/build.sh [X.Y.Z]' >&2
    exit 64
fi
export GOWORK=off
GOTOOLCHAIN="go$(awk '$1 == "go" {print $2; exit}' go.mod)"
export GOTOOLCHAIN
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1797724800}"
[[ "$(go env GOVERSION)" = "$GOTOOLCHAIN" ]]
npm --prefix frontend ci --no-audit --no-fund
npm --prefix frontend run build
mkdir -p "$out"
work="$(mktemp -d "$PWD/$out/linux.XXXXXXXX")"
trap 'rm -rf -- "$work"' EXIT
pkg="$work/root"
mkdir -p "$pkg"/{DEBIAN,usr/{bin,lib/{splitway,systemd/system},share/{applications,icons/hicolor/scalable/apps,doc/splitway}}}
engine="$pkg/usr/lib/splitway/sing-box"
mkdir "$work/source"
read -r source_url source_hash < <(python3 - <<'PYTHON'
import json
with open("engines/engines.lock") as f:
    source = next(e for e in json.load(f)["engines"] if e["name"] == "sing-box")["source"][0]
print(source["url"], source["sha256"])
PYTHON
)
[[ "$source_url" == https://github.com/SagerNet/sing-box/archive/refs/tags/v1.14.4.tar.gz ]]
if [[ -n "${SPLITWAY_SOURCE:-}" ]]; then
    cp "$SPLITWAY_SOURCE" "$work/upstream.tar.gz"
else
    curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' "$source_url" -o "$work/upstream.tar.gz"
fi
printf '%s  %s\n' "$source_hash" "$work/upstream.tar.gz" | sha256sum --check -
tar -xzf "$work/upstream.tar.gz" -C "$work/source" --strip-components=1
printf '%s  %s\n' b27975299157bc6ecdc6bc284db449a61689e76cec0ed5de04f914e913d1666a tools/testdata/stats/server.go | sha256sum --check -
cp tools/testdata/stats/{server.go,splitway_test.go,splitway_counters_test.go} "$work/source/experimental/v2rayapi/"
(cd "$work/source" && go test -mod=readonly -count=1 -tags with_v2ray_api ./experimental/v2rayapi)
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1
flags=(-trimpath -buildvcs=false -mod=readonly)
ld='-s -w -buildid='
(
    cd "$work/source"
    go build "${flags[@]}" -tags with_utls,with_gvisor,with_quic,with_v2ray_api,with_clash_api -ldflags "$ld -X github.com/sagernet/sing-box/constant.Version=1.14.4-splitway.1" -o "$engine" ./cmd/sing-box
)
hash="$(sha256sum "$engine" | cut -d' ' -f1)"
go build "${flags[@]}" -ldflags "$ld -X main.engineHash=$hash" -o "$pkg/usr/lib/splitway/splitwayd" ./cmd/splitwayd
go build "${flags[@]}" -ldflags "$ld" -o "$pkg/usr/lib/splitway/splitway-update" ./cmd/splitwayupdate
go build "${flags[@]}" -tags purego,production -ldflags "$ld -X main.clientVersion=$client_version" -o "$pkg/usr/bin/splitway" ./cmd/splitwaylinux
install -m 644 LICENSE "$pkg/usr/share/doc/splitway/copyright"
printf '\n\nsing-box (SagerNet), GPL-3.0-or-later\n\n' >> "$pkg/usr/share/doc/splitway/copyright"
cat "$work/source/LICENSE" >> "$pkg/usr/share/doc/splitway/copyright"
bash packaging/linux/private-engine.sh openvpn "$pkg/usr/lib/splitway/openvpn" "$pkg/usr/share/doc/splitway/openvpn.copyright"
install -m 644 tools/mkicon/app.svg "$pkg/usr/share/icons/hicolor/scalable/apps/com.splitway.SplitWay.svg"
install -Dm 644 installer/logo.png "$pkg/usr/share/icons/hicolor/64x64/apps/com.splitway.SplitWay.png"
install -m 644 packaging/linux/splitway-webkit.apparmor "$pkg/usr/lib/splitway/"
sed "s/^Version:.*/Version: $version/" packaging/linux/control > "$pkg/DEBIAN/control"
install -m 755 packaging/linux/{postinst,prerm,postrm} "$pkg/DEBIAN/"
mkdir -p "$pkg/usr/share/polkit-1/actions"
install -m 644 packaging/linux/com.splitway.policy "$pkg/usr/share/polkit-1/actions/"
install -m 644 packaging/linux/splitway-update.socket "$pkg/usr/lib/systemd/system/"
install -m 644 packaging/linux/splitway-update.service.in "$pkg/usr/lib/systemd/system/splitway-update@.service"
install -m 644 packaging/linux/splitway.{service,socket} "$pkg/usr/lib/systemd/system/"
install -m 644 packaging/linux/splitway.desktop "$pkg/usr/share/applications/com.splitway.SplitWay.desktop"
deb="splitway_${version}_amd64.deb"
dpkg-deb --root-owner-group -Zgzip --build "$pkg" "$work/$deb"
for field in Package Architecture Version; do
    case $field in
        Package) expected=splitway ;;
        Architecture) expected=amd64 ;;
        Version) expected=$version ;;
    esac
    if [[ $(dpkg-deb --field "$work/$deb" "$field") != "$expected" ]]; then
        echo "Unexpected Debian $field, expected $expected" >&2
        exit 1
    fi
done
mv -f "$work/$deb" "$out/$deb"
echo "Installer ready: $out/$deb"
