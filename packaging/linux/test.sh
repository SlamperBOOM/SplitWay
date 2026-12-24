#!/usr/bin/env bash
# Compatibility entry point for earlier development snapshots.
# Build once on the development machine. Copy only SplitWay-Ubuntu.sh to the VM.
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C SYSTEMD_PAGER=cat
here=$(cd "$(dirname "$0")" && pwd)
case ${1:-} in
    --check)
        for file in /usr/bin/splitway /usr/lib/splitway/{splitwayd,splitway-update,sing-box,openvpn}; do
            test -x "$file" || { echo "Missing $file" >&2; exit 1; }
            sha256sum "$file"
        done
        systemctl is-active --quiet systemd-resolved.service
        for unit in splitway.socket splitway-update.socket; do
            systemctl is-enabled --quiet "$unit"
            systemctl is-active --quiet "$unit"
        done
        echo 'PASS local prerequisite check only. Run SplitWay-Ubuntu.sh for acceptance.'
        ;;
    --vm)
        # Old and current runners may coexist alongside saved reports.
        for script in "$here"/SplitWay-Ubuntu-QA{8,7,6,5,4,3}.sh \
                      "$here/SplitWay-Ubuntu.sh" "$here/../../build/bin/SplitWay-Ubuntu.sh"; do
            if [[ -f "$script" ]]; then exec /bin/bash "$script"; fi
        done
        echo 'Build with bash packaging/linux/build-lab.sh and transfer build/bin/SplitWay-Ubuntu.sh to the Ubuntu VM.' >&2
        exit 66
        ;;
    *)
        echo 'Usage: bash packaging/linux/test.sh --check | --vm' >&2
        exit 64
        ;;
esac
