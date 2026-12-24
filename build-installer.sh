#!/usr/bin/env bash
# Build the Ubuntu amd64 installer without installing tools system-wide.
set -euo pipefail
cd "$(dirname "$0")"

version=${1-$(<installer/VERSION)}
# Use the same canonical numbers as the update clients and the Windows MSI.
if (( $# > 1 )) || [[ ! $version =~ ^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,4})$ ]] ||
   (( BASH_REMATCH[1] > 255 || BASH_REMATCH[2] > 255 || BASH_REMATCH[3] > 65535 )); then
    echo 'Usage: bash build-installer.sh [X.Y.Z] (no leading zeros, maximum 255.255.65535)' >&2
    exit 64
fi
if [[ $(uname -sm) != 'Linux x86_64' ]]; then
    echo 'Build the Ubuntu installer on x86-64 Linux.' >&2
    exit 1
fi
for tool in awk curl dpkg-deb gzip install python3 sed sha256sum tar; do
    command -v "$tool" >/dev/null || { echo "Missing build tool: $tool" >&2; exit 1; }
done

tools=$(mktemp -d)
trap 'rm -rf -- "$tools"' EXIT
# Keep npm's Node compile cache and other temporary files inside this build.
export TMPDIR="$tools"

fetch_tool() {
    local url=$1 digest=$2
    curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' "$url" -o "$tools/archive.tar.gz"
    printf '%s  %s\n' "$digest" "$tools/archive.tar.gz" | sha256sum --check -
    tar -xzf "$tools/archive.tar.gz" -C "$tools"
}

export GOWORK=off GOTOOLCHAIN=local
unset GOROOT
go_version="go$(awk '$1 == "go" {print $2; exit}' go.mod)"
if [[ $(go env GOVERSION 2>/dev/null || true) != "$go_version" ]]; then
    if [[ $go_version != go1.27.5 ]]; then
        echo "Install $go_version or update the Linux archive checksum." >&2
        exit 1
    fi
    fetch_tool "https://dl.google.com/go/$go_version.linux-amd64.tar.gz" \
        174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91
    export PATH="$tools/go/bin:$PATH"
fi
node_version=v24.23.0
if [[ $(node --version 2>/dev/null || true) != "$node_version" ]] || ! command -v npm >/dev/null; then
    fetch_tool "https://nodejs.org/dist/$node_version/node-$node_version-linux-x64.tar.gz" \
        87245483164e626bcc267117435d5642609c53df37a26cc51d9545cc9956b49a
    export PATH="$tools/node-$node_version-linux-x64/bin:$PATH"
fi
bash packaging/linux/build.sh "$version"
