#Requires -RunAsAdministrator
# US2 validation (T071/T072: quickstart V3 blacklist and V5 live edit), run INSIDE the lab VM from
# an elevated PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us2\run-us2.ps1
# Installs the bundle's service, sets the default policy to blacklist with a domain, a wildcard,
# a CIDR and an application rule, connects each profile, and checks which targets leave through
# the VPN. Writes <lab>\results\us2-<time>.txt. Afterwards the policy is set back to mode off
# (the rules stay, so the GUI can be tried).
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
# T106: a client installed by CustomVPNClientSetup.exe is tested as installed and never replaced.
$setupInstalled = [bool](Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'CustomVPNClient' -and $_.BundleCachePath })
$res = Join-Path $lab ("results\us2-{0:yyyyMMdd-HHmmss}.txt" -f $started)
$work = 'C:\cvpn-us2' # app rule targets: copies of curl.exe at fixed paths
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
Log "US2 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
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
    $h = Rpc 'hello' @{ clientVersion = 'lab-us2' }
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

    # --- blacklist (V3): every profile here uses the Default policy
    $pol = (Rpc 'policy.get' @{ id = $profiles[0].policyId }).result
    $bl = (Rpc 'rules.list.get' @{ id = $pol.blacklistListId }).result
    $base = @(
        @{ kind = 'domain'; value = 'www.cloudflare.com'; comment = 'V3 domain' },
        @{ kind = 'domainWildcard'; value = '*.ipify.org'; comment = 'V3 wildcard' },
        @{ kind = 'cidr'; value = '1.0.0.0/24'; comment = 'V3 CIDR' },
        @{ kind = 'app'; value = "$work\app\appcurl.exe"; comment = 'V3 app' }
    )
    $bl = SaveList $bl $base
    $pol = SetMode $pol 'blacklist'
    Log "policy $($pol.name): mode $($pol.mode), $(@($bl.rules).Count) rules: $(($bl.rules | ForEach-Object { "$($_.kind) $($_.value)" }) -join '; ')"

    foreach ($p in $profiles) {
        Log "=== V3 $($p.name) [$($p.protocol)]"
        $t0 = Get-Date
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 40
        Log ("state {0} after {1:N1} s{2}" -f $s.state, ((Get-Date) - $t0).TotalSeconds, $(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" }))
        if ($s.state -ne 'Connected') { $script:fails++; continue }
        $run = Join-Path $env:ProgramData 'CustomVPNClient\run'
        Log "rule-set files: $((Get-ChildItem $run -Filter 'cvpn-*.json' | ForEach-Object { "$($_.Name) $($_.Length) B" }) -join ', ')"

        $vpn = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Log "unlisted 1.1.1.1 -> $vpn"
        if ($vpn -eq $own -or $vpn -like 'FAILED*') { $script:fails++; Log 'FAIL unlisted target did not use the VPN; the remaining checks are meaningless'; }
        # IPv4 compared with IPv4; an exit with IPv6 (OpenVPN) answers IPv6 probes with its own IPv6.
        Expect 'unlisted domain ifconfig.me' (Ip 'https://ifconfig.me/ip' 'curl.exe' '-4') $vpn 'VPN'
        Log "unlisted domain over IPv6 (exit IPv6 address or FAILED, never the own address): $(Ip 'https://ifconfig.me/ip' 'curl.exe' '-6')"
        Expect 'listed domain www.cloudflare.com' (Ip 'https://www.cloudflare.com/cdn-cgi/trace') $own 'own'
        Expect 'listed wildcard api.ipify.org' (Ip 'https://api.ipify.org') $own 'own'
        Expect 'listed CIDR 1.0.0.1' (Ip 'https://1.0.0.1/cdn-cgi/trace') $own 'own'
        Expect 'listed app appcurl.exe' (Ip 'https://1.1.1.1/cdn-cgi/trace' "$work\app\appcurl.exe") $own 'own'
        Expect 'app folder helper sub\helper.exe' (Ip 'https://1.1.1.1/cdn-cgi/trace' "$work\app\sub\helper.exe") $own 'own'
        Expect 'unlisted app othercurl.exe' (Ip 'https://1.1.1.1/cdn-cgi/trace' "$work\other\othercurl.exe") $vpn 'VPN'

        # --- V5 live edit: add 1.1.1.1/32 while connected; time until 1.1.1.1 shows the own address
        $startedAt = (Rpc 'session.status').result.startedAt
        $script:events.Clear()
        $t0 = Get-Date
        $null = SaveList $bl ($base + @(@{ kind = 'ip'; value = '1.1.1.1'; comment = 'V5 live edit' }))
        do { $ip = Ip 'https://1.1.1.1/cdn-cgi/trace'; if ($ip -eq $own) { break }; Start-Sleep -Milliseconds 200 } while (((Get-Date) - $t0).TotalSeconds -lt 15)
        $secs = ((Get-Date) - $t0).TotalSeconds
        $null = Rpc 'session.status' # collects pending events
        $applied = $script:events | Where-Object { $_.event -eq 'policy.applied' } | Select-Object -First 1
        $ok = $ip -eq $own -and $secs -le 5
        if (-not $ok) { $script:fails++ }
        Log ("{0} V5 add rule: 1.1.1.1 -> {1} after {2:N1} s (SC-004 target <= 5 s); policy.applied {3}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $ip, $secs, $(if ($applied) { "durationMs $($applied.data.durationMs) ruleCount $($applied.data.ruleCount)" } else { 'MISSING' }))
        $s = (Rpc 'session.status').result
        Expect 'no reconnect for a rule edit (startedAt)' $s.startedAt $startedAt 'unchanged'
        Log "events during the edit: $(($script:events | ForEach-Object { if ($_.event -eq 'session.state') { "state $($_.data.state)" } else { $_.event } }) -join ', ')"
        $t0 = Get-Date
        $null = SaveList $bl $base
        do { $ip = Ip 'https://1.1.1.1/cdn-cgi/trace'; if ($ip -eq $vpn) { break }; Start-Sleep -Milliseconds 200 } while (((Get-Date) - $t0).TotalSeconds -lt 15)
        Log ("V5 remove rule: 1.1.1.1 -> {0} after {1:N1} s" -f $ip, ((Get-Date) - $t0).TotalSeconds)

        $null = Rpc 'session.disconnect'
        $s = WaitSession @('Disconnected') 15
        Log "after disconnect: $($s.state); address $(Ip 'https://1.1.1.1/cdn-cgi/trace'); rule-set files left: $(@(Get-ChildItem $run -Filter 'cvpn-*.json' -ErrorAction SilentlyContinue).Count); $(Leftovers)"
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
    Log "US2 done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
