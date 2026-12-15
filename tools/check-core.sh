#!/usr/bin/env bash
# Check production imports and source selection before running the native tests.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOWORK=off
unset GOOS GOARCH

expected=$(awk '$1 == "go" {print "go" $2}' go.mod)
actual=$(go env GOVERSION)
if [[ $actual != "$expected" ]]; then
    echo "Expected $expected from go.mod, got $actual" >&2
    exit 1
fi

core=(
    ./internal/session ./internal/engine ./internal/profile ./internal/rules
    ./internal/policy ./internal/store ./internal/backup ./internal/subscription
)

# Only the explicitly requested packages have filenames after their import path.
format='{{if not .Standard}}{{.ImportPath}}{{if not .DepOnly}}{{range .GoFiles}} {{.}}{{end}}{{end}}{{end}}'
for target in linux/amd64 windows/amd64 android/arm64 ios/arm64; do
    echo "Checking core imports and sources for $target"
    deps=$(GOOS=${target%/*} GOARCH=${target#*/} go list -deps -f "$format" "${core[@]}")
    while read -r pkg _; do
        case "$pkg/" in
            splitway/cmd/*|splitway/frontend/*|splitway/internal/ui/*|splitway/internal/platform/*|splitway/internal/ipc/*|\
            splitway/internal/engine/?*|github.com/wailsapp/*|golang.org/x/sys/windows/*|\
            golang.zx2c4.com/wintun/*|golang.zx2c4.com/wireguard/windows/*|github.com/tailscale/wf/*|\
            github.com/Microsoft/go-winio/*|github.com/go-ole/*|github.com/amnezia-vpn/amneziawg-go/*)
                echo "Forbidden core dependency for $target: $pkg" >&2
                exit 1
                ;;
        esac
    done <<< "$deps"

    # Windows additionally provides the service's default data directory.
    sources=$(awk '{
        for (i = 2; i <= NF; i++) {
            path = $1 "/" $i
            if (path != "splitway/internal/store/default_windows.go") print path
        }
    }' <<< "$deps" | LC_ALL=C sort)
    if [[ $target == linux/amd64 ]]; then
        common=$sources
    else
        diff -u <(echo "$common") <(echo "$sources")
    fi
done

for os in android ios; do
    echo "Building core libraries for $os/arm64"
    GOOS=$os GOARCH=arm64 go build "${core[@]}"
done

echo "Testing core on $(go env GOHOSTOS)/$(go env GOHOSTARCH) with $actual"
go test -count=1 "${core[@]}"
