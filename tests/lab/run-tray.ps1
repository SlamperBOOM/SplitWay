#Requires -RunAsAdministrator
# US1 tray and notifications (feature 003 T018, quickstart Q1), run INSIDE the lab VM from an
# elevated PowerShell with any VPN on the host or router switched off, with CustomVPNClient
# installed by CustomVPNClientSetup.exe (run\upgrade installs it):
#   powershell -ExecutionPolicy Bypass -File <lab>\run\tray\run-tray.ps1
# Installs nothing. Drives the service over the pipe (connect, a 30 s server outage made with a
# firewall block on the engine as run-us5.ps1 does, disconnect, service stop) and asks the tester
# at each step what the tray icon, its menu and the notifications show; each y/n answer goes into
# <lab>\results\tray-<time>.txt. The first profile's kill switch is turned on for the run and
# restored afterwards; notifications are switched on. Then Quit with "Keep VPN running after Quit"
# on (the VPN stays) and off (the service stops; opening the app starts it, no UAC prompt);
# the setting is restored at the end. The app is started as the signed-in user, not elevated.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
$res = Join-Path $lab ("results\tray-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$fwRule = 'CVPN-tray-server-down'
$engineBins = @("$dest\engines\openvpn\openvpn.exe", "$dest\vpnsvc.exe")

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
# Ask shows what the tester must see and records the answer: y passes, anything else fails and
# is kept as the tester's note.
function Ask([string]$what, [string[]]$expect) {
    Write-Host ''
    Write-Host "--- $what" -ForegroundColor Cyan
    if (-not ($expect -match '^click')) { Write-Host '    (look only: do not click menu items in this step)' -ForegroundColor DarkGray }
    foreach ($e in $expect) { Write-Host "    - $e" }
    $a = Read-Host '    All as described? (y, or describe what differs)'
    Check "tester: $what" ($a -match '^\s*y\s*$') $a
}
function Block([bool]$on) {
    Remove-NetFirewallRule -DisplayName $fwRule -ErrorAction SilentlyContinue
    if ($on) { foreach ($b in $engineBins) { New-NetFirewallRule -DisplayName $fwRule -Direction Outbound -Program $b -Action Block | Out-Null } }
}
# The engine goes away the way a dead server surfaces (see run-us5.ps1 DropEngine).
function DropEngine([string]$protocol) {
    if ($protocol -eq 'openvpn') { Stop-Process -Name openvpn -Force -ErrorAction SilentlyContinue }
    else { Disable-NetAdapter -Name CustomVPNClient-AmneziaWG -Confirm:$false -ErrorAction SilentlyContinue }
}

# Through Explorer, so the app runs as the signed-in user, not elevated like this script: the
# service start from the app must work with the user's own rights.
function StartGui { Start-Process explorer.exe (Join-Path $dest 'vpnui.exe'); Start-Sleep 5 }

# --- pipe client (same protocol as the GUI)
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-tray' }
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
        if ($m.id -eq "r$script:id") { if ($m.error) { throw "${method}: $($m.error.code) $($m.error.message)" }; return $m.result }
    }
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = Rpc 'session.status'
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "tray run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$p = $null; $origKill = $null; $origKeep = $null
try {
    Block $false
    if (-not (Get-Process vpnui -ErrorAction SilentlyContinue)) { StartGui }
    Open-Pipe
    $origKeep = [bool](Rpc 'settings.get').result.keepRunning
    $null = Rpc 'session.disconnect'
    $null = WaitSession @('Disconnected') 20
    $null = Rpc 'settings.set' @{ muteNotifications = $false }
    $p = @(Rpc 'profile.list')[0]
    if (-not $p) { throw 'no profile: import one first' }
    $origKill = [bool]$p.killSwitch
    $null = Rpc 'profile.update' @{ id = $p.id; killSwitch = $true }
    Log "profile '$($p.name)' [$($p.protocol)], kill switch on for the run (was $origKill)"

    Ask 'disconnected' @('tray icon: grey ("off" look); tooltip "CustomVPNClient: Disconnected"',
        'right-click menu: "Disconnected" (greyed), then "Connect <last used profile>" if one was used before, "Profiles" submenu, "Open", "Quit"')

    $null = Rpc 'session.connect' @{ profileId = $p.id }
    $s = WaitSession @('Connected', 'Failed') 60
    Check 'connected' ($s.state -eq 'Connected') "$($s.state) $($s.lastError.message)"
    Ask 'connected' @('icon: green; tooltip "CustomVPNClient: Connected - ' + $p.name + '"',
        'menu: "Connected - ' + $p.name + '" (greyed), "Disconnect", "Profiles" with ' + $p.name + ' ticked, "Open", "Quit"',
        'no notification for this connect (you started it)')

    Block $true
    DropEngine $p.protocol
    $s = WaitSession @('Reconnecting') 120
    Check 'reconnecting after the outage' ($s.state -eq 'Reconnecting') "$($s.state)"
    Ask 'connection lost' @('one notification "Connection lost": "Reconnecting… The kill switch is on: traffic is blocked until the VPN is back."',
        'icon: red ("blocked" look); menu has "Disconnect" and "Cancel reconnect"',
        'no further notification while it keeps retrying (watch for 20 s)')
    Start-Sleep 10

    Block $false
    Enable-NetAdapter -Name CustomVPNClient-AmneziaWG -Confirm:$false -ErrorAction SilentlyContinue
    $s = WaitSession @('Connected') 120
    Check 'connected again' ($s.state -eq 'Connected') "$($s.state)"
    Ask 'connection restored' @('one notification "Connection restored": "The VPN is back."', 'icon: green again')

    # "Keep VPN running after Quit" on: Quit closes only the app.
    $null = Rpc 'settings.set' @{ keepRunning = $true }
    Check 'start type Automatic with keepRunning on' ((Get-Service CustomVPNClient).StartType -eq 'Automatic') "$((Get-Service CustomVPNClient).StartType)"
    Ask 'quit, keep running on' @('click "Quit" in the tray menu: no question; the tray icon goes away')
    Check 'app gone' (-not (Get-Process vpnui -ErrorAction SilentlyContinue)) ''
    Check 'still connected after Quit (keepRunning on)' ((Rpc 'session.status').state -eq 'Connected') ''
    StartGui
    Ask 'app back' @('the window opens; the tray icon is green ("go" look), Status shows Connected')

    # Off: Quit disconnects and stops the service; opening the app starts it again (no UAC prompt).
    $null = Rpc 'settings.set' @{ keepRunning = $false }
    Check 'start type Manual with keepRunning off' ((Get-Service CustomVPNClient).StartType -eq 'Manual') "$((Get-Service CustomVPNClient).StartType)"
    Ask 'quit, keep running off' @('click "Quit" in the tray menu: no question; the tray icon goes away')
    $script:pipe.Dispose(); $script:pipe = $null
    $deadline = (Get-Date).AddSeconds(30)
    while ((Get-Service CustomVPNClient).Status -ne 'Stopped' -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 300 }
    Check 'service stopped by Quit' ((Get-Service CustomVPNClient).Status -eq 'Stopped') "$((Get-Service CustomVPNClient).Status)"
    StartGui
    $deadline = (Get-Date).AddSeconds(30)
    while ((Get-Service CustomVPNClient).Status -ne 'Running' -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 300 }
    Check 'service started by the app (no UAC prompt)' ((Get-Service CustomVPNClient).Status -eq 'Running') "$((Get-Service CustomVPNClient).Status)"
    Open-Pipe
    Ask 'app started the service' @('no UAC prompt appeared; the window opens, the tray icon is grey (Disconnected) within 5 s')
    $null = Rpc 'session.connect' @{ profileId = $p.id }
    $null = WaitSession @('Connected') 60

    $null = Rpc 'session.disconnect'
    $null = WaitSession @('Disconnected') 20
    Ask 'user disconnect' @('no notification', 'icon: grey; menu has "Connect ' + $p.name + '"')

    $script:pipe.Dispose(); $script:pipe = $null
    Stop-Service CustomVPNClient -Force
    Ask 'service stopped' @('within 5 s: icon with the "down" look; tooltip "CustomVPNClient: Service not reachable"',
        'menu: "Service not reachable" (greyed), "Start service", "Open", "Quit"; no Connect or Profiles',
        'click "Start service": no UAC prompt; the icon turns grey (Disconnected) within 5 s')
    Check 'service running after "Start service"' ((Get-Service CustomVPNClient).Status -eq 'Running') ''
    Open-Pipe
} catch {
    Check 'run' $false "$_"
    # A broken pipe mid-run: was the service stopped (Quit with keepRunning off) or did it crash?
    Log ("service {0}, start type {1}; vpnui {2}" -f (Get-Service CustomVPNClient).Status, (Get-Service CustomVPNClient).StartType,
        $(if ($g = Get-Process vpnui -ErrorAction SilentlyContinue) { "running since {0:HH:mm:ss}" -f ($g | Select-Object -First 1).StartTime } else { 'not running' }))
} finally {
    Block $false
    Enable-NetAdapter -Name CustomVPNClient-AmneziaWG -Confirm:$false -ErrorAction SilentlyContinue
    if ((Get-Service CustomVPNClient).Status -ne 'Running') { Start-Service CustomVPNClient }
    try {
        if (-not $script:pipe) { Open-Pipe }
        $null = Rpc 'session.disconnect'
        if ($null -ne $origKeep) { $null = Rpc 'settings.set' @{ keepRunning = $origKeep } }
        if ($p -and $null -ne $origKill) { $null = Rpc 'profile.update' @{ id = $p.id; killSwitch = $origKill } }
    } catch { Log "restore: $_" }
    Log ("done: {0} failure(s)" -f $script:fails)
    Stop-Transcript | Out-Null
}
