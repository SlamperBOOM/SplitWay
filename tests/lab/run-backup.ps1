#Requires -RunAsAdministrator
# Feature 009: -AuditOnly checks export and restore without reinstalling.
# Use a clean, disposable Hyper-V guest. The audit creates and removes two
# short-lived standard accounts and replaces the lab store with its backup.
# US9 validation (feature 003 T092, quickstart Q9, SC-007), run INSIDE the lab VM from an
# elevated PowerShell on a client installed by SplitwaySetup.exe, with the bundle's
# SplitwaySetup.exe next to this script:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\backup\run-backup.ps1
# 1. Exports a backup over the pipe (profiles imported from the lab folder when none exist).
# 2. Checks the file holds no plain-text key or password (001 SC-008).
# 3. Uninstalls with RemoveUserData=1 (data folder gone), reinstalls.
# 4. Imports with a wrong password (BACKUP_PASSWORD, nothing stored), then with the right one
#    in replace mode; every profile, policy and rule list matches, every profile connects.
[CmdletBinding()]
param(
    [switch]$AuditOnly,
    [switch]$PreparedPair,
    [string]$LabRoot,
    [string]$ResultsDirectory
)
$ErrorActionPreference = 'Stop'
if ($PreparedPair -and !$AuditOnly) { throw 'PreparedPair requires AuditOnly' }
$vm = Get-CimInstance Win32_ComputerSystem
if ($vm.Manufacturer -ne 'Microsoft Corporation' -or $vm.Model -ne 'Virtual Machine' -or $vm.PartOfDomain) {
    throw 'Only run on a disposable, non-domain Hyper-V lab guest'
}

