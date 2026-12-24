#!/bin/bash
# Called only by the Ubuntu bundle, inside new mount, PID and network namespaces.
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin LC_ALL=C.UTF-8
umask 077
[[ $$ = 1 && $EUID = 0 && $(readlink /proc/self/ns/net) != "$1" && $(readlink /proc/self/ns/mnt) != "$2" ]] || exit 77
cd "$(dirname "$0")"
if [[ ${SW_TRIAL:-1} = 2 ]]; then
    # Keep both ends of a retried lab session on one allowed vCPU. No
    # host affinity, scheduler, clock or kernel settings are modified.
    cpu=$(python3 -I -c 'import os;print(min(os.sched_getaffinity(0)))')
    taskset -pc "$cpu" "$$" >/dev/null
fi
mount --make-rprivate /
mount -t sysfs -o ro,nosuid,nodev,noexec sysfs /sys
mount -t tmpfs -o size=768M,mode=755,nosuid,nodev tmpfs /run
mount -t tmpfs -o size=400M,mode=1777,nosuid,nodev tmpfs /tmp
mount -t tmpfs -o size=32M,mode=755,nosuid,nodev tmpfs /opt
ip link set lo up
[[ $(ls /sys/class/net) = lo ]]
mkdir -m 755 /run/{dbus,systemd,netns,splitway}
mkdir -m 755 /run/systemd/resolve
chown systemd-resolve:systemd-resolve /run/systemd/resolve
chmod 700 /run/splitway
# Private copies prevent lab trust anchors and stub DNS from reaching the VM.
# Redirect the stock proxy delay probe to our ephemeral HTTPS endpoint.
printf '127.0.0.1 localhost\n::1 localhost ip6-localhost\n192.0.2.10 www.gstatic.com feed.test\n10.77.0.2 relay.test\n' > /run/hosts
chmod 644 /run/hosts
mount --bind /run/hosts /etc/hosts
cp -a /etc/ssl/certs /run/certs
mount --bind /run/certs /etc/ssl/certs
if [[ ! -L /etc/resolv.conf ]]; then
    echo 'nameserver 127.0.0.53' > /run/lab-resolv.conf
    chmod 644 /run/lab-resolv.conf
    mount --bind /run/lab-resolv.conf /etc/resolv.conf
else
    [[ $(readlink -m /etc/resolv.conf) = /run/systemd/resolve/stub-resolv.conf ]] || { echo 'Expected Ubuntu stub resolver'; exit 77; }
fi
unset DBUS_SESSION_BUS_ADDRESS DBUS_SYSTEM_BUS_ADDRESS DISPLAY XAUTHORITY XDG_RUNTIME_DIR WAYLAND_DISPLAY
unset http_proxy https_proxy all_proxy no_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY
unset LOCALDOMAIN RES_OPTIONS HOSTALIASES SYSTEMD_BUS_ADDRESS DBUS_STARTER_ADDRESS DBUS_STARTER_BUS_TYPE
export HOME=/run GOMAXPROCS=2 SYSTEMD_COLORS=0
# Inside this private VM namespace the desktop's mDNS, local NSS daemons,
# VPN plug-ins and directory services are absent. Resolve the controlled
# fixture hosts through the private hosts file and resolved stub only.
sed 's/^hosts:.*/hosts: files dns/' /etc/nsswitch.conf >/run/qa-nsswitch
chmod 644 /run/qa-nsswitch
mount --bind /run/qa-nsswitch /etc/nsswitch.conf
dbus-daemon --system --fork --nopidfile
/usr/lib/systemd/systemd-resolved > /run/resolver.log 2>&1 &
resolver=$!
for i in {1..100}; do
    if [[ -s /etc/resolv.conf ]] && resolvectl dns >/dev/null 2>&1; then break; fi
    if ! kill -0 "$resolver" 2>/dev/null; then cat /run/resolver.log; exit 1; fi
    sleep .1
done
resolvectl dns
test -s /etc/resolv.conf
echo 'PASS private network, private trust store and private systemd-resolved'
# Separate observer so changes to the test process's effective UID and
# supplementary groups never race a Python thread. No system identifiers.
python3 -I -u - "$3" <<'PY' &
import os,signal,sys,time
from pathlib import Path
done=False
def finish(*_):
    global done
    done=True
signal.signal(signal.SIGTERM,finish)
def available():
    try:
        for line in Path("/proc/meminfo").read_text().splitlines():
            if line.startswith("MemAvailable:"):
                return int(line.split()[1])//1024
    except (OSError,ValueError,IndexError):
        pass
    return -1
def pressure():
    out={}
    for kind in ("cpu","memory","io"):
        try:
            row=Path("/proc/pressure",kind).read_text().splitlines()[0]
            out[kind]=int(row.split("total=")[1])
        except (OSError,ValueError,IndexError):
            pass
    return out
start=prev=time.monotonic()
clock=time.clock_gettime(time.CLOCK_BOOTTIME)-start
floor=available()
initial=pressure()
pause=0
gap_count=0
gap_seconds=0
next_memory=start+1
# Private tmpfs, root-owned. The desktop account may read timestamps only.
ledger=open("/run/qa-pauses","x",encoding="ascii")
os.fchmod(ledger.fileno(),0o644)
while not done and os.getppid()==1:
    time.sleep(.1)
    now=time.monotonic()
    pause=max(pause,now-prev-.1)
    if now-prev>5:
        gap_count+=1
        gap_seconds+=now-prev-.1
        print(prev+.1,now,file=ledger,flush=True)
        sys.stdout.write(f"DIAG {sys.argv[1]} scheduling gap seconds {now-prev:.1f}\n")
    prev=now
    if now>=next_memory:
        floor=min(floor,available())
        next_memory=now+1
ledger.close()
taken=max(.001,time.monotonic()-start)
suspended=max(0,time.clock_gettime(time.CLOCK_BOOTTIME)-time.monotonic()-clock)
fields=dict(seconds=round(taken),cores=len(os.sched_getaffinity(0)),min_memory_mib=floor,
            pauses=gap_count,paused_ms=round(1000*gap_seconds),
            max_pause_ms=round(1000*pause),suspended_ms=round(1000*suspended))
for kind,end in pressure().items():
    if kind in initial:
        fields[kind+"_pressure_pct"]=max(0,round((end-initial[kind])/(10000*taken)))
sys.stdout.write("METRICS "+sys.argv[1]+" "+" ".join(f"{key}={value}" for key,value in fields.items())+"\n")
PY
observer=$!
rc=0
python3 -I -u network.py "$3" || rc=$?
kill -TERM "$observer" 2>/dev/null || true
wait "$observer" || true
exit "$rc"
