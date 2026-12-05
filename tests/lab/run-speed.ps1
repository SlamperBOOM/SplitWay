#Requires -RunAsAdministrator
# Throughput and latency per protocol, run INSIDE the lab VM from an elevated PowerShell with any
# VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\speed\run-speed.ps1 [-DownMB 25] [-UpMB 10] [-Runs 3] [-Only <name part>]
# Needs the installed client (CustomVPNClientSetup.exe or run-us1.ps1). Measures the direct
# connection first, then connects each profile over the service pipe like the GUI does, measures
# the same way, and disconnects. Test traffic goes to speed.cloudflare.com (single TCP stream).
# Writes <lab>\results\speed-<time>.txt. No addresses or keys are written to the results.
param([int]$DownMB = 25, [int]$UpMB = 10, [int]$Runs = 3, [string]$Only)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$res = Join-Path $lab ("results\speed-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$inv = [Globalization.CultureInfo]::InvariantCulture

$script:fails = 0
function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function PublicIP { ((& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line -replace '^ip=', '').Trim() }
function Median([double[]]$xs) {
    if ($xs.Count -eq 0) { return [double]::NaN }
    $s = $xs | Sort-Object
    if ($s.Count % 2) { return $s[[int][math]::Floor($s.Count / 2)] }
    return ($s[$s.Count / 2 - 1] + $s[$s.Count / 2]) / 2
}

# One curl call; returns the single -w field as a double, or $null when curl failed.
function CurlStat([string[]]$curlArgs, [string]$fmt) {
    $out = & curl.exe -s -o NUL --max-time 120 -w $fmt @curlArgs 2>&1
    if ($LASTEXITCODE -ne 0) { return $null }
    return [double]::Parse("$out".Trim(), $inv)
}

# Latency: median TCP connect time (one round trip) over 10 requests; speeds: median Mbit/s over $Runs.
function Measure-Link([string]$label) {
    $lat = @(1..10 | ForEach-Object { CurlStat @('https://speed.cloudflare.com/__down?bytes=0') '%{time_connect}' } |
        Where-Object { $null -ne $_ } | ForEach-Object { $_ * 1000 })
    $down = @(1..$Runs | ForEach-Object { CurlStat @("https://speed.cloudflare.com/__down?bytes=$($DownMB * 1MB)") '%{speed_download}' } |
        Where-Object { $null -ne $_ } | ForEach-Object { $_ * 8 / 1e6 })
    $up = @(1..$Runs | ForEach-Object { CurlStat @('-X', 'POST', '--data-binary', "@$script:upFile", 'https://speed.cloudflare.com/__up') '%{speed_upload}' } |
        Where-Object { $null -ne $_ } | ForEach-Object { $_ * 8 / 1e6 })
    $row = [pscustomobject]@{
        Link = $label
        PingMs = [math]::Round((Median $lat), 1)
        DownMbit = [math]::Round((Median $down), 1)
        UpMbit = [math]::Round((Median $up), 1)
        Ok = "lat $($lat.Count)/10, down $($down.Count)/$Runs, up $($up.Count)/$Runs"
    }
    if ($lat.Count -eq 0 -or $down.Count -eq 0 -or $up.Count -eq 0) { $script:fails++ }
    Log ("{0}: ping {1} ms, down {2} Mbit/s, up {3} Mbit/s ({4})" -f $row.Link, $row.PingMs, $row.DownMbit, $row.UpMbit, $row.Ok)
    return $row
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:id = 0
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
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 6))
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
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "speed run on $env:COMPUTERNAME: download $DownMB MB, upload $UpMB MB, $Runs runs each"
$rows = @()
try {
    if (-not (Get-Service CustomVPNClient -ErrorAction SilentlyContinue)) { throw 'the client is not installed: run CustomVPNClientSetup.exe or run-us1.ps1 first' }
    # Same precheck as run-t106.ps1: a VPN on the host to a lab server makes every number meaningless.
    $own = PublicIP
    if (-not $own) { throw 'no internet in the VM before the test' }
    foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
        foreach ($m in [regex]::Matches([IO.File]::ReadAllText($f.FullName), '(?m)^\s*(?:Endpoint\s*=\s*([^:\s]+):\d+|remote\s+(\S+))')) {
            $h = if ($m.Groups[1].Success) { $m.Groups[1].Value } else { $m.Groups[2].Value }
            $ips = try { @([Net.Dns]::GetHostAddresses($h) | ForEach-Object { $_.ToString() }) } catch { @() }
            if ($ips -contains $own) { throw "the VM's public address equals the server of $($f.Name): switch off the VPN on the host or router, then run again" }
        }
    }
    Log 'precondition: the public address is not a lab VPN server'

    # Random content so no layer can compress the upload.
    $script:upFile = Join-Path $env:TEMP 'cvpn-speed-up.bin'
    $buf = New-Object byte[] ($UpMB * 1MB); (New-Object Random).NextBytes($buf); [IO.File]::WriteAllBytes($script:upFile, $buf)

    Start-Service CustomVPNClient
    Open-Pipe
    $null = Rpc 'session.disconnect'
    $null = WaitSession @('Disconnected') 15
    $rows += Measure-Link 'direct'

    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ -and (-not $Only -or $_.name -like "*$Only*") })
    if ($profiles.Count -eq 0) { throw 'no profiles in the client (import them in the GUI or with run-us1.ps1)' }
    foreach ($p in $profiles) {
        $label = "$($p.name) [$($p.protocol)]"
        Log "=== $label, kill switch $($p.killSwitch)"
        $r = Rpc 'session.connect' @{ profileId = $p.id }
        if ($r.error) { $script:fails++; Log "connect refused: $($r.error.code) $($r.error.message)"; continue }
        $s = WaitSession @('Connected', 'Disconnected') 40
        if ($s.state -ne 'Connected') {
            $script:fails++
            Log "not connected: $($s.state) $(if ($s.lastError) { "$($s.lastError.code): $($s.lastError.message)" })"
            continue
        }
        Start-Sleep 2 # let the first-request delay after connect pass (HANDOFF: ~2.9 s on OpenVPN)
        # A whitelist or "off" policy sends the test traffic directly: those numbers are not the VPN's.
        $via = PublicIP
        if (-not $via -or $via -eq $own) {
            $script:fails++
            Log "test traffic does not exit through the VPN (policy whitelist or off?): skipped"
        } else {
            $rows += Measure-Link $label
        }
        $null = Rpc 'session.disconnect'
        $s = WaitSession @('Disconnected') 15
        if ($s.state -ne 'Disconnected') { $script:fails++; Log "disconnect ended in $($s.state)" }
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) { try { $null = Rpc 'session.disconnect' } catch {} }
    if ($rows.Count) { Log "summary (medians):`n$(($rows | Format-Table -AutoSize | Out-String).TrimEnd())" }
    if ($script:fails) {
        $log = Join-Path $env:ProgramData 'CustomVPNClient\logs\vpnsvc.log'
        if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 40) -join "`n")" }
    }
    if ($script:upFile) { Remove-Item $script:upFile -ErrorAction SilentlyContinue }
    Log "speed done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
