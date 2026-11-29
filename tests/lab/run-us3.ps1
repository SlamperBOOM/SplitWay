#Requires -RunAsAdministrator
# US3 validation (T079: quickstart V4 whitelist), run INSIDE the lab VM from an elevated
# PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us3\run-us3.ps1
# Installs the bundle's service, puts a domain, a wildcard, a CIDR and an application into the
# Default policy's whitelist, connects each profile, and checks that only listed targets use the
# VPN; then an empty whitelist (warning, nothing tunneled) and a switch to blacklist (both lists
# kept). Writes <lab>\results\us3-<time>.txt. Afterwards the policy is set back to mode off.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
# T106: a client installed by CustomVPNClientSetup.exe is tested as installed and never replaced.
$setupInstalled = [bool](Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'CustomVPNClient' -and $_.BundleCachePath })
$res = Join-Path $lab ("results\us3-{0:yyyyMMdd-HHmmss}.txt" -f $started)
$work = 'C:\cvpn-us3' # app rule targets: copies of curl.exe at fixed paths
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
# Ip asks a probe for the caller's public address; $exe lets an app-rule copy of curl make the request.
function Ip([string]$url, [string]$exe = 'curl.exe', [string]$family = '') {
    $a = @('-s', '--max-time', '8'); if ($family) { $a += $family }
    $out = & $exe @a $url 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    $text = "$out".Trim()
    if ($text -match '^[0-9a-fA-F.:]+$') { return $text }
    "FAILED (exit $LASTEXITCODE)"
}
function Expect([string]$what, [string]$got, [string]$want, [string]$label) {
    $ok = $got -eq $want
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2} (want {3} = {4})" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $got, $label, $want)
}
function Leftovers {
    $p = @(Get-Process sing-box, openvpn -ErrorAction SilentlyContinue).Count
    $tun = [bool](Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue)
    "engine processes $p, TUN $tun"
}
function StopService {
    if ($setupInstalled) { Stop-Service CustomVPNClient -Force -ErrorAction SilentlyContinue; return }
    if (Get-Service CustomVPNClient -ErrorAction SilentlyContinue) {
        Stop-Service CustomVPNClient -Force -ErrorAction SilentlyContinue
        & "$dest\vpnsvc.exe" uninstall 2>&1 | Out-Null
        Start-Sleep 2
    }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses; events are kept
$script:pipe = $null; $script:id = 0; $script:events = New-Object System.Collections.ArrayList
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(10000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
}
function Rpc([string]$method, $params) {
    $script:id++
    $req = [ordered]@{ v = 1; id = "r$script:id"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(45000)) { throw "no answer from the service to $method within 45 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event) { if ($m.event -ne 'session.traffic') { [void]$script:events.Add($m) }; continue }
        if ($m.id -eq "r$script:id") { return $m }
    }
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = (Rpc 'session.status').result
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}
function SaveList($list, $rules) {
    $r = Rpc 'rules.list.save' @{ id = $list.id; name = $list.name; rules = @($rules) }
    if ($r.error) { throw "rules.list.save: $($r.error.code) $($r.error.message)" }
    $r.result
}
function SetMode($pol, [string]$mode) {
    $p = [ordered]@{ id = $pol.id; name = $pol.name; mode = $mode; blacklistListId = $pol.blacklistListId; whitelistListId = $pol.whitelistListId; allowLocalNetwork = [bool]$pol.allowLocalNetwork }
    $r = Rpc 'policy.save' $p
    if ($r.error) { throw "policy.save: $($r.error.code) $($r.error.message)" }
    $r.result
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US3 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$pol = $null
try {
    $own = Ip 'https://1.1.1.1/cdn-cgi/trace'
    Log "baseline address: $own; $(Leftovers)"
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }

    # --- app rule targets (FR-008a): listed exe, a helper in a subfolder, an unlisted copy elsewhere
    $curl = "$env:SystemRoot\System32\curl.exe"
    foreach ($p in "$work\app\appcurl.exe", "$work\app\sub\helper.exe", "$work\other\othercurl.exe") {
        New-Item -ItemType Directory -Force (Split-Path $p) | Out-Null
        Copy-Item $curl $p -Force
    }

    # --- engines (pinned MSIs, local copy: msiexec refuses \\tsclient) and service
    foreach ($pair in @(@('OpenVPN-*.msi', "$env:ProgramFiles\OpenVPN\bin\openvpn.exe"), @('amneziawg-*.msi', "$env:ProgramFiles\AmneziaWG\amneziawg.exe"))) {
        if (Test-Path $pair[1]) { continue }
        $msi = Get-ChildItem "$lab\engines" -Filter $pair[0] | Select-Object -First 1
        $local = Join-Path $env:TEMP $msi.Name
        Copy-Item $msi.FullName $local -Force
        $p = Start-Process msiexec.exe -ArgumentList '/i', "`"$local`"", '/qn', '/norestart' -Wait -PassThru
        Log "installed $($msi.Name): exit $($p.ExitCode)"
    }
    if ($setupInstalled) { Log "using the client installed by CustomVPNClientSetup.exe" } else {
        StopService
        New-Item -ItemType Directory -Force $dest | Out-Null
        Copy-Item "$bundle\vpnsvc.exe", "$bundle\vpnui.exe" $dest -Force
        Copy-Item "$bundle\engines" $dest -Recurse -Force
        Log "install: $((& "$dest\vpnsvc.exe" install 2>&1) -join ' ') exit $LASTEXITCODE"
    }
    Start-Service CustomVPNClient
    Start-Sleep 2
    Open-Pipe
    $h = Rpc 'hello' @{ clientVersion = 'lab-us3' }
    Log "hello: service $($h.result.serviceVersion)"

    # --- profiles: reuse the ones run-us1 imported, else import the lab configs
    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    if ($profiles.Count -eq 0) {
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "import $($f.Name): $($r.error.code) $($r.error.message)" } else { $profiles += $r.result.profile }
        }
    }
    if ($profiles.Count -eq 0) { throw 'no profile to connect' }
    Log "profiles: $(($profiles | ForEach-Object { "$($_.name) [$($_.protocol)]" }) -join ', ')"

    # --- whitelist (V4): every profile here uses the Default policy
    $pol = (Rpc 'policy.get' @{ id = $profiles[0].policyId }).result
    $wl = (Rpc 'rules.list.get' @{ id = $pol.whitelistListId }).result
    $blCount = @((Rpc 'rules.list.get' @{ id = $pol.blacklistListId }).result.rules).Count
    $base = @(
        @{ kind = 'domain'; value = 'www.cloudflare.com'; comment = 'V4 domain' },
        @{ kind = 'domainWildcard'; value = '*.ipify.org'; comment = 'V4 wildcard' },
        @{ kind = 'cidr'; value = '1.0.0.0/24'; comment = 'V4 CIDR' },
        @{ kind = 'app'; value = "$work\app\appcurl.exe"; comment = 'V4 app' }
    )
    $wl = SaveList $wl $base
    $pol = SetMode $pol 'whitelist'
    Log "policy $($pol.name): mode $($pol.mode), whitelist $(@($wl.rules).Count) rules, blacklist $blCount rules"

    foreach ($p in $profiles) {
        Log "=== V4 $($p.name) [$($p.protocol)]"
        $t0 = Get-Date
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 40
        Log ("state {0} after {1:N1} s{2}" -f $s.state, ((Get-Date) - $t0).TotalSeconds, $(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" }))
        if ($s.state -ne 'Connected') { $script:fails++; continue }

        $vpn = Ip 'https://1.0.0.1/cdn-cgi/trace'
        Log "listed CIDR 1.0.0.1 -> $vpn"
        if ($vpn -eq $own -or $vpn -like 'FAILED*') { $script:fails++; Log 'FAIL listed target did not use the VPN; the remaining checks are meaningless' }
        Expect 'listed domain www.cloudflare.com' (Ip 'https://www.cloudflare.com/cdn-cgi/trace') $vpn 'VPN'
        Expect 'listed wildcard api.ipify.org' (Ip 'https://api.ipify.org') $vpn 'VPN'
        Expect 'listed app appcurl.exe' (Ip 'https://1.1.1.1/cdn-cgi/trace' "$work\app\appcurl.exe") $vpn 'VPN'
        Expect 'app folder helper sub\helper.exe' (Ip 'https://1.1.1.1/cdn-cgi/trace' "$work\app\sub\helper.exe") $vpn 'VPN'
        Expect 'unlisted 1.1.1.1' (Ip 'https://1.1.1.1/cdn-cgi/trace') $own 'own'
        Expect 'unlisted domain ifconfig.me' (Ip 'https://ifconfig.me/ip' 'curl.exe' '-4') $own 'own'
        Expect 'unlisted app othercurl.exe' (Ip 'https://1.1.1.1/cdn-cgi/trace' "$work\other\othercurl.exe") $own 'own'
        Log "unlisted domain over IPv6 (FAILED expected: whitelist DNS answers A records only): $(Ip 'https://ifconfig.me/ip' 'curl.exe' '-6')"

        # --- live edit: add 1.1.1.1; it must start using the VPN within 5 s (SC-004)
        $startedAt = (Rpc 'session.status').result.startedAt
        $t0 = Get-Date
        $null = SaveList $wl ($base + @(@{ kind = 'ip'; value = '1.1.1.1'; comment = 'V4 live edit' }))
        do { $ip = Ip 'https://1.1.1.1/cdn-cgi/trace'; if ($ip -eq $vpn) { break }; Start-Sleep -Milliseconds 200 } while (((Get-Date) - $t0).TotalSeconds -lt 15)
        $secs = ((Get-Date) - $t0).TotalSeconds
        $ok = $ip -eq $vpn -and $secs -le 5
        if (-not $ok) { $script:fails++ }
        Log ("{0} live add 1.1.1.1 -> {1} after {2:N1} s" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $ip, $secs)
        Expect 'no reconnect for a rule edit (startedAt)' (Rpc 'session.status').result.startedAt $startedAt 'unchanged'

        # --- empty whitelist (US3 scenario 2): warning, nothing uses the VPN
        $script:events.Clear()
        $null = SaveList $wl @()
        Start-Sleep 2
        $null = Rpc 'session.status'
        $warn = $script:events | Where-Object { $_.event -eq 'warning' } | Select-Object -First 1
        Expect 'empty whitelist warning (live edit)' $warn.data.code 'WHITELIST_EMPTY' 'code'
        Expect 'empty whitelist: listed-before CIDR 1.0.0.1' (Ip 'https://1.0.0.1/cdn-cgi/trace') $own 'own'
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 15
        $script:events.Clear()
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 40
        $warn = $script:events | Where-Object { $_.event -eq 'warning' } | Select-Object -First 1
        Expect 'empty whitelist warning (connect)' $warn.data.code 'WHITELIST_EMPTY' 'code'
        Expect 'empty whitelist: state' $s.state 'Connected' 'connected anyway'

        # --- mode switch (US3 scenario 3): both lists kept, new mode applies (reconnect)
        $wl = SaveList $wl $base
        $before = (Rpc 'session.status').result.startedAt
        $pol = SetMode $pol 'blacklist'
        $deadline = (Get-Date).AddSeconds(40)
        do { Start-Sleep -Milliseconds 300; $s = (Rpc 'session.status').result } while (($s.state -ne 'Connected' -or $s.startedAt -eq $before) -and (Get-Date) -lt $deadline)
        Log "after switching to blacklist: state $($s.state), reconnected $($s.startedAt -ne $before)$(if ($s.lastError) { "; lastError $($s.lastError.code): $($s.lastError.message)" })"
        Expect 'mode switch reconnects' $s.state 'Connected' 'state'
        Expect 'blacklist list kept' "$(@((Rpc 'rules.list.get' @{ id = $pol.blacklistListId }).result.rules).Count)" "$blCount" 'count'
        Expect 'whitelist list kept' "$(@((Rpc 'rules.list.get' @{ id = $pol.whitelistListId }).result.rules).Count)" "$($base.Count)" 'count'
        if ($blCount -gt 0) {
            Expect 'blacklist active: 1.1.1.1' (Ip 'https://1.1.1.1/cdn-cgi/trace') $vpn 'VPN'
            Expect 'blacklist active: 1.0.0.1 (listed in both lists by run-us2)' (Ip 'https://1.0.0.1/cdn-cgi/trace') $own 'own'
        }
        $pol = SetMode $pol 'whitelist'
        $null = Rpc 'session.disconnect'
        $s = WaitSession @('Disconnected') 15
        Log "after disconnect: $($s.state); address $(Ip 'https://1.1.1.1/cdn-cgi/trace'); $(Leftovers)"
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($pol -and $script:pipe) { try { $pol = SetMode $pol 'off'; Log "policy back to mode $($pol.mode)" } catch { Log "restoring mode off failed: $_" } }
    Log "service: $((Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status); $(Leftovers)"
    $log = Join-Path $env:ProgramData 'CustomVPNClient\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 40) -join "`n")" } else { Log 'no service log' }
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started.AddMinutes(-5) })
        Log "Defender detections: $($d.Count) $(($d | ForEach-Object { "$((Get-MpThreat -ThreatID $_.ThreatID).ThreatName) on $($_.Resources -join ';')" }) -join ' | ')"
    } catch { Log "Defender query failed: $_" }
    Log "US3 done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