$started = Get-Date
$bundle = $PSScriptRoot
$lab = if ($LabRoot) { $LabRoot } else { Split-Path (Split-Path $bundle -Parent) -Parent }
if (-not $ResultsDirectory) { $ResultsDirectory = Join-Path $bundle ('runs\{0:yyyyMMdd-HHmmss}' -f $started) }
$res = Join-Path $ResultsDirectory 'backup.txt'
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$password = 'lab-backup-' + [guid]::NewGuid().ToString('N').Substring(0, 12)
$data = Join-Path $env:ProgramData 'Splitway'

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
    $script:pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::None, [Security.Principal.TokenImpersonationLevel]::Identification)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $hello = Rpc 'hello' @{ clientVersion = 'lab-backup' }
    if ($hello.error) { throw 'service handshake failed' }
    $version = [string]$hello.result.serviceVersion
    if ($version -notmatch '^[a-zA-Z0-9._+\-]{1,64}$') { $version = 'unknown' }
    Log "Connected to Splitway service $version"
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
        if ($m.id -eq "r$script:id") {
            if ($m.error -and $m.error.code -match '^[A-Z_]{1,64}$') { Log "IPC $method $($m.error.code)" }
            return $m
        }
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
# backup profile name), policies (name, type) and each policy's rules.
function Snapshot {
    $ps = @((Rpc 'profile.list').result | Where-Object { $_ })
    $pols = @((Rpc 'policy.list').result | Where-Object { $_ })
    $polName = @{}; foreach ($p in $pols) { $polName[$p.id] = $p.name }
    $pName = @{}; foreach ($p in $ps) { $pName[$p.id] = $p.name }
    $lines = @()
    foreach ($p in $ps) { $lines += "profile $($p.name) [$($p.protocol)] $($p.server) ks=$($p.killSwitch) policy=$($polName[$p.policyId]) backup=$(if ($p.failoverProfileId) { $pName[$p.failoverProfileId] })" }
    foreach ($p in $pols) {
        $l = (Rpc 'rules.list.get' @{ id = $p.listId }).result
        $rules = ((@($l.rules | Where-Object { $_ }) | ForEach-Object { "$($_.kind):$($_.value):$($_.source)" }) -join ';')
        $lines += "policy $($p.name) mode=$($p.mode) list[$($l.name)]=$rules"
    }
    ($lines | Sort-Object) -join "`n"
}
function Setup([string[]]$arguments, [string]$what) {
    $log = Join-Path $env:TEMP "cvpn-backup-$what.log"
    $x = Start-Process $script:setup -ArgumentList ($arguments + @('/passive', '/norestart', '/log', "`"$log`"")) -Wait -PassThru
    Check "setup $what" ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
}

# CreateProcessWithLogonW limits the entire command line to 1024 characters.
# The temporary account cannot use the administrator's redirected drive or TEMP.
# Pass a short local file path. The file contains no credentials or profile data.
function New-ExportProbe([string]$path, [string]$expectedSid) {
    if ($expectedSid -notmatch '^S-1-[0-9-]+$') { throw 'Invalid probe identity' }
    $launch = [Diagnostics.ProcessStartInfo]::new()
    $launch.FileName = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
    $launch.Arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + $path + '" -ExpectedSid ' + $expectedSid
    $launch.WorkingDirectory = $env:SystemRoot
    $launch.UseShellExecute = $false
    if ($launch.FileName.Length + $launch.Arguments.Length + 4 -gt 1024) { throw 'Probe path too long' }
    $probe = @'
param([string]$ExpectedSid)
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
if ($identity.User.Value -ne $ExpectedSid) { exit 6 }
if ([Security.Principal.WindowsPrincipal]::new($identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { exit 2 }
$c = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::None, [Security.Principal.TokenImpersonationLevel]::Identification)
try {
    try { $c.Connect(10000) } catch { exit 7 }
    $out = [IO.StreamWriter]::new($c)
    $out.AutoFlush = $true
    $reader = [IO.StreamReader]::new($c)
    $request = @{v=1; id='permission'; method='backup.export'; params=@{password=[guid]::NewGuid().ToString('N')}}
    $out.WriteLine(($request | ConvertTo-Json -Compress))
    do {
        $line = $reader.ReadLine()
        if ($null -eq $line) { exit 3 }
        $reply = $line | ConvertFrom-Json
    } until ($reply.id -eq 'permission')
    if ($reply.error.code -eq 'INSUFFICIENT_RIGHTS' -and $null -eq $reply.result) { exit 0 }
    if ($null -ne $reply.result) { exit 5 }
    exit 4
} finally { $c.Dispose() }
'@
    $stream = [IO.File]::Open($path, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None)
    try {
        $bytes = [Text.Encoding]::ASCII.GetBytes($probe)
        $stream.Write($bytes, 0, $bytes.Length)
    } catch {
        $stream.Dispose()
        [IO.File]::Delete($path)
        throw
    } finally { $stream.Dispose() }
    return $launch
}

# Only a typed denial from the expected, non-admin Windows account counts.
function Test-StandardExport([int]$index) {
    $probeFile = [IO.Path]::Combine($env:ProgramData, ('Splitway-probe-' + [guid]::NewGuid().ToString('N') + '.ps1'))
    $launch = $null
    $name = 'SW009_' + [guid]::NewGuid().ToString('N').Substring(0, 10)
    $key = ConvertTo-SecureString ('Sw9!' + [guid]::NewGuid().ToString('N')) -AsPlainText -Force
    $user = $null
    $child = $null
    try {
        $user = New-LocalUser -Name $name -Password $key -AccountExpires (Get-Date).AddHours(1) -ErrorAction Stop
        $users = [Security.Principal.SecurityIdentifier]::new('S-1-5-32-545')
        if (-not (Get-LocalGroupMember -SID $users -ErrorAction Stop | Where-Object { $_.SID -eq $user.SID })) {
            Add-LocalGroupMember -SID $users -Member $user -ErrorAction Stop
        }
        $launch = New-ExportProbe $probeFile $user.SID.Value
        $launch.UserName = $name
        $launch.Domain = $env:COMPUTERNAME
        $launch.Password = $key
        Log "Starting standard account $index export check"
        $child = [Diagnostics.Process]::Start($launch)
        if (-not $child.WaitForExit(30000)) {
            $child.Kill()
            $null = $child.WaitForExit(5000)
            Log 'Standard account probe exceeded 30 seconds'
            throw 'standard export timed out'
        }
        $reason = switch ($child.ExitCode) {
            0 { 'INSUFFICIENT_RIGHTS' }
            2 { 'probe account has administrative rights' }
            3 { 'service closed the pipe' }
            4 { 'unexpected reply from backup.export' }
            5 { 'service returned export data to a standard user. Check the installed service build for 009' }
            6 { 'probe ran under the wrong identity' }
            7 { 'standard user could not open the service pipe' }
            default { "PowerShell exited with code $($child.ExitCode)" }
        }
        Check "standard account $index denied export with no archive" ($child.ExitCode -eq 0) $reason
    } finally {
        try {
            if ($child) { $child.Dispose() }
            if ($launch) { [IO.File]::Delete($probeFile) }
        } finally {
            $key.Dispose()
            if ($user) { Remove-LocalUser -SID $user.SID -Confirm:$false -ErrorAction Stop }
        }
    }
}

function Test-Restore([string]$content) {
    $settings = (Rpc 'settings.get').result
    if (-not $settings) { throw 'settings unavailable' }
    $count = @((Rpc 'profile.list').result | Where-Object { $_ }).Count
    if ($count -lt 1) { throw 'no lab profile available for backup tests' }
    $snapshot = Snapshot
    $other = if ($settings.updateCheck -eq 'off') { 'unset' } else { 'off' }
    try {
        $r = Rpc 'settings.set' @{ updateCheck = $other }
        if ($r.error) { throw 'cannot stage local update preference' }
        foreach ($mode in @('merge', 'replace')) {
            $r = Rpc 'backup.import' @{content=$content; password=[guid]::NewGuid().ToString('N'); mode=$mode}
            Check "$mode rejects bad password" ($r.error.code -eq 'BACKUP_PASSWORD') "$($r.error.code)"
            Check "$mode failure preserved data" ((Snapshot) -ceq $snapshot) ''
            $r = Rpc 'backup.export' @{password=$password}
            Check "$mode failure preserved readable keys" (-not $r.error -and !!$r.result.content) "$($r.error.code)"
        }
        $r = Rpc 'backup.import' @{content=$content; password=$password; mode='merge'}
        $merged = @((Rpc 'profile.list').result | Where-Object { $_ }).Count
        Check 'merge retained old and added all restored profiles' (-not $r.error -and $merged -eq 2*$count) "$($r.error.code)"
        $r = Rpc 'backup.export' @{password=$password}
        Check 'merge retained readable keys' (-not $r.error -and !!$r.result.content) "$($r.error.code)"
        $r = Rpc 'backup.import' @{content=$content; password=$password; mode='replace'}
        Check 'replace published original snapshot' (-not $r.error -and (Snapshot) -ceq $snapshot) "$($r.error.code)"
        $r = Rpc 'settings.get'
        Check 'replace preserved local update preference' ($r.result.updateCheck -eq $other) ''
        $r = Rpc 'backup.export' @{password=$password}
        Check 'replace retained readable keys' (-not $r.error -and !!$r.result.content) "$($r.error.code)"
    } finally {
        $r = Rpc 'settings.set' @{updateCheck = $settings.updateCheck}
        Check 'restored local preference' (-not $r.error) "$($r.error.code)"
    }
}

if (-not $AuditOnly) { Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null }
Log "Backup run on Windows $([Environment]::OSVersion.Version)"
try {
    if (-not $AuditOnly) {
        $own = Ip
        if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    }
    if (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) { throw 'Splitway is not installed: install it with SplitwaySetup.exe first' }
    $script:setup = Join-Path $env:TEMP 'SplitwaySetup.exe' # msiexec refuses \\tsclient
    if (-not $AuditOnly) { Copy-Item "$bundle\SplitwaySetup.exe" $script:setup -Force }
    Start-Service splitway-svc
    Start-Sleep 2
    Open-Pipe
    $prepared = @((Rpc 'profile.list').result | Where-Object { $_ })
    if ($PreparedPair) {
        if ($prepared.Count -ne 2 -or $prepared.protocol -notcontains 'openvpn' -or
            $prepared.protocol -notcontains 'amneziawg') { throw 'Missing prepared pair' }
    } elseif (!$prepared.Count) {
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "profile import rejected ($($r.error.code))" }
        }
    }
    $before = Snapshot
    if ($AuditOnly) {
        Test-StandardExport 1
        Test-StandardExport 2
        if ($script:fails) {
            Log 'Stopped before restore because export access checks failed'
            throw 'export access check failed'
        }
    }

    # --- 1-2 export
    $r = Rpc 'backup.export' @{ password = $password }
    if ($r.error) { throw "backup.export: $($r.error.code) $($r.error.message)" }
    $content = $r.result.content
    Check 'administrator exported an encrypted archive' (![string]::IsNullOrWhiteSpace($content)) ''
    if ($PreparedPair) {
        # Inspect the v2 envelope in memory. Do not enumerate unrelated lab files.
        $envelope = $content | ConvertFrom-Json
        $fields = ($envelope.PSObject.Properties.Name | Sort-Object) -join ','
        Check 'encrypted v2 envelope' ($fields -eq 'check,ciphertext,format,kdf,nonce,sha256,version' -and
            $envelope.format -ceq 'cvpn-backup' -and $envelope.version -eq 2 -and $envelope.kdf.name -ceq 'argon2id' -and
            [Convert]::FromBase64String($envelope.kdf.salt).Length -eq 16 -and
            [Convert]::FromBase64String($envelope.nonce).Length -eq 12 -and
            [Convert]::FromBase64String($envelope.ciphertext).Length -gt 16 -and
            !$content.Contains($password)) ''
        if ($script:fails) { throw 'Archive format' }
    } else {
        $plainHits = @()
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
            foreach ($l in [IO.File]::ReadAllLines($f.FullName)) {
                if ($l -match '^\s*(PrivateKey|PresharedKey)\s*=\s*(\S+)' -and $r.result.content.Contains($Matches[2])) { $plainHits += "$($Matches[1])" }
            }
        }
        Check 'no key from the lab configs readable in the backup (001 SC-008)' ($plainHits.Count -eq 0) ($plainHits -join ', ')
    }

    if ($AuditOnly) {
        Test-Restore $content
    } else {
        # --- 3 uninstall with data, reinstall
        $script:pipe.Dispose(); $script:pipe = $null
        Setup @('/uninstall', 'RemoveUserData=1') 'uninstall'
        Check 'data folder removed' (-not (Test-Path $data)) $data
        Setup @() 'install'
        Start-Service splitway-svc -ErrorAction SilentlyContinue
        Start-Sleep 3
        Open-Pipe
        Check 'fresh install has no profiles' (@((Rpc 'profile.list').result | Where-Object { $_ }).Count -eq 0) ''

        # --- 4 import
        $r = Rpc 'backup.import' @{ content = $content; password = 'wrong password 123'; mode = 'replace' }
        Check 'wrong password -> BACKUP_PASSWORD' ($r.error.code -eq 'BACKUP_PASSWORD') "$($r.error.code)"
        Check 'nothing stored after the wrong password' (@((Rpc 'profile.list').result | Where-Object { $_ }).Count -eq 0) ''
        $r = Rpc 'backup.import' @{ content = $content; password = $password; mode = 'replace' }
        Check 'backup.import replace' (-not $r.error) "$($r.error.code) $($r.error.message) $($r.result | ConvertTo-Json -Compress)"
        $after = Snapshot
        Check 'profiles, policies and rule lists match (SC-007)' ($after -eq $before) ''
        foreach ($p in @((Rpc 'profile.list').result | Where-Object { $_ })) {
            $null = Rpc 'session.connect' @{ profileId = $p.id }
            $s = WaitSession @('Connected', 'Disconnected') 45
            $ip = if ($s.state -eq 'Connected') { Ip } else { '' }
            Check "restored profile [$($p.protocol)] connects" ($s.state -eq 'Connected' -and $ip -ne $own -and $ip -notlike 'FAILED*') "$($s.state) $($s.lastError.code)"
            $null = Rpc 'session.disconnect'
            $null = WaitSession @('Disconnected') 20
        }
    }
} catch {
    $script:fails++
    $cause = $_.Exception.GetBaseException()
    $native = if ($cause -is [ComponentModel.Win32Exception]) { ", Win32 $($cause.NativeErrorCode)" } else { '' }
    Log "ABORTED ($($cause.GetType().Name)$native, script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) {
        if (-not $AuditOnly) { try { $null = Rpc 'session.disconnect' } catch { Log 'disconnect failed' } }
        $script:pipe.Dispose()
    }
    Log "Backup done: $script:fails failure(s)"
    if (-not $AuditOnly) { Stop-Transcript | Out-Null }
}
if ($script:fails) { exit 1 }
exit 0
