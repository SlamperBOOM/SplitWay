"""Local-only QA report rendered by the desktop account, with no external assets."""
import html
import io
import json
import os
import platform
import re
import sys
import time
from pathlib import Path

PROXIES = [
    "VLESS TLS TCP", "VLESS TLS WebSocket", "VLESS TLS gRPC", "VLESS TLS HTTP/2",
    "VLESS Reality Vision", "VMess", "Trojan", "Shadowsocks aes-256-gcm",
    "Shadowsocks 2022-blake3-aes-256-gcm", "Hysteria2 QUIC", "Hysteria2 hy2://",
    "VMess WebSocket", "Trojan WebSocket", "Shadowsocks aes-128-gcm", "Shadowsocks aes-192-gcm",
    "Shadowsocks chacha20-ietf-poly1305", "Shadowsocks xchacha20-ietf-poly1305",
    "Shadowsocks 2022-blake3-aes-128-gcm", "Shadowsocks 2022-blake3-chacha20-poly1305",
]
PROFILES=PROXIES+["WireGuard","AmneziaWG 3.1","Amnezia vpn://","OpenVPN","OpenVPN TCP tls-crypt"]
SHOTS = {
    "01-status":"Статус до подключения", "02-connected":"Активный туннель",
    "03-profiles":"Профили", "04-rules":"Правила",
    "05-settings":"Настройки", "06-help":"Справка",
    "07-startup":"Автозапуск и автоматическое подключение",
    "08-settings-ru":"Настройки на русском", "09-status-ru":"Статус на русском",
    "10-profiles-ru":"Профили на русском", "11-rules-ru":"Правила на русском",
    "12-import-ru":"Импорт профиля", "13-file-ru":"Импорт из файла",
    "15-wayland-ru":"Статус на Wayland",
    "14-imported-ru":"Профили из буфера обмена и файла",
}
VM_SCENARIO = "Сеть ВМ, служба и настройки защиты после проверки"
SCENARIOS={
    "Импорт профилей из буфера обмена и файла":[
        "GUI profile import dialog", "GUI imported a new profile from the real desktop clipboard",
        "GUI profile dialog reopened", "GUI file import dialog", "GUI native chooser path verified",
        "GUI native chooser accepted the file", "GUI imported WireGuard through the native file chooser"],
    "Задержка при подключении и для резервного сервера":["inactive proxy HTTPS delay and native ICMP median","active tunnel latency and independent backup probe"],
    "Возврат к основному профилю и ручное отключение":["backup still protected after primary restoration","profile switch restores original routing","desktop disconnect cleanly releases lock","manual disconnect releases protection"],
    "Название, значок и отправитель уведомлений":["Desktop launcher, name and icon match GTK identity","GUI GNOME resolves SplitWay launcher and icon","GUI installed PNG icon","GUI X11 class and title","GUI X11 launcher matches running process","GUI Wayland app_id matches launcher","desktop and update notification identity","independent desktop and notification flows"],
    "Встроенные движки без установки сторонних VPN-приложений":["Private OpenVPN engine, no system VPN packages added"],
    "Запуск службы и проверка прав пользователя":["Systemd socket activation, peer identity and non-root IPC","ordinary user has authenticated service access"],
    "Защита настроек и проверка обновлений":["Secret Service reopens two profiles","profile document does not reveal transport options","Installed update helper rejects unauthenticated input"],
    "Изменение правил без разрыва туннеля":["live app edit changes only selected program","whitelist edits preserve TUN identity and guard","desktop applies edits without a reconnect"],
    "Переход на резервный профиль":["automatic failover after primary outage","fallback uses its own policy","unresolved switch keeps verified VPN and original route","protected switch resolves a new relay before closing VPN DNS"],
    "Блокировка IPv4, IPv6 и DNS при потере сервера":["no IPv4 fallback expected=blocked observed=blocked","no IPv6 fallback expected=blocked observed=blocked","no physical DNS after failure"],
    "Аварийное завершение клиента, движка и службы":["no traffic after client crash expected=blocked observed=blocked","hard engine crash leaves filter armed","hard daemon crash kept protection","lock owner preserved across daemon crash"],
    "Защита при конфликте правил маршрутизации IPv4 и IPv6":[
        "route conflict prevented unsafe disconnect","foreign and detached rules intact for both families",
        "no traffic during route conflict expected=blocked observed=blocked",
        "restart preserved conflicting rules and protection","conflict cannot transfer lock ownership",
        "only verified detached rules reclaimed after conflict","owner released guard after verified recovery"],
    "Прямой выход при выключенной защите":["direct fallback with protection off expected=10.77.0.1 observed=10.77.0.1"],
    "Смена сети и контроль утечек DNS":["protected tunnel after network switch","no physical DNS on either network","observer detected a direct DNS-port packet after unlock","conflicting DNS route triggers protection"],
    "Трей, уведомления и автозапуск":["GUI primary split path before tray switch","GUI tray switched to backup",
         "GUI tray disconnect removed the tunnel","GUI desktop connection notification","GUI desktop disconnection notification",
         "GUI autostart launcher created","GUI connect on start saved on","GUI automatic VPN on desktop sign-in",
         "GUI autostart left window hidden","GUI disabling autostart removed the launcher","GUI connect on start saved off"],
    "Изоляция интерфейса в X11 и Wayland":["GUI confined WebKit renderer without effective capabilities","GUI Wayland WebKit sandbox","GUI Wayland status screen rendered"],
    VM_SCENARIO:[
        "cleanup", "AppArmor and kernel namespace restrictions stayed unchanged",
        "No SplitWay interfaces in the VM after lab", "Installed service ready after lab",
        "VM network and service verified after lab"],
}

