#Requires -RunAsAdministrator
# Installer, settings, and secrets validation (T105, T102, T103: quickstart V14, V15), run INSIDE
# the lab VM from an elevated PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\installer\run-installer.ps1
#   ... reboot the VM and sign in, then:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\installer\run-installer.ps1 -AfterReboot
#   powershell -ExecutionPolicy Bypass -File <lab>\run\installer\run-installer.ps1 -Uninstall
# run-t106.ps1 uses two more modes: -InstallOnly (install checks and one connect, no V14 and no
# settings) and -Final (after all other runs: connect, V14 over everything they logged, both
# settings on; the session stays connected for the crash-and-reboot step).
# Default: removes a lab-script install, runs SplitwaySetup.exe /passive, checks
# service, recovery actions, files, shortcut; imports the lab profiles if the store has none;
# connects one; V14 greps the data directory and logs.export for the lab configs' keys and
# passwords; turns on both settings (FR-024) and checks the logon entry.
# -AfterReboot (V15): the GUI started at logon hidden in the tray and the service connected the
# last profile (judged from the service log since boot); then
# both settings are turned off again and the logon entry must be gone.
# -Uninstall: the bundle's /uninstall; service, files, shortcut, logon entry, the Splitway-* adapters
# must be gone; the ovpn-dco driver package is gone unless an official OpenVPN is installed
# (feature 002 FR-006, then the official OpenVPN must still start).
# Feature 002: every engine ships inside the client. The install checks also require that no
# OpenVPN or AmneziaWG program appears that was not there before, that an official one that was
# there stays, and that every profile connects without starting anything from their folders.
# Writes <lab>\results\installer-<time>.txt. Secret values are never written to it.
param([switch]$AfterReboot, [switch]$Uninstall, [switch]$InstallOnly, [switch]$Final, [switch]$RemoveOfficial)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'Splitway'
$data = Join-Path $env:ProgramData 'Splitway'
$shortcut = Join-Path $env:ProgramData 'Microsoft\Windows\Start Menu\Programs\Splitway.lnk'
$runKey = 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run'
$res = Join-Path $lab ("results\installer-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
# Reads a file the service still has open for writing (crash.log, vpnsvc.log).
function ReadShared([string]$path) {
    $fs = [IO.File]::Open($path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]'ReadWrite, Delete')
    try { $ms = New-Object IO.MemoryStream; $fs.CopyTo($ms); , $ms.ToArray() } finally { $fs.Dispose() }
}
# Service log lines written since $since, as @{ time; line }.
function LogSince([datetime]$since) {
    $log = Join-Path $data 'logs\vpnsvc.log'
    if (-not (Test-Path $log)) { return }
    foreach ($l in ([Text.Encoding]::UTF8.GetString((ReadShared $log)) -split "`n")) {
        if ($l -match '^\{"time":"([^"]+)"') {
            $t = [DateTimeOffset]::Parse($Matches[1]).LocalDateTime
            if ($t -ge $since) { @{ time = $t; line = $l } }
        }
    }
}
function Brief($p) { "$($p.name) [$($p.protocol)] killSwitch=$($p.killSwitch)" }
function RunValue { (Get-ItemProperty $runKey -Name Splitway -ErrorAction SilentlyContinue).Splitway }
# The bundle's Apps entry (the MSI's own entry is hidden and has no BundleCachePath).
function Product { Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'Splitway' -and $_.BundleCachePath } | Select-Object -First 1 }
function BurnLogTail([string]$path) { if (Test-Path $path) { Log "setup log tail:`n$((Get-Content $path -Tail 40) -join "`n")" } }

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-installer' }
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
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}

# Secrets in the lab configs: WireGuard/AmneziaWG keys and the OpenVPN key, tls-auth/tls-crypt,
# and password lines. Amnezia vpn:// exports are compressed and not decoded here.
function LabSecrets {
    $vals = New-Object System.Collections.Generic.List[string]
    foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
        $block = ''; $n = 0
        foreach ($line in [IO.File]::ReadAllLines($f.FullName)) {
            $t = $line.Trim()
            if ($t -match '^(PrivateKey|PresharedKey)\s*=\s*(\S+)$') { $vals.Add($Matches[2]); continue }
            if ($t -match '^<(key|tls-auth|tls-crypt|auth-user-pass)>$') { $block = $Matches[1]; $n = 0; continue }
            if ($t -match '^</') { $block = ''; continue }
            if (-not $block -or $t -eq '' -or $t.StartsWith('-----') -or $t.StartsWith('#')) { continue }
            $n++
            if ($block -eq 'auth-user-pass' -and $n -eq 1) { continue } # the user name is not secret
            if ($t.Length -ge 4) { $vals.Add($t) }
        }
    }
    $vals | Sort-Object -Unique
}

function V14([string]$exported) {
    $secrets = @(LabSecrets)
    $hits = New-Object System.Collections.ArrayList
    $files = @(Get-ChildItem $data -Recurse -File -ErrorAction SilentlyContinue)
    $pem = '-----BEGIN [A-Z ]*PRIVATE KEY-----'
    foreach ($f in $files) {
        $text = [Text.Encoding]::GetEncoding(28591).GetString((ReadShared $f.FullName))
        if ($text -match $pem) { [void]$hits.Add("$($f.FullName) (PEM private key)") }
        foreach ($s in $secrets) { if ($text.Contains($s)) { [void]$hits.Add("$($f.FullName) (a lab config secret)") ; break } }
    }
    if ($exported -match $pem) { [void]$hits.Add('logs.export (PEM private key)') }
    foreach ($s in $secrets) { if ($exported.Contains($s)) { [void]$hits.Add('logs.export (a lab config secret)'); break } }
    Check 'V14 no plain-text secrets' ($hits.Count -eq 0 -and $secrets.Count -gt 0) "$($secrets.Count) lab secrets searched in $($files.Count) files and the export ($($exported.Length) chars); hits: $(if ($hits.Count) { $hits -join '; ' } else { 'none' })"
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "installer run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version), mode $(if ($AfterReboot) { 'after reboot' } elseif ($Uninstall) { 'uninstall' } elseif ($RemoveOfficial) { 'remove official programs' } elseif ($Final) { 'final' } elseif ($InstallOnly) { 'install only' } else { 'install' })"
try {
    if ($Uninstall) {
        $p = Product
        if (-not $p) { throw 'Splitway is not installed by SplitwaySetup.exe' }
        $rec = Get-ItemProperty 'HKLM:\SOFTWARE\Splitway' -ErrorAction SilentlyContinue
        $ourInf, $shared = $rec.DcoDriver, ($rec.DcoDriverShared -eq 1)
        Log "our driver package: $ourInf, shared before install: $shared"
        $burnLog = Join-Path $env:TEMP 'cvpn-uninstall.log'
        $x = Start-Process $p.BundleCachePath -ArgumentList '/uninstall', '/passive', '/norestart', '/log', "`"$burnLog`"" -Wait -PassThru
        Check 'setup /uninstall' ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
        if ($x.ExitCode -notin 0, 3010) { BurnLogTail $burnLog }
        Check 'Apps entry removed' (-not (Product)) ''
        Check 'service removed' (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) ''
        Check 'files removed' (-not (Test-Path "$dest\splitway-svc.exe")) "$dest"
        Check 'shortcut removed' (-not (Test-Path $shortcut)) ''
        Check 'logon entry removed' (-not (RunValue)) "$(RunValue)"
        Check 'no engine process left' (@(Get-Process splitway-core, sing-box, openvpn -ErrorAction SilentlyContinue).Count -eq 0) ''
        Check 'no own adapters left' (@(Get-NetAdapter -Name Splitway-AmneziaWG, Splitway-OpenVPN, cvpn-awg, cvpn-ovpn -ErrorAction SilentlyContinue).Count -eq 0) ''
        $official = $shared -or (Test-Path 'HKLM:\SOFTWARE\OpenVPN') # the FR-006 keep rule
        # Only the package the client recorded counts; an official program may leave its own.
        $dco = [bool]$ourInf -and [bool]((& pnputil.exe /enum-drivers) -match "\b$([regex]::Escape($ourInf))\b")
        $recorded = [bool](Get-ItemProperty 'HKLM:\SOFTWARE\Splitway' -Name DcoDriver -ErrorAction SilentlyContinue)
        Check 'driver record kept exactly when the package is kept' ($recorded -eq $dco) "record $recorded, package $dco"
        if ($official) {
            # The rule follows the registry key, which an official uninstall may leave behind.
            Check 'ovpn-dco driver kept (shared, or HKLM\SOFTWARE\OpenVPN exists)' $dco ''
            if (Test-Path "$env:ProgramFiles\OpenVPN\bin\openvpn.exe") {
                $ver = & "$env:ProgramFiles\OpenVPN\bin\openvpn.exe" --version 2>&1 | Select-Object -First 1
                Check 'official OpenVPN still runs' ("$ver" -match '^OpenVPN 2') "$ver"
            }
        } else {
            Check 'ovpn-dco driver package removed' (-not $dco) ''
        }
        Log "data directory kept (profiles): $(Test-Path $data)"
        return
    }

    if ($RemoveOfficial) {
        # Feature 002 US2 scenario 3: the client must not need the official programs at all.
        $all = @(Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*', 'HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue |
            Where-Object { $_.DisplayName -match '^(OpenVPN|AmneziaWG)' -and $_.DisplayName -notmatch 'Connect|CustomVPN' })
        Log "official entries: $(($all | ForEach-Object { "$($_.DisplayName) [$($_.PSChildName)]" }) -join '; ')"
        $apps = @($all | Where-Object { $_.PSChildName -match '^\{[0-9A-Fa-f-]+\}$' })
        if ($apps.Count -eq 0) { Log 'no official OpenVPN or AmneziaWG installed; nothing to remove' }
        foreach ($a in $apps) {
            $x = Start-Process msiexec.exe -ArgumentList '/x', $a.PSChildName, '/qn', '/norestart' -Wait -PassThru
            Check "removed $($a.DisplayName)" ($x.ExitCode -in 0, 3010, 1605) "exit $($x.ExitCode)"
        }
        Check 'official programs gone' (-not (Test-Path "$env:ProgramFiles\OpenVPN\bin\openvpn.exe") -and -not (Test-Path "$env:ProgramFiles\AmneziaWG\amneziawg.exe")) ''
        Open-Pipe
        foreach ($q in @((Rpc 'profile.list').result | Where-Object { $_ })) {
            $t0 = Get-Date
            $null = Rpc 'session.connect' @{ profileId = $q.id }
            $s = WaitSession @('Connected', 'Disconnected') 40
            $ip = ((& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line)
            Check "connect without the official programs $(Brief $q)" ($s.state -eq 'Connected' -and $ip) ("{0} in {1:N1} s{2}" -f $s.state, ((Get-Date) - $t0).TotalSeconds, $(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" }))
            $null = Rpc 'session.disconnect'
            $null = WaitSession @('Disconnected') 15
        }
        return
    }

    if ($AfterReboot) {
        $boot = (Get-CimInstance Win32_OperatingSystem).LastBootUpTime
        Log "booted $boot"
        if (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) { throw 'the Splitway service is not installed; run the install step first' }
        # Explorer runs the Run key 1-2.5 min after logon (Shell-Core 9707); 002 runs 8-10 checked
        # before that. Wait for Explorer to start the entry, up to 5 min.
        $t0 = Get-Date
        do {
            $ui = @(Get-CimInstance Win32_Process -Filter "Name='splitway-ui.exe'")
            $ran = @(Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-Shell-Core/Operational'; Id = 9708; StartTime = $boot } -ErrorAction SilentlyContinue | Where-Object { $_.Message -match 'splitway-ui' })
            if ($ui.Count -gt 0 -or $ran.Count -gt 0) { break }
            Start-Sleep 5
        } while (((Get-Date) - $t0).TotalSeconds -lt 300)
        if ($ran.Count -gt 0 -and $ui.Count -eq 0) { Start-Sleep 2; $ui = @(Get-CimInstance Win32_Process -Filter "Name='splitway-ui.exe'") }
        Check 'V15 GUI started at logon' ($ui.Count -gt 0) ("logon entry: {0}; waited {1:N0} s; Explorer done with it (9708, logged 7-30 s after the start): {2}" -f (RunValue), ((Get-Date) - $t0).TotalSeconds, $(if ($ran) { "{0:HH:mm:ss}" -f $ran[0].TimeCreated } else { 'no' }))
        Check 'V15 GUI started in the tray' (@($ui | Where-Object { $_.CommandLine -match '--tray' }).Count -gt 0) "$($ui.CommandLine -join '; ')"
        if ($ui.Count -eq 0) { # 002 clean VM run: not started, no clue why
            $ev = @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; StartTime = $boot } -ErrorAction SilentlyContinue |
                Where-Object { $_.Message -match 'splitway-ui' } | Select-Object -First 5)
            Log "vpnui events since boot: $(if ($ev) { ($ev | ForEach-Object { "[$($_.Id)] $($_.Message -replace '\s+', ' ')" }) -join ' | ' } else { 'none' })"
        }
        Open-Pipe
        $set = (Rpc 'settings.get').result
        # Judged from the service log since boot: the user may have disconnected before this run.
        $since = @(LogSince $boot)
        $start = $since | Where-Object { $_.line -match '"msg":"service starting"' } | Select-Object -First 1
        $auto = $since | Where-Object { $_.line -match '"msg":"connect on start' } | Select-Object -First 1
        $up = if ($auto) { $since | Where-Object { $_.time -ge $auto.time -and $_.line -match '"state":"Connected"' -and $_.line.Contains($set.lastProfileId) } | Select-Object -First 1 }
        $fail = if ($auto) { $since | Where-Object { $_.time -ge $auto.time -and $_.line -match '"lastError"|"level":"ERROR"' } | Select-Object -First 1 }
        $s = (Rpc 'session.status').result
        Check 'V15 connected the last profile' ([bool]$up) ("service start {0:HH:mm:ss}, connect on start {1:HH:mm:ss}, connected {2:HH:mm:ss} ({3:N1} s); state now {4}{5}" -f $start.time, $auto.time, $up.time, $(if ($up) { ($up.time - $auto.time).TotalSeconds } else { 0 }), $s.state, $(if ($fail) { "; first error: $($fail.line)" }))
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 15
        $r = Rpc 'settings.set' @{ startWithWindows = $false; connectOnStart = $false }
        Check 'settings off again' (-not $r.error -and -not $r.result.startWithWindows -and -not $r.result.connectOnStart) "$($r.error.code) $($r.error.message)"
        Check 'logon entry removed' (-not (RunValue)) "$(RunValue)"
        # V13 second half: run-t106 killed the service and the GUI mid-session right before this reboot.
        $trace = (& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line
        Check 'V13 internet works after the reboot' ([bool]$trace) "$trace"
        return
    }

    if ($Final) {
        Open-Pipe
        $p = @((Rpc 'profile.list').result | Where-Object { $_ }) | Select-Object -First 1
        if (-not $p) { throw 'no profile' }
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 40
        Check 'connect before the reboot' ($s.state -eq 'Connected') "$(Brief $p): $($s.state)$(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" })"
        $exp = Rpc 'logs.export'
        Check 'logs.export' (-not $exp.error -and $exp.result.content -match '=== vpnsvc.log ===') "$($exp.error.code) $($exp.result.content.Length) chars"
        V14 ([string]$exp.result.content)
        $r = Rpc 'settings.set' @{ startWithWindows = $true; connectOnStart = $true }
        Check 'settings on' (-not $r.error -and $r.result.startWithWindows -and $r.result.connectOnStart -and $r.result.lastProfileId -eq $p.id) "$($r.error.code) $($r.error.message) last $($r.result.lastProfileId)"
        Check 'logon entry' ((RunValue) -eq "`"$dest\splitway-ui.exe`" --tray") "$(RunValue)"
        return
    }

    # --- remove a lab-script install (same folder, service registered by hand)
    if ((Get-Service splitway-svc -ErrorAction SilentlyContinue) -and -not (Product)) {
        Stop-Service splitway-svc -Force -ErrorAction SilentlyContinue
        if (Test-Path "$dest\splitway-svc.exe") {
            & "$dest\splitway-svc.exe" uninstall 2>&1 | Out-Null
            Log "removed the lab-script install"
        } else { # a rolled-back setup before 0.2.11 left the service registered without files
            & sc.exe delete Splitway | Out-Null
            Log "removed a service registration without files"
        }
        Start-Sleep 2
        Remove-Item $dest -Recurse -Force -ErrorAction SilentlyContinue
    }

    $officialBefore = @{ OpenVPN = (Test-Path "$env:ProgramFiles\OpenVPN\bin\openvpn.exe"); AmneziaWG = (Test-Path "$env:ProgramFiles\AmneziaWG\amneziawg.exe") }
    Log "official programs before setup: OpenVPN $($officialBefore.OpenVPN), AmneziaWG $($officialBefore.AmneziaWG)"

    # --- install through the setup exe, as a user would (local copy: msiexec refuses \\tsclient)
    $setup = Join-Path $env:TEMP 'SplitwaySetup.exe'
    Copy-Item "$bundle\SplitwaySetup.exe" $setup -Force
    $burnLog = Join-Path $env:TEMP 'cvpn-setup.log'
    $t0 = Get-Date
    $x = Start-Process $setup -ArgumentList '/passive', '/norestart', '/log', "`"$burnLog`"" -Wait -PassThru
    Check 'SplitwaySetup.exe' ($x.ExitCode -in 0, 3010) ("exit {0} in {1:N0} s{2}" -f $x.ExitCode, ((Get-Date) - $t0).TotalSeconds, $(if ($x.ExitCode -eq 3010) { ' (restart requested)' }))
    if ($x.ExitCode -notin 0, 3010) { BurnLogTail $burnLog; throw 'setup failed' }

    $svc = Get-Service splitway-svc -ErrorAction SilentlyContinue
    Check 'service installed and running' ($svc -and $svc.Status -eq 'Running') "$($svc.Status)"
    # FailureActions (SERVICE_FAILURE_ACTIONS): action array at byte 20, 8 bytes each, type 1 = restart.
    # Read from the registry because sc.exe qfailure output is localized.
    $fa = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Services\splitway-svc' -ErrorAction SilentlyContinue).FailureActions
    $acts = if ($fa -and $fa.Length -ge 20) { @(for ($i = 20; $i + 8 -le $fa.Length; $i += 8) { "type $([BitConverter]::ToUInt32($fa, $i)) after $([BitConverter]::ToUInt32($fa, $i + 4)) ms" }) } else { @() }
    Check 'restart on failure' ($acts.Count -gt 0 -and $acts[0] -like 'type 1 *') ($acts -join ', ')
    $manifest = Get-Content -Raw -LiteralPath (Join-Path $dest 'engines\engines.lock') | ConvertFrom-Json
    $plane = $manifest.engines | Where-Object name -eq 'sing-box'
    $image = if ($plane.binaries.'splitway-core.exe') { 'splitway-core.exe' } else { 'sing-box.exe' }
    foreach ($f in 'splitway-svc.exe', 'splitway-ui.exe', 'wintun.dll', 'engines\engines.lock', "engines\sing-box\$image", 'engines\sing-box\libcronet.dll',
        'engines\openvpn\openvpn.exe', 'engines\openvpn\tapctl.exe', 'engines\openvpn\libcrypto-3-x64.dll', 'engines\openvpn\libssl-3-x64.dll',
        'engines\openvpn\libpkcs11-helper-1.dll', 'engines\openvpn\vcruntime140.dll', 'engines\ovpn-dco\ovpn-dco.inf',
        'licenses\README.txt', 'licenses\SOURCE-OFFER.txt') {
        Check "file $f" (Test-Path (Join-Path $dest $f)) ''
    }
    Check 'Start menu shortcut' (Test-Path $shortcut) $shortcut
    # Setup prepares one adapter for all OpenVPN profiles.
    $dcoNames = @(& "$dest\engines\openvpn\tapctl.exe" list --hwid ovpn-dco 2>$null | ForEach-Object { $f = "$_".Trim() -split "`t"; if ($f.Count -ge 2) { $f[1].Trim() } })
    $clientDco = @($dcoNames | Where-Object { $_ -like 'Splitway-OpenVPN*' -or $_ -eq 'cvpn-ovpn' })
    Check 'exactly one Splitway-OpenVPN adapter after setup' ($clientDco.Count -eq 1 -and $clientDco[0] -eq 'Splitway-OpenVPN') "ovpn-dco adapters: $($dcoNames -join ', ')"
    $dcoRec = (Get-ItemProperty 'HKLM:\SOFTWARE\Splitway' -Name DcoDriver -ErrorAction SilentlyContinue).DcoDriver
    Check 'driver record and package in the driver store' ([bool]$dcoRec -and (Test-Path (Join-Path $env:windir "INF\$dcoRec"))) "$dcoRec"
    $oldPkgs = @(Get-ChildItem (Join-Path $env:windir 'INF') -Filter 'oem*.inf' | Where-Object { $_.Name -ne $dcoRec -and (Select-String -Path $_.FullName -Pattern 'ovpn-dco' -SimpleMatch -Quiet) })
    Log "other ovpn-dco packages in the driver store (an official OpenVPN, or ours before T068): $(($oldPkgs | ForEach-Object { $_.Name }) -join ', ')"
    foreach ($n in 'OpenVPN', 'AmneziaWG') {
        $now = Test-Path "$env:ProgramFiles\$n"
        $apps = @(Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -like "$n*" })
        if ($officialBefore[$n]) { Check "official $n still installed" ($now -and $apps.Count -gt 0) '' }
        else { Check "no $n program installed" (-not $now -and $apps.Count -eq 0 -and -not (Get-Service "$n*" -ErrorAction SilentlyContinue)) '' }
    }
    Check 'no 0.1.x AmneziaWG tunnel service' (-not (Get-Service 'AmneziaWGTunnel$cvpn-awg' -ErrorAction SilentlyContinue)) ''
    Check 'Apps entry' ([bool](Product)) "$((Product).DisplayVersion)"

    Open-Pipe
    $set = (Rpc 'settings.get').result
    Log "settings before: startWithWindows $($set.startWithWindows), connectOnStart $($set.connectOnStart)"
    # 003 keepRunning: on keeps the service Automatic, off leaves it Manual for the GUI to start.
    $wantStart = if ($set.keepRunning) { 'Automatic' } else { 'Manual' }
    Check "service start type follows keepRunning ($($set.keepRunning))" ((Get-Service splitway-svc).StartType -eq $wantStart) "$((Get-Service splitway-svc).StartType)"
    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    if ($profiles.Count -eq 0) {
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "import $($f.Name): $($r.error.code)" } else { $profiles += $r.result.profile }
        }
    }
    Log "profiles: $(($profiles | ForEach-Object { Brief $_ }) -join '; ')"
    $p = $profiles | Select-Object -First 1
    if (-not $p) { throw 'no profile to connect' }
    foreach ($q in $profiles) {
        $t0 = Get-Date
        $null = Rpc 'session.connect' @{ profileId = $q.id }
        $s = WaitSession @('Connected', 'Disconnected') 40
        Check "connect after install $(Brief $q)" ($s.state -eq 'Connected') ("{0} in {1:N1} s{2}" -f $s.state, ((Get-Date) - $t0).TotalSeconds, $(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" }))
        # The official programs' own GUI and services may run on their own (lab 2026-12-02); only
        # an engine carrying our tunnel counts: their openvpn.exe, or amneziawg.exe for cvpn-awg.
        $foreign = @(Get-CimInstance Win32_Process | Where-Object {
                ($_.Name -eq 'openvpn.exe' -and $_.ExecutablePath -like "$env:ProgramFiles\OpenVPN\*") -or
                ($_.Name -eq 'amneziawg.exe' -and $_.CommandLine -match 'cvpn-awg') })
        Check 'no official engine process used' ($foreign.Count -eq 0) "$(($foreign | ForEach-Object { $_.Name }) -join ', ')"
        $connectedDco = if ($q.protocol -eq 'openvpn') { Get-NetAdapter -Name Splitway-OpenVPN -ErrorAction SilentlyContinue }
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 15
        if ($q.protocol -eq 'openvpn') {
            $idleDco = Get-NetAdapter -Name Splitway-OpenVPN -ErrorAction SilentlyContinue
            Check 'OpenVPN adapter reused after disconnect' ($connectedDco -and $idleDco -and $idleDco.InterfaceGuid -eq $connectedDco.InterfaceGuid) "GUID $($idleDco.InterfaceGuid)"
        }
    }
    if ($InstallOnly) {
        # Connect on start would reconnect after every service restart the later runs cause.
        $r = Rpc 'settings.set' @{ startWithWindows = $false; connectOnStart = $false }
        Check 'settings off for the test runs' (-not $r.error) "$($r.error.code) $($r.error.message)"
        return
    }

    $exp = Rpc 'logs.export'
    Check 'logs.export' (-not $exp.error -and $exp.result.content -match '=== vpnsvc.log ===') "$($exp.error.code) $($exp.result.content.Length) chars"
    V14 ([string]$exp.result.content)

    $r = Rpc 'settings.set' @{ startWithWindows = $true; connectOnStart = $true }
    Check 'settings on' (-not $r.error -and $r.result.startWithWindows -and $r.result.connectOnStart -and $r.result.lastProfileId -eq $p.id) "$($r.error.code) $($r.error.message) last $($r.result.lastProfileId)"
    Check 'logon entry' ((RunValue) -eq "`"$dest\splitway-ui.exe`" --tray") "$(RunValue)"
    Log "NEXT: reboot the VM, sign in, and run this script with -AfterReboot (V15)."
} catch {
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
    $script:fails++
} finally {
    if ($script:pipe) { $script:pipe.Dispose() }
    Log "service: $((Get-Service splitway-svc -ErrorAction SilentlyContinue).Status)"
    $log = Join-Path $data 'logs\vpnsvc.log'
    if ($script:fails -and (Test-Path $log)) { Log "service log tail:`n$((Get-Content $log -Tail 30) -join "`n")" }
    $crash = Join-Path $data 'logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "crash.log:`n$((& { $l = @(Get-Content $crash); $i = 0; for ($k = $l.Count - 1; $k -ge 0; $k--) { if ($l[$k] -match '^(panic|fatal error|Exception)') { $i = $k; break } }; $l[$i..([Math]::Min($i + 60, $l.Count - 1))] }) -join "`n")" }
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started.AddMinutes(-5) })
        Log "Defender detections: $($d.Count) $(($d | ForEach-Object { "$((Get-MpThreat -ThreatID $_.ThreatID).ThreatName) on $($_.Resources -join ';')" }) -join ' | ')"
    } catch { Log "Defender query failed: $_" }
    Log "done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
