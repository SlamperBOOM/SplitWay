#Requires -RunAsAdministrator
# US10 validation (feature 003 T101, quickstart Q10, SC-008), run INSIDE the lab VM from an
# elevated PowerShell with any VPN on the host or router switched off, on a client installed by
# SplitwaySetup.exe:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\proxy\run-proxy.ps1
# Reads the share links from <lab>\proxy-links.txt (one per line, # comments; supplied by the
# user, never in the repository). For each link:
#   1. profile.import accepts it (protocol and name shown).
#   2. Connected with the kill switch within 10 s; tunneled 1.1.1.1 shows another address.
#   3. Blacklist rule www.cloudflare.com goes direct (own address).
#   4. A request bound to the physical NIC is blocked (kill switch).
#   5. data plane killed: the session reconnects and tunnels again within 30 s.
# Writes <lab>\results\proxy-<time>.txt. The imported profiles are deleted and the Default
# policy is restored at the end.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$res = Join-Path $lab ("results\proxy-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$ours = @('Splitway-Rules', 'Splitway-AmneziaWG', 'Splitway-OpenVPN')

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Ip([string]$url, [string[]]$extra = @()) {
    $out = & curl.exe -s --max-time 6 @extra $url 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-proxy' }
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
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = (Rpc 'session.status').result
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 200
    } while ((Get-Date) -lt $deadline)
    return $s
}
function SavePolicy($pol, [string]$mode) {
    $p = [ordered]@{ id = $pol.id; name = $pol.name; mode = $mode; blacklistListId = $pol.blacklistListId; whitelistListId = $pol.whitelistListId; allowLocalNetwork = [bool]$pol.allowLocalNetwork }
    $r = Rpc 'policy.save' $p
    if ($r.error) { throw "policy.save: $($r.error.code) $($r.error.message)" }
}
function SaveList($list, $rules) {
    $snapshot = Rpc 'rules.list.get' @{ id = $list.id }
    if ($snapshot.error) { throw "rules.list.get: $($snapshot.error.code)" }
    $r = Rpc 'rules.list.save' @{ id = $list.id; version = [string]$snapshot.result.version; name = $list.name; rules = @($rules) }
    if ($r.error) { throw "rules.list.save: $($r.error.code) $($r.error.message)" }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US10 proxy run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$created = @(); $pol = $null; $origList = $null
try {
    $linksFile = Join-Path $lab 'proxy-links.txt'
    if (-not (Test-Path $linksFile)) { throw "put the share links in $linksFile (one per line)" }
    $links = @(Get-Content $linksFile | ForEach-Object { $_.Trim() } | Where-Object { $_ -and -not $_.StartsWith('#') })
    $own = Ip 'https://1.1.1.1/cdn-cgi/trace'
    $nic = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1).InterfaceAlias
    Log "baseline address: $own; physical NIC '$nic'; $($links.Count) link(s)"
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    if (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) { throw 'Splitway is not installed: install it with SplitwaySetup.exe first' }
    Start-Service splitway-svc
    Start-Sleep 2
    Open-Pipe

    # --- 1 import
    $i = 0
    foreach ($l in $links) {
        $i++
        $r = Rpc 'profile.import' @{ content = $l; sourceName = "proxy-link-$i.txt" }
        $scheme = ($l -split '://')[0]
        if ($r.error) { Check "import link $i ($scheme)" $false "$($r.error.code) $($r.error.message)"; continue }
        $p = $r.result.profile
        Check "import link $i ($scheme)" $true "$($p.name) [$($p.protocol)] $($p.server)"
        $null = Rpc 'profile.update' @{ id = $p.id; killSwitch = $true }
        $created += $p
    }

    # --- blacklist www.cloudflare.com on the profiles' policy (Default)
    if ($created.Count -gt 0) {
        $pol = (Rpc 'policy.get' @{ id = $created[0].policyId }).result
        $origList = (Rpc 'rules.list.get' @{ id = $pol.blacklistListId }).result
        SaveList $origList @(@{ kind = 'domain'; value = 'www.cloudflare.com'; comment = 'US10 lab' })
        SavePolicy $pol 'blacklist'
    }

    foreach ($p in $created) {
        Log "=== $($p.name) [$($p.protocol)]"
        $t0 = Get-Date
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 45
        $secs = ((Get-Date) - $t0).TotalSeconds
        if ($s.state -ne 'Connected') { Check 'connect' $false "$($s.state) $($s.lastError.code) $($s.lastError.message)"; continue }
        Check 'connected with the kill switch within 10 s (SC-008)' ($secs -le 10) ('{0:N1} s' -f $secs)
        $vpn = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Check 'tunneled 1.1.1.1 uses the proxy' ($vpn -ne $own -and $vpn -notlike 'FAILED*') $vpn
        $direct = Ip 'https://www.cloudflare.com/cdn-cgi/trace'
        Check 'blacklisted www.cloudflare.com goes direct' ($direct -eq $own) $direct
        $leak = Ip 'https://1.1.1.1/cdn-cgi/trace' @('--interface', $nic)
        Check 'request bound to the physical NIC blocked' ($leak -like 'FAILED*') $leak

        # --- 5 restart only the data plane owned by the installed test service
        $service = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'"
        $dir = Join-Path $env:ProgramFiles 'Splitway\engines\sing-box'
        $images = @((Join-Path $dir 'splitway-core.exe'), (Join-Path $dir 'sing-box.exe'))
        $child = @(Get-CimInstance Win32_Process -Filter "ParentProcessId=$($service.ProcessId)" | Where-Object { $_.ExecutablePath -in $images })
        if ($child.Count -ne 1) { throw 'Expected one active data plane' }
        $engine = Get-Process -Id $child[0].ProcessId -ErrorAction Stop
        if ($engine.Path -ne $child[0].ExecutablePath) { throw 'Unexpected engine image' }
        $engine.Kill()
        $t0 = Get-Date
        Start-Sleep -Milliseconds 500
        $s = WaitSession @('Connected', 'Disconnected') 30
        $after = if ($s.state -eq 'Connected') { Ip 'https://1.1.1.1/cdn-cgi/trace' } else { '' }
        Check 'data plane killed: reconnected and tunneling within 30 s' ($s.state -eq 'Connected' -and $after -ne $own -and $after -notlike 'FAILED*') ('{0} {1} after {2:N1} s' -f $s.state, $after, ((Get-Date) - $t0).TotalSeconds)
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 20
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) {
        try {
            $null = Rpc 'session.disconnect'
            $null = WaitSession @('Disconnected') 20
            if ($origList) { SaveList $origList @($origList.rules | Where-Object { $_ }) }
            if ($pol) { SavePolicy $pol $pol.mode }
            foreach ($p in $created) { $null = Rpc 'profile.delete' @{ id = $p.id } }
        } catch { Log "cleanup failed: $_" }
    }
    Log "service: $((Get-Service splitway-svc -ErrorAction SilentlyContinue).Status); address $(Ip 'https://1.1.1.1/cdn-cgi/trace')"
    $log = Join-Path $env:ProgramData 'Splitway\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1500 | Select-Object -Last 200) -join "`n")" } else { Log 'no service log' }
    $crash = Join-Path $env:ProgramData 'Splitway\logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "CRASH LOG:`n$((Get-Content $crash -Tail 80) -join "`n")" }
    Log "US10 proxy done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