SUITES = {
    "TestResolvedStartupStates":"Ожидание публикации DNS и отказ при конфликте",
    "TestSessionHeartbeatAfterPause":"Подтверждение связи со службой после паузы",
    "TestStartupReadDeadline":"Повторная проверка маршрутов после паузы",
    "TestFirewallInterruptedRelease":"Проверка владельца и правил после прерывания отключения",
    "TestLatencyAfterMissedDeadline":"Повторный замер после паузы и отказ недоступного сервера",
    "TestUbuntuNativeQR":"Подписка по HTTPS и чтение QR-кода с экрана",
    "TestFirewallReleaseOnlyOwnedTable":"Проверка владельца сетевой защиты",
    "TestLinuxAppConfig":"Правила для программ в установленном движке",
    "TestKillSwitchRequiresExplicitRelease":"Блокировка трафика до явного отключения",
    "TestProtectedStopRequiresConfirmation":"Клиент сохраняет блокировку, пока служба не подтвердит отключение",
    "TestKeyringLookupAfterPause":"Повтор чтения из связки ключей после паузы и отказ при запрете доступа",
    "TestProfileSecretBoundary":"Отказ в доступе к профилю и восстановление повреждённого файла из копии",
    "TestProtectedRelayResolution":"Смена профиля через действующий туннель и отказ при блокировке связки ключей",
    "TestRefuseUntrustedCommands":"Проверка команд для службы",
    "TestUbuntuPortal":"Открытие страниц проекта и обновлений через портал рабочего стола",
    "TestUbuntuBindings":"Все команды общего интерфейса и их аргументы",
    "TestServiceActivation":"Запуск службы, проверка ответа и отказ в доступе",
    "TestUbuntuClient":"Связка ключей, подключение, защита и резервный профиль",
    "TestUbuntuSamples":"Импорт и повторное чтение всех типов профилей",
    "TestUbuntuDelay":"Замер задержки через прокси и ICMP",
    "TestDesktopBackupAndClipboard":"Буфер обмена, QR-код и зашифрованная резервная копия",
    "TestDesktopPresetAndRuleExchange":"Готовые списки и обмен правилами",
    "TestDesktopSubscriptionTransportChecks":"Сохранение рабочих профилей при несовместимых параметрах TLS",
    "TestDesktopSubscriptionAndShare":"Подписки и передача профилей",
    "TestSignedUpdateEnvelope":"Проверка подписи, длины и содержимого обновления",
    "TestDebianUpgradeRules":"Проверка имени и архитектуры пакета, запрет отката",
    "TestDesktopSignedLinuxRelease":"Подпись пакета, отмена и восстановление загрузки",
    "TestSettingsAndAutostart":"Настройки и автозапуск",
    "TestPreviewMigrationAndLockedRecovery":"Миграция профилей и заблокированное хранилище",
}

GROUPS={
    "desktop":"Окно, значок и уведомления",
    "client":"Клиент и резервный сервер",
    "protocols":"Протоколы и маршруты",
    "resume":"Восстановление соединения",
    "faults":"Аварии и смена сети",
}
MIN_CHECKS={"desktop":8,"client":14,"protocols":284,"resume":49,"faults":70}
MIN_BLOCKS={"protocols":5,"resume":3,"faults":7}
CLIENT_CASES=("contracts","delay","switch","presets")
REQUIRED_CASES={
    "TestKillSwitchRequiresExplicitRelease":("cleanup","cleanup-reload"),
    "TestProtectedStopRequiresConfirmation":("disconnect","firewall","switch","switch-closed","closed","malformed"),
    "TestKeyringLookupAfterPause":("normal","resume","bounded","timeout","denied","store","clear"),
    "TestProfileSecretBoundary":("refused","corrupt"),
    "TestProtectedRelayResolution":("locked",),
}

