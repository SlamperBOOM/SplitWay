#Requires -RunAsAdministrator
# US9 validation (feature 003 T092, quickstart Q9, SC-007), run INSIDE the lab VM from an
# elevated PowerShell on a client installed by CustomVPNClientSetup.exe, with the bundle's
# CustomVPNClientSetup.exe next to this script:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\backup\run-backup.ps1
# 1. Exports a backup over the pipe (profiles imported from the lab folder when none exist).
# 2. Checks the file holds no plain-text key or password (001 SC-008).
# 3. Uninstalls with RemoveUserData=1 (data folder gone), reinstalls.
# 4. Imports with a wrong password (BACKUP_PASSWORD, nothing stored), then with the right one
#    in replace mode; every profile, policy and rule list matches, every profile connects.
# Writes <lab>\results\backup-<time>.txt. The backup file stays in %TEMP% only for the run.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$res = Join-Path $lab ("results\backup-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$password = 'lab-backup-' + [guid]::NewGuid().ToString('N').Substring(0, 12)
$backupFile = Join-Path $env:TEMP 'cvpn-lab.cvpnbackup'
$data = Join-Path $env:ProgramData 'CustomVPNClient'

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Ip {
    $out = & curl.exe -s --max-time 6 'https://1.1.1.1/cdn-cgi/trace' 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-backup' }
}
function Rpc([string]$method, $params) {
    $script:id++
    $req = [ordered]@{ v = 1; id = "r$script:id"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(60000)) { throw "no answer from the service to $method within 60 s" }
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
# Snapshot names what must survive: profiles (name, protocol, server, kill switch, policy name,
# backup profile name), policies (name, mode, local network) and each list's rules.
function Snapshot {
    $ps = @((Rpc 'profile.list').result | Where-Object { $_ })
    $pols = @((Rpc 'policy.list').result | Where-Object { $_ })
    $polName = @{}; foreach ($p in $pols) { $polName[$p.id] = $p.name }
    $pName = @{}; foreach ($p in $ps) { $pName[$p.id] = $p.name }
    $lines = @()
    foreach ($p in $ps) { $lines += "profile $($p.name) [$($p.protocol)] $($p.server) ks=$($p.killSwitch) policy=$($polName[$p.policyId]) backup=$(if ($p.failoverProfileId) { $pName[$p.failoverProfileId] })" }
    foreach ($p in $pols) {
        $bl = (Rpc 'rules.list.get' @{ id = $p.blacklistListId }).result
        $wl = (Rpc 'rules.list.get' @{ id = $p.whitelistListId }).result
        $rules = { param($l) ((@($l.rules | Where-Object { $_ }) | ForEach-Object { "$($_.kind):$($_.value):$($_.source)" }) -join ';') }
        $lines += "policy $($p.name) mode=$($p.mode) local=$($p.allowLocalNetwork) blacklist[$($bl.name)]=$(& $rules $bl) whitelist[$($wl.name)]=$(& $rules $wl)"
    }
    ($lines | Sort-Object) -join "`n"
}
function Setup([string[]]$arguments, [string]$what) {
    $log = Join-Path $env:TEMP "cvpn-backup-$what.log"
    $x = Start-Process $script:setup -ArgumentList ($arguments + @('/passive', '/norestart', '/log', "`"$log`"")) -Wait -PassThru
    Check "setup $what" ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US9 backup run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
try {
    $own = Ip
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    if (-not (Get-Service CustomVPNClient -ErrorAction SilentlyContinue)) { throw 'CustomVPNClient is not installed: install it with CustomVPNClientSetup.exe first' }
    $script:setup = Join-Path $env:TEMP 'CustomVPNClientSetup.exe' # msiexec refuses \\tsclient
    Copy-Item "$bundle\CustomVPNClientSetup.exe" $script:setup -Force
    Start-Service CustomVPNClient
    Start-Sleep 2
    Open-Pipe
    if (@((Rpc 'profile.list').result | Where-Object { $_ }).Count -eq 0) {
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "import $($f.Name): $($r.error.code) $($r.error.message)" }
        }
    }
    $before = Snapshot
    Log "before:`n$before"

    # --- 1-2 export
    $r = Rpc 'backup.export' @{ password = $password }
    if ($r.error) { throw "backup.export: $($r.error.code) $($r.error.message)" }
    [IO.File]::WriteAllText($backupFile, $r.result.content)
    Log ("backup file: {0:N0} bytes" -f (Get-Item $backupFile).Length)
    $plainHits = @()
    foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
        foreach ($l in [IO.File]::ReadAllLines($f.FullName)) {
            if ($l -match '^\s*(PrivateKey|PresharedKey)\s*=\s*(\S+)' -and $r.result.content.Contains($Matches[2])) { $plainHits += "$($f.Name) $($Matches[1])" }
        }
    }
    Check 'no key from the lab configs readable in the backup (001 SC-008)' ($plainHits.Count -eq 0) ($plainHits -join ', ')

    # --- 3 uninstall with data, reinstall
    $script:pipe.Dispose(); $script:pipe = $null
    Setup @('/uninstall', 'RemoveUserData=1') 'uninstall'
    Check 'data folder removed' (-not (Test-Path $data)) $data
    Setup @() 'install'
    Start-Service CustomVPNClient -ErrorAction SilentlyContinue
    Start-Sleep 3
    Open-Pipe
    Check 'fresh install has no profiles' (@((Rpc 'profile.list').result | Where-Object { $_ }).Count -eq 0) ''

    # --- 4 import
    $content = [IO.File]::ReadAllText($backupFile)
    $r = Rpc 'backup.import' @{ content = $content; password = 'wrong password 123'; mode = 'replace' }
    Check 'wrong password -> BACKUP_PASSWORD' ($r.error.code -eq 'BACKUP_PASSWORD') "$($r.error.code)"
    Check 'nothing stored after the wrong password' (@((Rpc 'profile.list').result | Where-Object { $_ }).Count -eq 0) ''
    $r = Rpc 'backup.import' @{ content = $content; password = $password; mode = 'replace' }
    Check 'backup.import replace' (-not $r.error) "$($r.error.code) $($r.error.message) $($r.result | ConvertTo-Json -Compress)"
    $after = Snapshot
    Check 'profiles, policies and rule lists match (SC-007)' ($after -eq $before) $(if ($after -ne $before) { "after:`n$after" } else { 'identical' })
    foreach ($p in @((Rpc 'profile.list').result | Where-Object { $_ })) {
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 45
        $ip = if ($s.state -eq 'Connected') { Ip } else { '' }
        Check "restored $($p.name) [$($p.protocol)] connects" ($s.state -eq 'Connected' -and $ip -ne $own -and $ip -notlike 'FAILED*') "$($s.state) $($s.lastError.code) $ip"
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 20
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) { try { $null = Rpc 'session.disconnect' } catch { Log "disconnect failed: $_" } }
    Remove-Item $backupFile -Force -ErrorAction SilentlyContinue
    Log "service: $((Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status); address $(Ip)"
    $log = Join-Path $data 'logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1000 | Where-Object { $_ -notmatch 'openvpn management' } | Select-Object -Last 120) -join "`n")" } else { Log 'no service log' }
    Log "US9 backup done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
