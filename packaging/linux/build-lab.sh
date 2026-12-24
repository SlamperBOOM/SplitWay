#!/bin/bash
# Build the one-file Ubuntu VM runner from the current revision.
set -euo pipefail
cd "$(dirname "$0")/../.."
umask 022
export GOWORK=off
export GOTOOLCHAIN="go$(awk '$1=="go" {print $2;exit}' go.mod)"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1797724800}"
version=$(awk '$1=="Version:" {print $2;exit}' packaging/linux/control)
deb=build/bin/splitway_"$version"_amd64.deb
if [[ ${1:-} = --reuse-deb ]]; then
    [[ -s "$deb" ]]
elif [[ $# = 0 ]]; then
    bash packaging/linux/build.sh
else
    echo 'Usage: bash packaging/linux/build-lab.sh [--reuse-deb]' >&2; exit 2
fi
stage=$(mktemp -d "$PWD/build/bin/qa.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
export GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0
flags=(-trimpath -buildvcs=false -mod=readonly -ldflags '-s -w -buildid=')
go test -c "${flags[@]}" -tags purego,production,splitwaylab -o "$stage/desktop-tests" ./cmd/splitwaylinux
go test -c "${flags[@]}" -o "$stage/platform-tests" ./internal/platform/linux
go test -c "${flags[@]}" -o "$stage/daemon-tests" ./cmd/splitwayd
go test -c "${flags[@]}" -tags splitwaylab -o "$stage/update-tests" ./cmd/splitwayupdate
go build "${flags[@]}" -tags splitwaylab -o "$stage/test-peer" ./packaging/linux/lab/peer
node packaging/linux/lab/bindings.mjs > "$stage/bindings.json"
cp "$deb" "$stage/client.deb"
bash packaging/linux/private-engine.sh wg "$stage/qa-wg" "$stage/wireguard-tools.copyright"
cp packaging/linux/lab/{accept.sh,isolated.sh,session.sh,network.py,network_state.py,gui.py,desktop_bus.py,open.py,report.py,clock_guard.py} "$stage"
python3 packaging/linux/lab/pack.py "$stage" "$version" build/bin/SplitWay-Ubuntu.sh