def measurements(body,label):
    rows=re.findall(r"^"+label+r" (.*)$",body,re.M)
    if not rows:
        return {}
    return {k:int(v) for k,v in re.findall(r"\b([a-z_]+)=(-?\d{1,12})\b",rows[-1])}

def results(log):
    sections={}
    for key in GROUPS:
        segment=log.partition("START "+key+"\n")[2]
        body,end,after=segment.partition("\nEND "+key+" ")
        code=after.split("\n",1)[0] if end else ""
        count=re.findall(r"^GROUP "+key+r" (PASS|PARTIAL) (\d+)$",body,re.M)
        passed=(code=="0" and len(count)==1 and count[0][0]=="PASS" and
                int(count[0][1])>0 and not re.search(r"^(FAIL|--- (FAIL|SKIP)|Traceback )",body,re.M))
        state="PASS" if passed else ("FAIL" if segment else "NOT_RUN")
        retries=re.findall(r"^RETRY (.*)$",body,re.M)
        receipts=re.findall(r"^RECEIPTS "+key+r" confirmed blocks (\d{1,5})$",body,re.M)
        blocked=len(re.findall(r"^PASS .+ expected=blocked observed=blocked$",body,re.M))
        # A protected reconnect also probes IPv4 and IPv6 immediately before each retry.
        extra=2*len(retries) if key=="resume" else 0
        confirmed=blocked+extra if receipts==[str(blocked+extra)] else 0
        metrics=measurements(body,"METRICS "+key)
        outside=measurements(body,"OUTER "+key)
        replays=re.findall(r"^REPLAY "+key+r" scheduling-pause$",body,re.M)
        resampled=re.findall(r"^RESAMPLED "+key+r" (\d{1,6})$",body,re.M)
        restarted=re.findall(r"^RESTARTED "+key+r" (\d{1,6})$",body,re.M)
        pauses=[{"operation":label,"milliseconds":int(ms)}
                for label,ms in re.findall(r"^PAUSE ([a-z-]+) (\d{1,7})$",body,re.M)]
        detail=""
        if state=="FAIL":
            errors=[line[:300] for line in body.splitlines() if
                    re.match(r"^(?:FAIL |--- (?:FAIL|SKIP)|panic:|\w+Error: |TIMEOUT |\s+\w+\.go:\d+: )",line)]
            tray=[s for s in body.splitlines() if s.startswith(("DIAG tray startup ","DIAG tray switch "))]
            detail="\n".join(dict.fromkeys(errors[:12]+tray[-5:]+body.splitlines()[-24:]))
            if code=="124":
                detail+="\nПревышено время ожидания группы."
        sections[key]={"status":state,"checks":int(count[-1][1]) if count else 0,
                       "confirmed_blocks":confirmed,
                       "policy_restarts":sum(map(int,restarted)),
                       "exit":code,"retries":retries,"detail":detail,"metrics":metrics,
                       "outside":outside,"resampled":sum(map(int,resampled)),"pause_adjustments":pauses,
                       "replayed":bool(replays),"first_attempt":measurements(body,"PREVIOUS METRICS "+key),
                       "first_outside":measurements(body,"PREVIOUS OUTER "+key)}
    return sections

def pauses(groups):
    # One heartbeat per attempt. Several concurrent deadlines and the
    # outer observer can all report the same gap.
    attempts=[row[key] for row in groups.values() for key in ("first_attempt","metrics")]
    return {key:sum(attempt.get(key,0) for attempt in attempts) for key in ("pauses","paused_ms")}

def tray_verified(log):
    # A stale menu, a missing click or a successful previous run is insufficient.
    markers=["PASS GUI primary split path before tray switch","PASS GUI tray action available Backup",
             "DIAG tray switch backup tun=1 path=vpn","PASS GUI tray switched to backup",
             "PASS GUI tray disconnect removed the tunnel"]
    body=log.partition("START desktop\n")[2].partition("\nEND desktop ")[0]
    return [line for line in body.splitlines() if line in markers]==markers

