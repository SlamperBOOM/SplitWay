#!/usr/bin/env bash
# SplitWay QA8 для Ubuntu Desktop 24.04 и 26.04 LTS, x86-64.
# Откройте терминал в чистой виртуальной машине и выполните
# sudo bash @SCRIPT@
# Скрипт установит клиент и зависимости, добавит пользователя в группу
# splitway и создаст отчёт в домашней папке. Интернет нужен для APT.
# Внешние VPN-серверы и ключи не нужны. Все профили для тестов временные.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C.UTF-8
umask 077
fail() { printf 'ОШИБКА  %s\n' "$*" >&2; exit 1; }
if [[ $# -gt 0 ]]; then
    head -n 7 "$0" | tail -n +2
    [[ $# = 1 && ( $1 = --help || $1 = -h ) ]] || exit 2
    exit 0
fi
[[ -f "$0" ]] || fail 'Сохраните файл целиком и запустите его через bash.'
self=$(readlink -f -- "$0")
if (( EUID != 0 )); then exec /usr/bin/sudo -- /bin/bash "$self"; fi
[[ -f /etc/os-release ]] || fail 'Нужна Ubuntu Desktop 24.04 или 26.04 LTS.'
. /etc/os-release
[[ $ID = ubuntu && ( $VERSION_ID = 24.04 || $VERSION_ID = 26.04 ) && $(dpkg --print-architecture) = amd64 ]] || fail 'Нужна Ubuntu Desktop 24.04 или 26.04 LTS x86_64.'
[[ -d /run/systemd/system ]] && systemd-detect-virt -q --vm || fail 'Проверка рассчитана на виртуальную машину с systemd.'
[[ ${SUDO_UID:-} =~ ^[1-9][0-9]*$ && -n ${SUDO_USER:-} && $SUDO_USER != root && $(id -u -- "$SUDO_USER" 2>/dev/null) = "$SUDO_UID" ]] || fail 'Войдите как обычный пользователь и выполните sudo bash ./@SCRIPT@'
exec 9>/run/splitway-acceptance.lock
flock -n 9 || fail 'В этой системе уже запущена проверка.'
stage=$(mktemp -d /var/tmp/splitway-lab.XXXXXXXX)
trap 'cd /; rm -rf -- "$stage"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
cd "$stage"
printf '\nSplitWay QA8  @VERSION@  •  Ubuntu %s  •  %s\n' "$VERSION_ID" "$(uname -r)"
echo '[1/5] Проверяю встроенный пакет и тесты'
start=$(awk '$0=="__SPLITWAY_PAYLOAD__" {print NR+1; exit}' "$self")
[[ $start =~ ^[0-9]+$ ]] || fail 'В файле нет встроенного пакета.'
tail -n +"$start" "$self" | base64 -d > lab.tar.gz || fail 'Файл скопирован не полностью.'
printf '%s  lab.tar.gz\n' '@PAYLOAD_SHA256@' | sha256sum --check --status || fail 'Контрольная сумма пакета не совпадает. Скопируйте скрипт заново.'
tar -xzf lab.tar.gz --no-same-owner --no-same-permissions
# The package is trusted only after the checksum check above. Rebuilds must
# regenerate both this header and the payload from the same source revision.
export SW_EXPECTED='@VERSION@'
/bin/bash "$stage/accept.sh"
exit 0
__SPLITWAY_PAYLOAD__
