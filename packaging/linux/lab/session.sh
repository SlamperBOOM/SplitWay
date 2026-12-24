#!/bin/bash
set -euo pipefail
umask 077
cd "$HOME"
export XDG_CONFIG_HOME=$HOME/.config XDG_DATA_HOME=$HOME/.local/share XDG_CACHE_HOME=$HOME/.cache
mkdir -p "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME" "$XDG_RUNTIME_DIR/keyring"
export GNOME_KEYRING_CONTROL=$XDG_RUNTIME_DIR/keyring
printf 'only-an-ephemeral-lab' | gnome-keyring-daemon --unlock --components=secrets >/dev/null
gnome-keyring-daemon --start --components=secrets >/dev/null
printf 'temporary' | secret-tool store --label=splitway-test application lab key test
[[ $(secret-tool lookup application lab key test) = temporary ]]
secret-tool clear application lab key test
echo 'PASS isolated GNOME keyring'
if [[ "$1" == client ]]; then
    exec python3 -I -u /run/qa/clock_guard.py desktop-tests
fi
[[ "$1" == desktop ]]
# The private session must not browse guest shares or start network discovery.
export GIO_USE_VFS=local GIO_USE_VOLUME_MONITOR=unix
mkdir -p "$HOME/display"
python3 -I -u /run/qa/desktop_bus.py &
host=$!
trap 'kill "$host" 2>/dev/null || true' EXIT
for i in {1..100}; do if [[ -f "$HOME/bus-ready" ]]; then break; fi; sleep .1; done
test -f "$HOME/bus-ready"
python3 -I -u /run/qa/clock_guard.py desktop-setup
[[ $(cat "$HOME/notices") = $'sample\nother' ]] || { echo 'FAIL delayed or duplicate desktop notification'; exit 1; }
echo 'PASS slow desktop notification acknowledged without duplicates'
xvfb-run -a -s "-nolisten tcp -screen 0 960x720x24 -fbdir $HOME/display -noreset" python3 -I -u /run/qa/gui.py