def coverage(log,groups,tests):
    missing=[]
    for group,minimum in MIN_CHECKS.items():
        if groups[group]["status"]!="PASS" or groups[group]["checks"]<minimum:
            missing.append(group)
    for group,minimum in MIN_BLOCKS.items():
        if groups[group]["confirmed_blocks"]<minimum:
            missing.append(group+" route receipts")
    if len(set(tests))<62:
        missing.append("incomplete test suite")
    # An aggregate PASS alone does not prove that the Linux binaries ran
    # each failure path. Only count the current attempt's subtest receipts.
    subtests=re.findall(r"^[ \t]+--- PASS: (\w+/[\w-]+) ",log,re.M)
    for suite,cases in REQUIRED_CASES.items():
        for case in cases:
            name=suite+"/"+case
            if subtests.count(name)!=1:
                missing.append(name)
    if not tray_verified(log):
        missing.append("tray switch traffic")
    for case in CLIENT_CASES:
        if re.findall(r"^CLIENT "+case+r" (\w+)$",log,re.M)!=["begin","complete"]:
            missing.append("client "+case)
    if re.search(r"^(?:FAIL|[ \t]*--- (?:FAIL|SKIP)|Traceback |panic:|TIMEOUT )",log,re.M):
        missing.append("failed check")
    return missing

VM_PARTS = {
    "routes-6": "маршруты IPv6", "routes-4": "маршруты IPv4",
    "rules-6": "правила IPv6", "rules-4": "правила IPv4",
    "firewall": "таблицы сетевого экрана", "dns": "серверы DNS", "domains": "домены DNS",
    "resolver": "файл resolv.conf", "interfaces": "сетевые интерфейсы",
    "interfaces-resolver": "интерфейсы и файл resolv.conf", "unstable-baseline": "исходная сеть ВМ",
}
VM_FIELDS = {
    "gateway": "шлюз", "dev": "интерфейс", "metric": "метрика", "protocol": "источник",
    "pref": "приоритет", "table": "таблица", "flags": "флаги", "type": "тип",
    "expires": "ограничение срока действия", "nhid": "идентификатор следующего узла",
    "nexthops": "следующие узлы",
}


def vm_network(log):
    """Treat a missing, contradictory or duplicated final measurement as incomplete."""
    lines = re.findall(r"^VM_NETWORK (.*)$", log, re.M)
    if not lines:
        return {"status": "missing"}
    try:
        data = json.loads(lines[0])
        if len(lines) != 1 or not isinstance(data, dict):
            raise ValueError()
        if data["status"] == "unavailable":
            component = data.get("component")
            return {"status": "unavailable", "component": component if component in VM_PARTS else "observer"}
        if data["status"] not in ("verified", "changed", "unstable"):
            raise ValueError()
        verified = data["status"] == "verified"
        if type(data["events_incomplete"]) is not bool:
            raise ValueError()
        if not (type(data["baseline_attempts"]) is int and type(data["attempts"]) is int and
                2 <= data["baseline_attempts"] <= 6 and 1 <= data["attempts"] <= 10):
            raise ValueError()
        if any(not isinstance(data[k], list) or not all(item in VM_PARTS for item in data[k])
               for k in ("changed", "observed")):
            raise ValueError()
        if verified and (data["attempts"] < 2 or data["changed"] or set(data["observed"]) - {"routes-6"} or
                         (data["observed"] and data["attempts"] < 3) or
                         not re.search(r"^END faults \d+$", log.partition("VM_NETWORK ")[0], re.M)):
            raise ValueError()
        for name in ("routes-4", "routes-6"):
            row = data["routes"][name]
            keys = ("before", "after", "added", "removed", "expired", "collected", "networkd", "missing_ra", "untimed_ra")
            if not all(type(row[k]) is int and row[k] >= 0 for k in keys):
                raise ValueError()
            if (not 0 <= row["networkd"] <= row["collected"] <= row["expired"] <= row["before"] or
                    not 0 <= row["untimed_ra"] <= row["missing_ra"] <= row["removed"] or
                    (data["events_incomplete"] and row["collected"]) or
                    (name == "routes-4" and (row["expired"] or row["missing_ra"])) or
                    row["before"] + row["added"] - row["removed"] - row["collected"] != row["after"] or
                    not isinstance(row["fields"], list) or not all(k in VM_FIELDS for k in row["fields"]) or
                    verified and (row["added"] or row["removed"] or row["fields"])):
                raise ValueError()
        return data
    except (ValueError, KeyError, TypeError):
        return {"status": "invalid"}


