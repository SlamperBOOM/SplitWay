#Requires -RunAsAdministrator
# US4 validation (T089: quickstart V6 and V7), run INSIDE the lab VM from an elevated PowerShell
# with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us4\run-us4.ps1
#   V6: rules.import of a 5,000-line list with bad lines: under 5 s, errors with line numbers;
#       export then replace-import gives the same list.
#   V7: rules.explain for a domain, an IP, an application, and an unlisted target.
#   Per-profile policies: the second profile gets a new whitelist policy sharing the Default
#       policy's lists; each profile then routes by its own mode over the same list.
# Writes <lab>\results\us4-<time>.txt. Afterwards policies, lists, and assignments are restored.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'Splitway'
# T106: a client installed by SplitwaySetup.exe is tested as installed and never replaced.
$setupInstalled = [bool](Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'Splitway' -and $_.BundleCachePath })
$res = Join-Path $lab ("results\us4-{0:yyyyMMdd-HHmmss}.txt" -f $started)
$work = 'C:\cvpn-us4'
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Ip([string]$url) {
    $out = & curl.exe -s --max-time 8 $url 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function StopService {
    if ($setupInstalled) { Stop-Service splitway-svc -Force -ErrorAction SilentlyContinue; return }
    if (Get-Service splitway-svc -ErrorAction SilentlyContinue) {
        Stop-Service splitway-svc -Force -ErrorAction SilentlyContinue
        & "$dest\splitway-svc.exe" uninstall 2>&1 | Out-Null
        Start-Sleep 2
    }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-us4' }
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
        if ($m.event) { continue }
        if ($m.id -eq "r$script:id") { return $m }
    }
}
function Ok([string]$method, $params) {
    $r = Rpc $method $params
    if ($r.error) { throw "${method}: $($r.error.code) $($r.error.message)" }
    $r.result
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
function PolicyParams($p, [string]$mode) {
    [ordered]@{ id = $p.id; name = $p.name; mode = $mode; blacklistListId = $p.blacklistListId; whitelistListId = $p.whitelistListId; allowLocalNetwork = [bool]$p.allowLocalNetwork }
}
function Explain($profile, [string]$kind, [string]$value) {
    Ok 'rules.explain' @{ profileId = $profile.id; target = @{ kind = $kind; value = $value } }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US4 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$pol = $null; $origMode = $null; $bl = $null; $origRules = $null; $workPol = $null; $p2orig = $null; $profiles = @()
try {
    $own = Ip 'https://1.1.1.1/cdn-cgi/trace'
    Log "baseline address: $own"
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    New-Item -ItemType Directory -Force "$work\app" | Out-Null
    Copy-Item "$env:SystemRoot\System32\curl.exe" "$work\app\appcurl.exe" -Force

    # --- service (engines are installed by the earlier runs)
    if ($setupInstalled) { Log "using the client installed by SplitwaySetup.exe" } else {
        StopService
        New-Item -ItemType Directory -Force $dest | Out-Null
        Copy-Item "$bundle\splitway-svc.exe", "$bundle\splitway-ui.exe", "$bundle\wintun.dll" $dest -Force
        Copy-Item "$bundle\engines" $dest -Recurse -Force
        Log "install: $((& "$dest\splitway-svc.exe" install 2>&1) -join ' ') exit $LASTEXITCODE"
    }
    Start-Service splitway-svc
    Start-Sleep 2
    Open-Pipe

    $profiles = @((Ok 'profile.list') | Where-Object { $_ })
    if ($profiles.Count -eq 0) { throw 'no profile: run run-us1.ps1 first' }
    Log "profiles: $(($profiles | ForEach-Object { "$($_.name) [$($_.protocol)]" }) -join ', ')"
    $pol = Ok 'policy.get' @{ id = $profiles[0].policyId }
    $origMode = $pol.mode
    $bl = Ok 'rules.list.get' @{ id = $pol.blacklistListId }
    $origRules = @($bl.rules | Where-Object { $_ })

    # --- V6 import 5,000 lines with bad lines
    Log '=== V6 rule import'
    $lines = New-Object System.Collections.Generic.List[string]
    $lines.Add('# US4 V6 generated list')
    for ($i = 1; $i -le 4990; $i++) { $lines.Add("host$i.us4.example") }
    $bad = @('10.20.0.0/33', 'app:relative\game.exe', 'bad*.example', (('x' * 300) + '.example'), '300.1.1.1')
    $badAt = @()
    foreach ($b in $bad) { $lines.Add($b); $badAt += $lines.Count }
    $lines.Add('host1.us4.example') # duplicate
    $lines.Add('1.0.0.0/24 # bypass range for V7')
    $lines.Add("app:$work\app\appcurl.exe")
    $lines.Add('www.cloudflare.com')
    $content = $lines -join "`n"
    $t0 = Get-Date
    $ir = Ok 'rules.import' @{ listId = $bl.id; content = $content; mode = 'replace' }
    $secs = ((Get-Date) - $t0).TotalSeconds
    Check 'import time under 5 s (SC-005)' ($secs -lt 5) ("{0:N2} s for {1} lines" -f $secs, $lines.Count)
    Check 'import counts' ($ir.added -eq 4993 -and $ir.skipped -eq 1 -and @($ir.errors).Count -eq $bad.Count) "added $($ir.added), skipped $($ir.skipped), errors $(@($ir.errors).Count)"
    $gotLines = @($ir.errors | ForEach-Object { $_.line })
    Check 'errors carry the right line numbers' (($gotLines -join ',') -eq ($badAt -join ',')) "$(($ir.errors | ForEach-Object { "line $($_.line): $($_.message)" }) -join '; ')"
    $ex = Ok 'rules.export' @{ listId = $bl.id }
    $null = Ok 'rules.import' @{ listId = $bl.id; content = $ex.content; mode = 'replace' }
    $ex2 = Ok 'rules.export' @{ listId = $bl.id }
    Check 'export, replace-import, export round trip' ($ex.content -eq $ex2.content) "$(($ex.content -split "`n").Count) lines"

    # Keep only what V7 and the routing check need.
    $null = Ok 'rules.import' @{ listId = $bl.id; content = "www.cloudflare.com`n1.0.0.0/24`napp:$work\app\appcurl.exe`n"; mode = 'replace' }
    $pol = Ok 'policy.save' (PolicyParams $pol 'blacklist')

    # --- V7 explain
    Log '=== V7 explain'
    $p1 = $profiles[0]
    $e = Explain $p1 'domain' 'www.cloudflare.com'
    Check 'listed domain: bypass by its rule, resolved addresses shown' ($e.action -eq 'bypass' -and $e.matchedRule.value -eq 'www.cloudflare.com' -and @($e.resolvedIPs).Count -gt 0) "$($e.action), rule $($e.matchedRule.value), ips $(@($e.resolvedIPs).Count)"
    $e = Explain $p1 'domain' 'cdnjs.cloudflare.com'
    Log "domain on a shared CDN (cdnjs.cloudflare.com): $($e.action), rule $($e.matchedRule.value), ips $(@($e.resolvedIPs).Count), warning '$($e.sharedIPWarning)'"
    $e = Explain $p1 'ip' '1.0.0.1'
    Check 'IP in a listed range: bypass by the CIDR rule' ($e.action -eq 'bypass' -and $e.matchedRule.value -eq '1.0.0.0/24') "$($e.action), rule $($e.matchedRule.value)"
    $e = Explain $p1 'app' "$work\app\appcurl.exe"
    Check 'listed application: bypass by its rule' ($e.action -eq 'bypass' -and $e.matchedRule.kind -eq 'app') "$($e.action), rule $($e.matchedRule.value)"
    $e = Explain $p1 'ip' '9.9.9.9'
    Check 'unlisted IP: tunnel, no rule' ($e.action -eq 'tunnel' -and -not $e.matchedRule) "$($e.action)"
    $r = Rpc 'rules.explain' @{ profileId = $p1.id; target = @{ kind = 'ip'; value = 'not-an-ip' } }
    Check 'invalid target rejected' ($r.error.code -eq 'RULE_INVALID') "$($r.error.code) $($r.error.message)"

    # --- per-profile policies over one shared list
    if ($profiles.Count -ge 2) {
        Log '=== per-profile policies'
        $p2 = $profiles[1]
        $p2orig = $p2.policyId
        $workPol = Ok 'policy.save' ([ordered]@{ id = ''; name = 'US4 work'; mode = 'whitelist'; blacklistListId = $pol.whitelistListId; whitelistListId = $pol.blacklistListId; allowLocalNetwork = $false })
        $null = Ok 'profile.update' @{ id = $p2.id; policyId = $workPol.id }
        $e = Explain $p2 'ip' '1.0.0.1'
        Check 'second profile explains by its own whitelist policy' ($e.action -eq 'tunnel' -and $e.matchedRule.value -eq '1.0.0.0/24') "$($e.action), rule $($e.matchedRule.value)"
        foreach ($case in @(@($p1, 'own', 'VPN'), @($p2, 'VPN', 'own'))) {
            $p = $case[0]
            $null = Ok 'session.connect' @{ profileId = $p.id }
            $s = WaitSession @('Connected', 'Disconnected') 45
            if ($s.state -ne 'Connected') { Check "connect $($p.name)" $false "$($s.state) $($s.lastError.code) $($s.lastError.message)"; continue }
            $listed = Ip 'https://1.0.0.1/cdn-cgi/trace'
            $unlisted = Ip 'https://1.1.1.1/cdn-cgi/trace'
            $want1 = if ($case[1] -eq 'own') { $listed -eq $own } else { $listed -ne $own -and $listed -notlike 'FAILED*' }
            $want2 = if ($case[2] -eq 'own') { $unlisted -eq $own } else { $unlisted -ne $own -and $unlisted -notlike 'FAILED*' }
            Check "$($p.name): listed 1.0.0.1 $($case[1]), unlisted 1.1.1.1 $($case[2])" ($want1 -and $want2) "listed $listed, unlisted $unlisted"
            $null = Ok 'session.disconnect'
            $null = WaitSession @('Disconnected') 20
        }
        # Switching the policy of the connected profile reconnects with the new mode.
        $null = Ok 'session.connect' @{ profileId = $p2.id }
        $s = WaitSession @('Connected') 45
        $before = $s.startedAt
        $null = Ok 'profile.update' @{ id = $p2.id; policyId = $pol.id }
        $deadline = (Get-Date).AddSeconds(45)
        do { Start-Sleep -Milliseconds 300; $s = (Rpc 'session.status').result } while (($s.state -ne 'Connected' -or $s.startedAt -eq $before) -and (Get-Date) -lt $deadline)
        $unlisted = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Check 'policy switch while connected reconnects with the new mode' ($s.state -eq 'Connected' -and $s.startedAt -ne $before -and $unlisted -ne $own -and $unlisted -notlike 'FAILED*') "$($s.state), unlisted 1.1.1.1 $unlisted"
        $null = Ok 'session.disconnect'
        $null = WaitSession @('Disconnected') 20
    } else {
        Log 'only one profile: per-profile policy check skipped'
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) {
        try {
            $null = Rpc 'session.disconnect'
            if ($p2orig) { $null = Ok 'profile.update' @{ id = $profiles[1].id; policyId = $p2orig } }
            if ($workPol) { $r = Rpc 'policy.delete' @{ id = $workPol.id }; if ($r.error) { Log "policy.delete: $($r.error.code)" } }
            if ($bl) {
                $snapshot = Ok 'rules.list.get' @{ id = $bl.id }
                $null = Ok 'rules.list.save' @{ id = $bl.id; version = [string]$snapshot.version; name = $bl.name; rules = @($origRules) }
            }
            if ($pol -and $origMode) { $pol = Ok 'policy.save' (PolicyParams $pol $origMode) }
            Log "restored: policy mode $($pol.mode), blacklist $($origRules.Count) rules"
        } catch { Log "restore failed: $_" }
    }
    $log = Join-Path $env:ProgramData 'Splitway\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 40 | Where-Object { $_ -notmatch 'openvpn management' }) -join "`n")" }
    $crash = Join-Path $env:ProgramData 'Splitway\logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "CRASH LOG:`n$((& { $l = @(Get-Content $crash); $i = 0; for ($k = $l.Count - 1; $k -ge 0; $k--) { if ($l[$k] -match '^(panic|fatal error|Exception)') { $i = $k; break } }; $l[$i..([Math]::Min($i + 60, $l.Count - 1))] }) -join "`n")" }
    Log "US4 done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
