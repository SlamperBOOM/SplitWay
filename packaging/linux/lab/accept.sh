#!/bin/bash
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C.UTF-8
export SYSTEMD_PAGER=cat DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l
unset DBUS_SESSION_BUS_ADDRESS DBUS_SYSTEM_BUS_ADDRESS PYTHONPATH PYTHONHOME
umask 077
cd "$(dirname "$0")"
stage=$PWD
acct=$SUDO_USER
uid=$SUDO_UID
gid=$(id -g "$acct")
home=$(getent passwd "$uid" | cut -d: -f6)
[[ -d "$home" && "$home" = /* && $(stat -c %u "$home") = "$uid" ]] || { echo 'Не найден домашний каталог обычного пользователя.'; exit 1; }
as_user() {
    ( cd / && exec setpriv --reuid="$uid" --regid="$gid" --init-groups \
        /usr/bin/env -i PATH="$PATH" HOME="$home" USER="$acct" LOGNAME="$acct" LANG=C.UTF-8 \
        XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$@" ) 9>&-
}
report=$(as_user mktemp -d "$home/SplitWay-QA-$(date '+%Y%m%d-%H%M%S')-XXXX")
printf 'Отчёт будет в %s\n' "$report"
started=$(date +%s)
: > checks.log
pass() { printf 'PASS %s\n' "$*" | tee -a checks.log; }
die() { printf 'FAIL %s\n' "$*" | tee -a checks.log >&2; exit 1; }
can_show=0
step=preflight
summary() {
    local rc=$?
    trap - EXIT INT TERM
    set +e
    if [[ -n ${vm_pid:-} ]]; then
        : > vm-cancel
        wait "$vm_pid"
    fi
    if (( rc != 0 )); then
        printf 'FAIL Этап %s завершился с кодом %d.\n' "$step" "$rc" >> checks.log
        if [[ -s install.log && $step = installation ]]; then tail -n 14 install.log >&2; fi
    fi
    # The account, not root, creates the HTML, JSON and log files. No data
    # from the report directory is ever interpreted by a privileged process.
    if command -v python3 >/dev/null; then
        as_user python3 -I - "$report" "$rc" "$SW_EXPECTED" "$started" "$step" < report.py 3< checks.log
        issued=$?
        if (( issued != 0 && rc == 0 )); then rc=1; fi
    else
        as_user /bin/sh -c 'cat > "$1/checks.log"' _ "$report" < checks.log
    fi
    if (( rc == 0 )); then
        printf '\nГОТОВО  Все автоматические проверки прошли.\n'
        printf 'Визуальная приёмка  %s/index.html\n' "$report"
    else
        printf '\nПРОВЕРКА НЕ ПРОШЛА  %s\nОтчёт  %s\n' "$step" "$report" >&2
    fi
    if [[ -x /usr/bin/python3 && -x /usr/bin/xdg-open ]]; then
        as_user python3 -I - "$report" "$can_show" < open.py || true
    fi
    exit "$rc"
}
trap summary EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
pass 'Ubuntu VM, architecture, caller and embedded payload checksum'
[[ $(dpkg-deb -f client.deb Package) = splitway && $(dpkg-deb -f client.deb Architecture) = amd64 && $(dpkg-deb -f client.deb Version) = "$SW_EXPECTED" ]] || die 'Не совпадают данные пакета.'
check_idle() {
    local prior
    prior=$(dpkg-query -W -f='${Version}' splitway 2>/dev/null || :)
    if [[ -n "$prior" ]] && dpkg --compare-versions "$prior" gt "$SW_EXPECTED"; then die 'В системе установлена более новая версия SplitWay.'; fi
    if [[ -e /sys/class/net/Splitway-Rules || -e /sys/class/net/sw-vpn0 ]] || { command -v nft >/dev/null && nft list table inet splitway_guard >/dev/null 2>&1; }; then
        die 'Активно подключение или блокировка SplitWay. Отключите VPN в приложении и завершите его через меню в трее. Скрипт не снимает защиту.'
    fi
    if pgrep -x splitway >/dev/null 2>&1; then
        die 'SplitWay уже запущен. В меню значка в трее выберите «Выйти» и запустите проверку снова. Закрытие окна оставляет приложение в трее.'
    fi
}
check_idle
[[ $(df -Pk "$stage" | awk 'END {print $4}') -ge 1200000 ]] || die 'На разделе /var/tmp требуется хотя бы 1,2 ГБ свободного места.'
pass 'Debian package identity and clean initial state'
echo '[2/5] Устанавливаю SplitWay и компоненты Ubuntu'
security_state() {
    for knob in /proc/sys/kernel/{apparmor_restrict_unprivileged_userns,unprivileged_userns_clone} /sys/module/apparmor/parameters/enabled; do
        if [[ -r "$knob" ]]; then printf '%s=' "$knob"; cat "$knob"; fi
    done
}
initial_security=$(security_state)
step=installation
engine_packages() {
    for package in openvpn openvpn3 openvpn3-client openvpn-connect network-manager-openvpn network-manager-openvpn-gnome wireguard-tools; do
        dpkg-query -W -f='${Package} ${Version} ${db:Status-Abbrev}\n' "$package" 2>/dev/null || true
    done
}
initial_engines=$(engine_packages)
preinstalled=$(printf '%s\n' "$initial_engines" | awk '$3 ~ /^ii/ {print $1}' | paste -sd, -)
printf 'PREINSTALLED %s\n' "${preinstalled:-none}" >> checks.log
if [[ -n "$preinstalled" ]]; then
    echo "  • До запуска уже установлены пакеты $preinstalled. Скрипт оставит их без изменений."
fi
deps=(diffutils adduser passwd sudo util-linux procps kmod dbus-daemon dbus-x11 dbus-user-session systemd systemd-resolved ca-certificates
      nftables iproute2 iputils-ping openssl gnome-keyring libsecret-tools libgtk-4-1 libwebkitgtk-6.0-4
      libcap-ng0 liblz4-1 liblzo2-2 libnl-3-200 libnl-genl-3-200 libpkcs11-helper1t64 libssl3t64 libsystemd0 librsvg2-common
      python3 python3-pil python3-dbus python3-gi fonts-dejavu-core weston xvfb xauth xdotool xclip zbar-tools
      desktop-file-utils xdg-utils x11-utils polkitd)
missing=()
for pkg in "${deps[@]}"; do
    [[ $(dpkg-query -W -f='${db:Status-Abbrev}' "$pkg" 2>/dev/null || :) = 'ii ' ]] || missing+=("$pkg")
done
apt=(apt-get -o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o DPkg::Lock::Timeout=240 -o Dpkg::Use-Pty=0 -o Acquire::Languages=none)
# apt's DPkg::Lock::Timeout does not cover the lists lock or a direct dpkg -i.
# Retry only a refusal to start. Never repeat a partially executed install.
package_step() {
    local kind=$1 start=$SECONDS waited=0 rc
    shift
    while true; do
        if [[ $kind = dpkg ]]; then check_idle; fi
        if "$@" > package-step.log 2>&1; then
            cat package-step.log >> install.log || return 1
            if (( waited )); then printf 'LOCK released %s %d\n' "$kind" "$((SECONDS-start))" >> checks.log; fi
            return 0
        else
            rc=$?
        fi
        cat package-step.log >> install.log || return 1
        case "$kind:$rc" in
            dpkg:2)
                head -n 1 package-step.log | grep -Eq '^dpkg: error: dpkg (frontend|database) lock (was|is) locked by (another process( with pid [0-9]+)?|/[^[:cntrl:]]+ process with pid [0-9]+)[.]?$' || return "$rc" ;;
            lists:100)
                grep -Eq '^E: Could not get lock /var/lib/apt/lists/lock([. ]|$)' package-step.log || return "$rc"
                if grep '^E:' package-step.log | grep -Ev '^E: (Could not get lock /var/lib/apt/lists/lock|Unable to lock directory /var/lib/apt/lists/?)' >/dev/null; then return "$rc"; fi ;;
            *) return "$rc" ;;
        esac
        if (( ! waited )); then
            waited=1
            printf 'LOCK busy %s\n' "$kind" >> checks.log
            echo '  • Ubuntu обновляет пакеты. Подожду до четырёх минут.'
        fi
        if (( SECONDS-start >= 240 )); then
            die 'Пакетный менеджер Ubuntu всё ещё занят. Дождитесь завершения обновлений и повторите запуск.'
        fi
        sleep 3
    done
}
if (( ${#missing[@]} )); then
    printf 'Понадобятся пакеты Ubuntu  %s\n' "${missing[*]}"
    package_step lists "${apt[@]}" update || die 'APT не обновил список пакетов. Проверьте подключение к зеркалу Ubuntu.'
    echo '  • Список пакетов получен. Устанавливаю зависимости Ubuntu'
    "${apt[@]}" -y --no-install-recommends --no-remove install "${missing[@]}" >> install.log 2>&1 || die 'Не удалось установить зависимости из репозиториев Ubuntu.'
fi
[[ -x /usr/bin/pkcheck ]] || die 'Для обновлений нужен polkitd.'
# Dependencies above come from apt. Use the exact embedded package even if
# this VM already has another build with the same version installed.
echo '  • Устанавливаю встроенную сборку SplitWay'
package_step dpkg dpkg -i ./client.deb || die 'Не удалось установить встроенный пакет.'
[[ $(dpkg-query -W -f='${Status}' splitway) = 'install ok installed' ]] || die 'Установка пакета не завершена.'
if ! id -nG "$acct" | tr ' ' '\n' | grep -Fxq splitway; then usermod -a -G splitway "$acct"; fi
pass 'Dependencies, package installation and group membership'
[[ $(engine_packages) = "$initial_engines" ]] || die 'Изменился набор системных пакетов OpenVPN или WireGuard.'
test -x /usr/lib/splitway/openvpn
test ! -L /usr/lib/splitway/openvpn
test -x "$stage/qa-wg"
if dpkg-query -L splitway | grep -E '^/(usr/)?(s?bin/(openvpn|wg)|lib/systemd/system/(openvpn|wg-quick)|share/applications/[^/]*(openvpn|wireguard))' >/dev/null; then
    die 'В пакете найден посторонний ярлык, команда или служба VPN.'
fi
/usr/lib/splitway/openvpn --version | grep -E '^OpenVPN 2\.6\.19 ' >/dev/null
pass 'Private OpenVPN engine, no system VPN packages added'
echo '[3/5] Проверяю файлы, запуск службы и права обычного пользователя'
step=systemd
test -x /usr/bin/splitway
test -x /usr/lib/splitway/splitway-update
test -x /usr/lib/splitway/sing-box
test -x /usr/lib/splitway/splitwayd
desktop_id=com.splitway.SplitWay
launcher="/usr/share/applications/$desktop_id.desktop"
desktop-file-validate "$launcher"
grep -Fxq 'Name=SplitWay' "$launcher"
grep -Fxq "Icon=$desktop_id" "$launcher"
grep -Fxq "StartupWMClass=$desktop_id" "$launcher"
grep -Fxq 'X-GNOME-UsesNotifications=true' "$launcher"
test -s "/usr/share/icons/hicolor/scalable/apps/$desktop_id.svg"
test -s "/usr/share/icons/hicolor/64x64/apps/$desktop_id.png"
[[ ! -e /usr/share/applications/splitway.desktop ]] || die 'Остался старый ярлык SplitWay. Проверьте владельца файла /usr/share/applications/splitway.desktop.'
pass 'Desktop launcher, name and icon match GTK identity'
( cd / && sha256sum -c --status "$stage/installed.sha256" ) || die 'Файлы на диске не совпадают с пакетом.'
[[ $(stat -c '%u:%g:%a' /usr/lib/splitway/splitwayd) = 0:0:755 ]]
pass 'Installed file hashes, permissions and launcher'
[[ $(security_state) = "$initial_security" ]] || die 'При установке изменились системные настройки безопасности.'
export CHECK_AA=0
if command -v aa-enabled >/dev/null && aa-enabled --quiet; then
    export CHECK_AA=1
    . /etc/os-release
    profiles=/sys/kernel/security/apparmor/profiles
    if [[ $VERSION_ID = 24.04 ]]; then
        for profile in splitway splitway-webkit-wrap splitway-renderer; do
            grep -Fxq "$profile (enforce)" "$profiles" || die "AppArmor не применяет профиль $profile."
        done
        pass 'AppArmor enforces separate GUI, WebKit launcher and renderer profiles'
    else
        grep -Fxq 'bwrap (enforce)' "$profiles" || die 'Штатный профиль bwrap в Ubuntu 26.04 не активен.'
        pass 'Stock Ubuntu AppArmor bubblewrap policy in enforce mode'
    fi
fi
systemctl is-active --quiet systemd-resolved.service || die 'Для SplitWay нужна работающая служба systemd-resolved.'
systemctl is-enabled --quiet splitway.socket
systemctl is-active --quiet splitway.socket
[[ $(stat -c '%U:%G:%a' /run/splitway.sock) = root:splitway:660 ]] || die 'Неожиданные права управляющего сокета.'
probe() {
    as_user python3 -I - <<'PY'
import os,socket,json,struct
assert os.geteuid()>0
with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(15)
    s.connect("/run/splitway.sock")
    _,uid,_=struct.unpack("3i",s.getsockopt(socket.SOL_SOCKET,socket.SO_PEERCRED,12))
    assert uid==0
    s.sendall(b'{"action":"ping"}\n')
    assert json.loads(s.makefile("rb").readline(4096))=={"state":"Ready"}
PY
}
probe
systemctl is-active --quiet splitway.service
pass 'Systemd socket activation, peer identity and non-root IPC'
systemctl is-active --quiet splitway-update.socket
[[ $(stat -c '%U:%G:%a' /run/splitway-update.sock) = root:splitway:660 ]] || die 'Неожиданные права сокета обновлений.'
as_user python3 -I - <<'PY'
import os,socket,struct
assert os.geteuid()>0
with socket.socket(socket.AF_UNIX) as s:
    s.settimeout(20)
    s.connect("/run/splitway-update.sock")
    _,uid,_=struct.unpack("3i",s.getsockopt(socket.SOL_SOCKET,socket.SO_PEERCRED,12))
    assert uid==0
    # Valid framing, empty manifest, synthetic signature and no package.
    s.sendall(b"\x0699.0.0"+struct.pack(">I",2)+b"{}"+bytes(64))
    s.shutdown(socket.SHUT_WR)
    assert s.makefile("rb").readline(64)==b"error\n"
PY
pass 'Installed update helper rejects unauthenticated input'
[[ -c /dev/net/tun ]] || modprobe tun
[[ -c /dev/net/tun ]] || die 'Нет устройства /dev/net/tun.'
step=baseline
# The observer stays in the VM's original namespace. Its only output is
# an aggregate receipt. All three marker files are in the private stage.
python3 -I -u "$stage/network_state.py" 9>&- > vm-network.log &
vm_pid=$!
until [[ -f vm-ready ]]; do
    if ! kill -0 "$vm_pid" 2>/dev/null; then
        wait "$vm_pid" || true
        vm_pid=''
        cat vm-network.log >> checks.log
        die 'Не удалось подтвердить исходное состояние сети ВМ. Проверьте раздел «Сеть виртуальной машины» в отчёте.'
    fi
    sleep .25
done
virt=$(systemd-detect-virt --vm || true)
timer=$(cat /sys/devices/system/clocksource/clocksource0/current_clocksource 2>/dev/null || true)
[[ $virt =~ ^[a-z0-9_-]+$ ]] || virt=unknown
[[ $timer =~ ^[a-zA-Z0-9_-]+$ ]] || timer=unknown
printf 'TIMING hypervisor=%s clock=%s\n' "$virt" "$timer" >> checks.log
echo '[4/5] Запускаю серверы, сетевые проверки и интерфейс на отдельном дисплее'
progress() {
    # Use line reads and the shell's printf. Older awk builds buffer a whole
    # run even after fflush() when sudo pipes the terminal through a PTY.
    local line total='' n=0 message
    while IFS= read -r line || [[ -n "$line" ]]; do
        case "$line" in
            'PASS private network'*) message='Изолированная сеть и DNS готовы' ;;
            'PASS temporary AmneziaWG'*) message='Запускаю локальные серверы' ;;
            '=== RUN   TestUbuntuClient') message='Проверяю профили, резервные копии и подключение' ;;
            'CLIENT delay begin') message='Измеряю задержку через прокси и ICMP' ;;
            'CLIENT presets begin') message='Проверяю импорт и обмен списками правил' ;;
            'RUN controlled primary server outage'*) message='Проверяю переход на резервный сервер' ;;
            'PASS GUI main window'*) message='Проверяю интерфейс, импорт и трей в X11' ;;
            'PASS GUI private Wayland display'*) message='Проверяю запуск в Wayland' ;;
            'RENEW desktop qr-expired') message='Во время паузы окно QR-кода закрылось. Проверяю новый тестовый код' ;;
            'RESUME '*) message="Восстанавливаю VPN  ${line#RESUME }" ;;
            'RETRY '*) message="Повторяю подключение при активной блокировке  ${line#RETRY }" ;;
            'DIAG '*' scheduling gap seconds '*) message="Обнаружена пауза выполнения, секунд  ${line##* }" ;;
            'TRANSPORTS '*)
                total=${line#TRANSPORTS }
                [[ $total =~ ^[1-9][0-9]*$ ]] || total=''
                continue ;;
            'RUN '*)
                [[ -n "$total" ]] || continue
                printf '  • %2d из %s  %s\n' "$((++n))" "$total" "${line#RUN }"
                continue ;;
            'PASS invalid OpenVPN credentials'*) message='Проверяю маршруты, защиту при обрыве и смену сети' ;;
            FAIL*|TimeoutError:*|ConnectionError:*|'--- FAIL'*|'--- SKIP'*|Traceback*|RuntimeError:*|AssertionError:*)
                printf '%s\n' "${line:0:260}"
                continue ;;
            *) continue ;;
        esac
        printf '  • %s\n' "$message"
    done
}
step=lab
lab_rc=0
groups_failed=()
# A failed or timed-out group must not hide independent coverage. Each run
# gets fresh PIDs, network namespace, resolver, credentials and mounts.
run_group() {
    local group=$1 limit=$2 title=$3 rc attempt
    local trial="$stage/run-$group.log"
    printf '\n  %s\n' "$title"
    printf 'START %s\n' "$group" >>checks.log
    for attempt in 1 2; do
        rc=0
        # Keep the original active limit. A second wall-clock watchdog
        # caps even a stalled supervisor, including GROUP_PAUSE + 15 s.
        TEST_UID="$uid" SW_REPORT="$report" SW_TRIAL="$attempt" timeout --kill-after=15s "$((limit+1215))" \
            python3 -I -u "$stage/clock_guard.py" supervise "$limit" "$group" 2>&1 |
            python3 -I -u "$stage/clock_guard.py" observe "$group" | tee "$trial" | progress || rc=$?
        if (( attempt != 1 || rc != 1 )) ||
            ! python3 -I "$stage/clock_guard.py" interrupted "$group" <"$trial"; then break; fi
        # Only the final attempt contributes evidence. Preserve the entire
        # interrupted run with prefixed lines and separately store its images.
        if [[ $group = desktop ]]; then
            as_user /bin/sh -c 'if [ -d "$1/screens" ]; then mv -T -- "$1/screens" "$1/first-attempt"; fi' _ "$report" || break
        fi
        sed 's/^/PREVIOUS /' "$trial" >>checks.log
        printf 'REPLAY %s scheduling-pause\n' "$group" >>checks.log
        printf '  Повторяю всю группу после паузы ВМ. Первая попытка сохранена в checks.log.\n'
    done
    cat "$trial" >>checks.log
    if (( rc != 0 )) || ! grep -Eq "^GROUP $group PASS [1-9][0-9]*$" "$trial"; then
        printf 'FAIL Группа %s не завершилась успешно (код %s).\n' "$group" "$rc" | tee -a checks.log >&2
        lab_rc=1
        groups_failed+=("$group")
    else
        printf '  Группа %s прошла проверку.\n' "$group"
    fi
    printf 'END %s %d\n' "$group" "$rc" >>checks.log
}
run_group desktop 960 '1/5  Окно, значок, уведомления, X11 и Wayland'
run_group client 690 '2/5  Профили, задержка и переход на резервный сервер'
run_group protocols 840 '3/5  Протоколы и раздельная маршрутизация'
run_group resume 510 '4/5  Восстановление после закрытия клиента и аварии службы'
run_group faults 540 '5/5  Обрывы, аварии движка, смена сети и утечки DNS'
echo '[5/5] Проверяю исходную сеть виртуальной машины и составляю отчёт'
step=cleanup
cleanup_rc=0
cleanup_error() {
    cleanup_rc=1
    printf 'FAIL %s\n' "$*" | tee -a checks.log >&2
}
: > vm-finish
network_rc=0
wait "$vm_pid" || network_rc=$?
vm_pid=''
cat vm-network.log >> checks.log
if (( network_rc != 0 )) || ! grep -q '^VM_NETWORK {.*"status":"verified"' vm-network.log; then
    cleanup_error 'Не удалось подтвердить состояние основной сети ВМ. Проверьте раздел «Сеть виртуальной машины» в отчёте.'
fi
if [[ -e /sys/class/net/Splitway-Rules || -e /sys/class/net/sw-vpn0 ]]; then
    cleanup_error 'После проверки в основной сети ВМ остался интерфейс SplitWay.'
else
    pass 'No SplitWay interfaces in the VM after lab'
fi
if probe; then
    pass 'Installed service ready after lab'
else
    cleanup_error 'Установленная служба SplitWay не подтвердила готовность после проверки.'
fi
if final_security=$(security_state) && [[ "$final_security" = "$initial_security" ]]; then
    pass 'AppArmor and kernel namespace restrictions stayed unchanged'
else
    cleanup_error 'За время проверки изменились системные настройки безопасности.'
fi
if (( cleanup_rc != 0 )); then exit 1; fi
pass 'VM network and service verified after lab'
step=lab
can_show=1
if (( lab_rc != 0 )); then
    die "Не прошли проверки в группах  ${groups_failed[*]}. См. checks.log."
fi
grep -q '^PASS GUI window stayed responsive' checks.log || die 'Нет результата проверки интерфейса.'
grep -q '^--- PASS: TestUbuntuClient ' checks.log || die 'Нет результата проверки клиента.'
if grep -Eq '^FAIL|^--- (FAIL|SKIP)|^Traceback ' checks.log; then die 'Одна из проверок не завершилась успешно.'; fi
step=report