def describe_network(data):
    state = data["status"]
    if state == "missing":
        return "Нет итогового замера сети ВМ."
    if state == "invalid":
        return "Данные проверки сети ВМ неполны или противоречат друг другу."
    if state == "unavailable":
        part = VM_PARTS.get(data.get("component"), "сеть ВМ")
        return "Не удалось проверить " + part + "."
    parts = []
    if state == "verified":
        parts.append("В двух итоговых замерах правила маршрутизации, интерфейсы, DNS и таблицы сетевого экрана совпали с исходными.")
        if data["observed"]:
            parts.append("При повторной проверке данные маршрута IPv6 восстановились.")
    elif state == "unstable":
        parts.append("Сеть ВМ не успела стабилизироваться. Два последовательных замера не совпали.")
    else:
        parts.append("Обнаружены изменения в сети ВМ. Проверьте " +
                     ", ".join(VM_PARTS.get(k, "сеть") for k in data["changed"]) + ".")
    if data["events_incomplete"]:
        parts.append("Скрипт получил неполные данные об удалении маршрутов. В этом случае все исходные маршруты должны сохраниться.")
    for version in ("4", "6"):
        row = data["routes"]["routes-" + version]
        parts.append(f'Маршрутов IPv{version} по умолчанию до проверки — {row["before"]}, после — {row["after"]}.')
        if row["expired"]:
            parts.append(f'Маршрутов IPv6 с истёкшим сроком действия — {row["expired"]}. '
                         f'Из них ядро удалило {row["collected"]-row["networkd"]}, '
                         f'служба systemd-networkd — {row["networkd"]}.')
        if row["added"] or row["removed"]:
            parts.append(f'Новых маршрутов — {row["added"]}, исчезло без подтверждения причины — {row["removed"]}.')
        if row["untimed_ra"]:
            parts.append(f'Исчезло динамических маршрутов IPv6 без срока действия в данных ядра — {row["untimed_ra"]}. '
                         'Скрипт не может подтвердить истечение срока. Для успешной проверки маршрут должен восстановиться.')
        if row["missing_ra"] > row["untimed_ra"]:
            parts.append("Не удалось подтвердить, что динамический маршрут IPv6 исчез по истечении срока действия.")
        if row["fields"]:
            parts.append("Различаются параметры маршрута — " +
                         ", ".join(VM_FIELDS.get(f, "другое") for f in row["fields"]) + ".")
    return " ".join(parts)


def valid_screen(path):
    # A solid 960x720 PNG easily exceeds the old 1 KB size threshold.
    # Decode as the desktop user, and only after checking format and size.
    try:
        from PIL import Image
        if path.is_symlink() or not path.is_file() or not 1000 < path.stat().st_size <= 4 << 20:
            return False
        data = path.read_bytes()
        with Image.open(io.BytesIO(data), formats=["PNG"]) as image:
            if image.size != (960, 720) or image.mode != "RGB" or image.n_frames != 1:
                return False
            image.verify()
        with Image.open(io.BytesIO(data), formats=["PNG"]) as image:
            grey = image.convert("L")
            lo, hi = grey.getextrema()
            return hi - lo >= 32 and 960 * 720 - max(grey.histogram()) > 4100
    except Exception:
        # A missing decoder, truncated stream or bad checksum is a failed
        # image check, not a reason to lose the rest of the report.
        return False


