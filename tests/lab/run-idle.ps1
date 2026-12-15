#Requires -RunAsAdministrator
# SC-004 (feature 003): with update checks and preset updates off and no subscription, an idle
# client sends nothing. Run INSIDE the lab VM after the client is installed:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\final\run-idle.ps1 [-Minutes 20]
# Disconnects, starts the GUI in the tray if it is not running, then for -Minutes polls every
# 2 s the TCP connections and UDP endpoints of vpnsvc, vpnui, the WebView2 processes vpnui
# started, sing-box and openvpn. Any remote address other than loopback is a FAIL. The spec asks
# for 24 hours; the run is shorter and catches timers that fire at start or every few minutes.
# Writes <lab>\results\idle-<time>.txt.
param([int]$Minutes = 20)
$ErrorActionPreference = 'Stop'
$started = Get-Date
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$res = Join-Path $lab ("results\idle-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }

# Pipe client: the newline-delimited JSON protocol the GUI uses.
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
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
        if ($m.event) { continue }
        if ($m.id -eq "r$script:id") { return $m }
    }
}

try {
    $install = Join-Path $env:ProgramFiles 'Splitway'
    if ((Get-Service splitway-svc -ErrorAction SilentlyContinue).Status -ne 'Running') { Start-Service splitway-svc; Start-Sleep 2 }
    Open-Pipe
    $null = Rpc 'hello' @{ clientVersion = 'lab-idle' }
    $null = Rpc 'session.disconnect'
    $set = (Rpc 'settings.get').result
    $subs = @((Rpc 'subscription.list').result | Where-Object { $_ })
    Log "settings: updateCheck $($set.updateCheck), presetUpdates $($set.presetUpdates); subscriptions $($subs.Count)"
    if ($set.updateCheck -eq 'on' -or $set.presetUpdates -or $subs.Count) { Log 'NOTE: an opt-in network feature is on; its own traffic is expected and listed' }
    $script:pipe.Dispose()

    if (-not (Get-Process splitway-ui -ErrorAction SilentlyContinue)) {
        Start-Process (Join-Path $install 'splitway-ui.exe') -ArgumentList '--tray'
        Log 'started splitway-ui.exe --tray'
        Start-Sleep 10
    }
    $seen = @{}
    $until = (Get-Date).AddMinutes($Minutes)
    Log "watching for $Minutes min"
    while ((Get-Date) -lt $until) {
        $ui = @(Get-Process splitway-ui -ErrorAction SilentlyContinue | ForEach-Object Id)
        $procs = @{}
        foreach ($p in Get-CimInstance Win32_Process) {
            $mine = $p.Name -in 'splitway-svc.exe', 'splitway-ui.exe', 'splitway-core.exe', 'sing-box.exe', 'openvpn.exe'
            # WebView2 runs the GUI in msedgewebview2.exe processes started by splitway-ui.exe.
            if (-not $mine -and $p.Name -eq 'msedgewebview2.exe' -and $p.CommandLine -match 'Splitway|vpnui') { $mine = $true }
            if (-not $mine -and $p.ParentProcessId -in $ui) { $mine = $true }
            if ($mine) { $procs[[int]$p.ProcessId] = $p.Name }
        }
        $conns = @(Get-NetTCPConnection -ErrorAction SilentlyContinue | Where-Object { $procs.ContainsKey([int]$_.OwningProcess) -and $_.State -ne 'Listen' } |
                ForEach-Object { "tcp $($procs[[int]$_.OwningProcess]) -> $($_.RemoteAddress):$($_.RemotePort)" })
        $conns += @(Get-NetUDPEndpoint -ErrorAction SilentlyContinue | Where-Object { $procs.ContainsKey([int]$_.OwningProcess) -and $_.LocalAddress -notin '127.0.0.1', '::1' } |
                ForEach-Object { "udp $($procs[[int]$_.OwningProcess]) bound $($_.LocalAddress):$($_.LocalPort)" })
        foreach ($c in $conns) {
            if ($c -match '-> (127\.0\.0\.1|::1|0\.0\.0\.0|::):' ) { continue }
            if (-not $seen.ContainsKey($c)) { $seen[$c] = Get-Date; Log "SEEN $c" }
        }
        Start-Sleep 2
    }
    if ($seen.Count) { $script:fails++; Log "FAIL SC-004: $($seen.Count) network endpoint(s) while idle (listed above)" }
    else { Log "PASS SC-004: no network traffic from the client in $Minutes min idle" }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    Log "idle done: $script:fails failure(s). Results: $res"
}