def main(log):
    assert os.geteuid()>0
    root,rc,version,started,step=sys.argv[1:]
    root=Path(root)
    passed=[s[5:] for s in log.splitlines() if s.startswith("PASS ")]
    tests=re.findall(r"^--- PASS: (\w+) ", log, re.M)
    groups=results(log)
    gaps=pauses(groups)
    network=sum(row["checks"] for row in groups.values())
    retries=[item for row in groups.values() for item in row["retries"]]
    ubuntu=platform.freedesktop_os_release().get("VERSION_ID", "")
    duration=int(time.time())-int(started)
    packages=re.search(r"^PREINSTALLED ([a-z0-9,-]+)$",log,re.M)
    present=packages.group(1).split(",") if packages and packages.group(1)!="none" else []
    timing=re.search(r"^TIMING hypervisor=([a-z0-9_-]+) clock=([A-Za-z0-9_-]+)$",log,re.M)
    evidence={}
    for name in PROFILES:
        checks=["VPN path expected=", "per-application exception expected=", "private LAN expected=",
                "resolver through tunnel", "no physical DNS", "clean disconnect","connection latency"]
        if name in PROXIES:
            checks.append("nonzero VPN counters")
        evidence[name]=[any(line.startswith(name+" "+key) for line in passed) for key in checks]
    screens=[]
    invalid_screens=[]
    for p in sorted((root/"screens").glob("*.png")):
        if not re.fullmatch(r"[a-z0-9-]+",p.stem):
            continue
        if valid_screen(p):
            screens.append(p.stem)
        elif p.stem in SHOTS:
            invalid_screens.append(p.stem)
    if invalid_screens:
        log+="\nFAIL Пустые или повреждённые снимки  "+", ".join(invalid_screens)+"\n"
    missing=[k for k in SHOTS if k not in screens]+[t for t in SUITES if t not in tests]
    missing+=[k for k,v in evidence.items() if not all(v)]
    for label in ("GUI keyboard tab navigation","GUI opened 03-profiles","GUI opened 04-rules","GUI opened 05-settings",
                  "GUI opened 09-status-ru","GUI opened 10-profiles-ru","GUI opened 11-rules-ru",
                  "GUI opened settings after restore","GUI opened profiles before import",
                  "GUI Wayland status screen rendered","GUI Wayland WebKit sandbox","GUI confined WebKit renderer without effective capabilities","GUI native QR decoded and closed with Escape","GUI imported a new profile from the real desktop clipboard",
                  "slow desktop notification acknowledged without duplicates",
                  "GUI imported WireGuard through the native file chooser","invalid OpenVPN credentials rejected privately",
                  "platform-tests unprivileged contracts","daemon-tests unprivileged contracts","update-tests unprivileged contracts"):
        if label not in passed:
            missing.append(label)
    scenarios={key:all(item in passed for item in expected) for key,expected in SCENARIOS.items()}
    vm=vm_network(log)
    if vm["status"] != "verified":
        scenarios[VM_SCENARIO]=False
    if "15-wayland-ru" not in screens:
        scenarios["Изоляция интерфейса в X11 и Wayland"]=False
    for key,ok in scenarios.items():
        if not ok:
            missing.append(key)
    missing+=coverage(log,groups,tests)
    ok=rc=="0" and not missing
    if missing and rc=="0":
        log+="\nFAIL Нет обязательных результатов  "+", ".join(missing)+"\n"
        print(log.splitlines()[-1],file=sys.stderr)
    info={"status":"PASS" if ok else "FAIL","version":version,"kernel":platform.release(),
          "ubuntu":ubuntu,"scenarios":scenarios,"architecture":platform.machine(),"stage":step,"seconds":duration,
          "revision":"qa8","groups":groups,"network":network,"vm_network":vm,"passed":passed,"tests":tests,**gaps,
          "qr_renewed":"RENEW desktop qr-expired" in log.splitlines(),
          "hypervisor":timing[1] if timing else None,"clocksource":timing[2] if timing else None,
          "preinstalled":present,
          "profiles":{k:all(v) for k,v in evidence.items()},"screens":screens,
          "invalid_screens":invalid_screens,"missing":missing}
    (root/"result.json").write_text(json.dumps(info,ensure_ascii=False,indent=2)+"\n")
    (root/"checks.log").write_text(log)
    h=html.escape
    def mark(state):
        return '<strong class="ok">✓</strong>' if state else '<strong class="bad">—</strong>'
    status="Автоматические проверки пройдены" if ok else "Проверка не завершена"
    if not ok and step in ("baseline", "cleanup") and vm["status"] != "verified":
        status="Проверка сети ВМ не прошла"
    rows=[]
    for name,checks in evidence.items():
        cells=[mark(checks[0]),mark(checks[1] and checks[2]),mark(checks[3] and checks[4]),mark(checks[6]),
               mark(checks[7]) if name in PROXIES else "—",mark(checks[5])]
        rows.append(f"<tr><th>{h(name)}</th>"+"".join("<td>"+c+"</td>" for c in cells)+"</tr>")
    gallery=[]
    for stem in screens:
        src="screens/"+stem+".png"
        label=h(SHOTS.get(stem,stem))
        gallery.append(f'<figure><a href="{src}"><img alt="{label}" src="{src}"></a><figcaption>{label}</figcaption></figure>')
    scenarios_html="".join(f"<li>{mark(ok)} {h(key)}</li>" for key,ok in scenarios.items())
    suites="".join(f"<li>{mark(t in tests)} {h(label)}</li>" for t,label in SUITES.items())
    rows_by_group=[]
    problems=[]
    for key,row in groups.items():
        name=h(GROUPS[key])
        state=row["status"]
        label={"PASS":"пройдено","FAIL":"ошибка","NOT_RUN":"не запускалось"}[state]
        if row["replayed"]:
            previous=row["first_attempt"].get("max_pause_ms",0)
            label+=f' · повтор всей группы после паузы {previous/1000:.1f} с'
        if row["resampled"]:
            label+=f' · повторных проверок сети при запуске VPN {row["resampled"]}'
        if row["confirmed_blocks"]:
            label+=f' · подтверждённых блокировок — {row["confirmed_blocks"]}'
        if row["policy_restarts"]:
            label+=f' · перезапусков движка после сбоя настройки DNS — {row["policy_restarts"]}'
        m=row["metrics"]
        if "seconds" in m:
            label+=f' · {m["seconds"]} с'
        if m.get("pauses",0)>0:
            label+=f' · пауз дольше 5 с — {m["pauses"]}, суммарно {m["paused_ms"]/1000:.1f} с'
        if m.get("min_memory_mib",-1)>=0:
            label+=f' · минимум доступной памяти {m["min_memory_mib"]} МиБ'
        if m.get("max_pause_ms",0)>=4000:
            label+=f' · задержка в тесте {m["max_pause_ms"]/1000:.1f} с'
        if row["outside"].get("max_pause_ms",0)>=4000:
            label+=f' · задержка вне теста {row["outside"]["max_pause_ms"]/1000:.1f} с'
        if m.get("suspended_ms",0)>=1000:
            label+=f' · время в режиме сна {m["suspended_ms"]/1000:.1f} с'
        rows_by_group.append(f"<li>{mark(state=='PASS')} {name} · {label}</li>")
        if row["detail"]:
            problems.append(f"<h3>{name}</h3><pre>{h(row['detail'])}</pre>")
    detail="<h2>Итоги по группам</h2><ul>"+"".join(rows_by_group)+"</ul>"
    if vm["status"] != "missing" or step in ("baseline", "cleanup", "report"):
        description=describe_network(vm)
        print(description)
        detail+="<h2>Сеть виртуальной машины</h2><p>"+h(description)+"</p>"
    if gaps["pauses"]:
        minutes,seconds=divmod(round(gaps["paused_ms"]/1000),60)
        summary=f'Пауз дольше 5 с за все попытки — {gaps["pauses"]}. Общая длительность — {minutes} мин {seconds} с.'
        print(summary)
        detail+=f"<p>{summary} Во время этих пауз контрольный процесс не получал процессорное время. Паузы входят в общую длительность проверки.</p>"
    if any(row["pause_adjustments"] for row in groups.values()):
        detail+="<p>Скрипт учёл паузы при ожидании ответа. Для успешного результата по-прежнему нужны все подтверждения.</p>"
    if info["qr_renewed"]:
        detail+="<p>За время паузы истёк срок показа тестового QR-кода. Скрипт запросил новый код и повторил проверку. Первая попытка отмечена в журнале словами PREVIOUS QR.</p>"
    for kind,elapsed in re.findall(r"^LOCK released (dpkg|lists) (\d+)$",log,re.M):
        manager="dpkg" if kind=="dpkg" else "APT"
        detail+=f"<p>Скрипт дождался, пока {manager} освободит базу пакетов. Ожидание заняло {elapsed} с.</p>"
    if "DIAG GUI window hidden or absent, no failure screenshot" in log.splitlines():
        detail+="<p>В момент ошибки окно SplitWay не было видно. Состояние трея и маршрута записано в журнале, если переключение началось.</p>"
    if any(row["replayed"] for row in groups.values()):
        detail+="<p>После паузы скрипт повторил прерванные группы в новой сети. В итог вошла только последняя попытка. Строки первой попытки отмечены в checks.log словом PREVIOUS.</p>"
    if "Private OpenVPN engine, no system VPN packages added" in passed:
        detail+="<p>OpenVPN входит в пакет SplitWay. Отдельные пакеты OpenVPN и WireGuard при установке не добавлялись.</p>"
        if present:
            detail+="<p>До запуска в системе уже были установлены "+h(", ".join(present))+". Скрипт оставил их без изменений.</p>"
    if retries:
        detail+="<p>Потребовалось повторное подключение при включённой защите.</p><pre>"+h("\n".join(retries))+"</pre>"
    if not ok:
        detail+="<h2>Почему проверка не прошла</h2>"
        if invalid_screens:
            detail+="<p>Пустые или повреждённые снимки — "+h(", ".join(invalid_screens))+".</p>"
        detail+="".join(problems) or "<pre>"+h("\n".join(log.splitlines()[-18:]))+"</pre>"
    gallery_hint=("Откройте снимок в полном размере. Проверьте читаемость подписей, размеры кнопок, цвета и расположение элементов. Снимки сделаны на отдельном дисплее с временными профилями."
                  if screens else "Снимков нет. Подробности запуска окна доступны в журнале проверок.")
    css="""
    :root{font:16px/1.5 system-ui,sans-serif;color:#17191a;background:#f4f4ef}
    body{margin:0}main{max-width:1090px;margin:0 auto;padding:24px}header{background:#16191a;color:white;border-bottom:5px solid #ffc400}
    h1{font-size:clamp(23px,3vw,34px);line-height:1.16;margin:.35em 0;letter-spacing:-.03em}
    .brand{font-weight:750;color:#ffc400}h2{font-size:23px;margin:1.3em 0 .45em}
    a{color:inherit;text-underline-offset:4px}p{margin:.5em 0}img{width:100%;display:block}
    .gallery{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(420px,100%),1fr));gap:16px}
    figure,table,ul,pre{background:white;border:1px solid #d5d6cd;margin:0;border-radius:6px;overflow:hidden}
    figcaption{font-weight:650;padding:9px 14px}table{width:100%;border-spacing:0;font-size:15px}
    th,td{padding:7px 12px;border-bottom:1px solid #eee;text-align:center}th:first-child{text-align:left}
    thead{background:#e8e8df}.ok{color:#097544}.bad{color:#b82818}
    ul{list-style:none;padding:14px 20px;columns:2;column-width:330px}li{break-inside:avoid;padding:4px}
    pre{padding:15px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere}
    details{margin:20px auto}summary{cursor:pointer;font-weight:650}small{color:#5d5e5a}
    """
    doc=f"""<!doctype html><html lang="ru"><head><meta charset="utf-8">
    <meta name="viewport" content="width=device-width,initial-scale=1">
    <meta http-equiv="Content-Security-Policy" content="default-src 'none';style-src 'unsafe-inline';img-src 'self' file:">
    <title>SplitWay · {info['status']}</title><style>{css}</style></head>
    <body><header><main><div class="brand">SplitWay　/　Ubuntu {h(ubuntu)}　/　{h(version)} · QA8</div>
    <h1>{h(status)}</h1>
    <p>{sum(map(all,evidence.values()))} из {len(PROFILES)} конфигураций　·　{info['network']} сетевых проверок　·　{len(tests)} тестов клиента и службы　·　{duration//60} мин {duration%60} с</p>
    </main></header><main>
    <div><a href="checks.log">Журнал проверок</a>　<a href="result.json">Результаты JSON</a></div>
    {detail}
    <h2>Визуальная приёмка</h2>
    <p>{gallery_hint}</p>
    <div class="gallery">{''.join(gallery)}</div>
    <h2>Что проверено</h2><ul>{scenarios_html}</ul>
    <h2>Соединения</h2>
    <p>Каждый сервер работал внутри изолированной сети. Скрипт проверял адрес отправителя на принимающей стороне, маршруты приложений, доступ к локальной сети и отсутствие прямых запросов DNS.</p>
    <div style="overflow:auto"><table><thead><tr><th>Конфигурация</th><th>VPN</th><th>Исключения</th><th>DNS</th><th>Задержка</th><th>Счётчики прокси</th><th>Отключение</th></tr></thead>
    <tbody>{''.join(rows)}</tbody></table></div>
    <h2>Клиент и настройки</h2><ul>{suites}</ul>
    <details><summary>Подробности проверок</summary><pre>{h(log)}</pre></details>
    <p>Скрипт оставляет установленный SplitWay и доступ вашей учётной записи к его службе. После нового входа в систему приложение можно открыть из меню Ubuntu. Временные ключи и серверы существуют только на время теста.</p>
    <p>Стенд не подключается к внешнему VPN-провайдеру и не ставит обновления из интернета. Проверки подписи используют временный тестовый ключ. На основном рабочем столе могут отличаться масштаб, шрифты, рамки окна и системный трей.</p>
    <small>Linux {h(info['kernel'])} · {h(info['architecture'])} · {time.strftime('%Y-%m-%d %H:%M %Z')}</small>
    </main></body></html>"""
    (root/"index.html").write_text(doc)
    print(f"{info['status']}  Сеть {info['network']}  •  Клиент {len(tests)}  •  Снимки {len(screens)}  •  {duration} с")
    if not ok:
        sys.exit(1)

if __name__=="__main__":
    with os.fdopen(3,encoding="utf-8",errors="replace") as f:
        main(f.read())
