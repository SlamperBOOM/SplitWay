#Requires -RunAsAdministrator
# Setup over a running window, and uninstall with and without the user's data. Run INSIDE the lab
# VM from an elevated PowerShell, with CustomVPNClient already installed by an earlier setup:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\upgrade\run-upgrade.ps1
# 1. Starts vpnui.exe, runs the new CustomVPNClientSetup.exe /quiet over the installed version:
#    exit 0 (no restart), the window was closed, no file of the client waits for a reboot, the
#    bundle reports the new version, the service runs.
# 2. Runs the same setup again over itself: still exit 0 and the service runs.
#    Desktop shortcut: made by default, not with DesktopShortcut=0, removed by uninstall.
# 3. Uninstall: the data folder stays. Reinstall without the desktop shortcut.
# 4. Uninstall with RemoveUserData=1 (the uninstall page's checkbox): the data folder is gone.
#    The data folder is copied aside first and put back, and the client reinstalled, at the end.
# 5. Asks the tester to open Settings > Apps > CustomVPNClient > Uninstall, look at the checkbox
#    and press Cancel; the answer goes into the results file.
# Writes <lab>\results\upgrade-<time>.txt.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
$data = Join-Path $env:ProgramData 'CustomVPNClient'
$backup = Join-Path $env:TEMP 'cvpn-data-backup'
$desktopLink = Join-Path $env:PUBLIC 'Desktop\CustomVPNClient.lnk'
$res = Join-Path $lab ("results\upgrade-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Product { Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'CustomVPNClient' -and $_.BundleCachePath } | Select-Object -First 1 }
function BurnLogTail([string]$path) { if (Test-Path $path) { Log "setup log tail:`n$((Get-Content $path -Tail 40) -join "`n")" } }
# Every Apps entry named CustomVPNClient, for the log: which key, version, hidden or not, bundle or MSI.
function Entries {
    @(Get-ChildItem 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall' -ErrorAction SilentlyContinue | ForEach-Object {
        $e = Get-ItemProperty $_.PSPath
        if ($e.DisplayName -eq 'CustomVPNClient') {
            '{0} v{1} {2}{3}' -f $_.PSChildName, $e.DisplayVersion, $(if ($e.BundleCachePath) { 'bundle' } else { 'msi' }), $(if ($e.SystemComponent -eq 1) { ' hidden' } else { '' })
        }
    })
}
function Pending { @((Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager' -Name PendingFileRenameOperations -ErrorAction SilentlyContinue).PendingFileRenameOperations | Where-Object { $_ -match 'CustomVPNClient' }) }
function ServiceRunning { (Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status -eq 'Running' }
# Data files that hold the user's state (logs change on every run and are left out).
function DataFiles { @(Get-ChildItem $data -Recurse -File -ErrorAction SilentlyContinue | Where-Object { $_.FullName -notmatch '\\logs\\' } | ForEach-Object { $_.FullName.Substring($data.Length) } | Sort-Object) }

function Setup([string]$what, [string[]]$arguments) {
    $log = Join-Path $env:TEMP ("cvpn-{0}.log" -f ($what -replace '\W', '-'))
    $t0 = Get-Date
    $x = Start-Process $script:setup -ArgumentList ($arguments + @('/quiet', '/norestart', '/log', "`"$log`"")) -Wait -PassThru
    Check $what ($x.ExitCode -eq 0) ("exit {0} in {1:N0} s{2}" -f $x.ExitCode, ((Get-Date) - $t0).TotalSeconds, $(if ($x.ExitCode -eq 3010) { ' (restart requested: a file was in use)' }))
    if ($x.ExitCode -ne 0) { BurnLogTail $log }
    $x.ExitCode
}
function Uninstall([string]$what, [string[]]$extra) {
    $p = Product
    if (-not $p) { Check $what $false 'not installed'; return }
    $log = Join-Path $env:TEMP ("cvpn-{0}.log" -f ($what -replace '\W', '-'))
    $x = Start-Process $p.BundleCachePath -ArgumentList (@('/uninstall', '/quiet', '/norestart', '/log', "`"$log`"") + $extra) -Wait -PassThru
    Check $what ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
    if ($x.ExitCode -notin 0, 3010) { BurnLogTail $log }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "upgrade run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
try {
    $before = Product
    if (-not $before) { throw 'install CustomVPNClient with an earlier CustomVPNClientSetup.exe first' }
    $script:setup = Join-Path $env:TEMP 'CustomVPNClientSetup.exe' # msiexec refuses packages on \\tsclient
    Copy-Item "$bundle\CustomVPNClientSetup.exe" $script:setup -Force
    $want = (Get-Item $script:setup).VersionInfo.ProductVersion
    Log "installed $($before.DisplayVersion), setup $want"
    $files = DataFiles
    Log "data files: $($files.Count)"
    Log "Apps entries before: $((Entries) -join '; ')"

    # --- 1. setup over a running window
    Start-Process (Join-Path $dest 'vpnui.exe')
    Start-Sleep 5
    Check 'window running before setup' ([bool](Get-Process vpnui -ErrorAction SilentlyContinue)) ''
    $null = Setup 'setup over a running window' @()
    # The very setup that is installed has nothing to replace: Burn runs no MSI and leaves the
    # window alone. A rebuilt setup of the same version is a new bundle and must close it.
    if ((Product).PSChildName -eq $before.PSChildName) {
        Log 'SKIP window closed by setup: this exact setup is already installed, nothing was replaced (install an older or rebuilt one first to test this)'
    } else {
        Check 'window closed by setup' (-not (Get-Process vpnui -ErrorAction SilentlyContinue)) ''
    }
    $pend = Pending
    Check 'no file waits for a reboot' ($pend.Count -eq 0) $(if ($pend.Count) { $pend -join '; ' } else { 'none' })
    $now = Product
    Check 'new version registered' ($now -and (-not $want -or $now.DisplayVersion -eq $want)) "$($now.DisplayVersion)"
    Check 'service running' (ServiceRunning) ''
    Check 'desktop shortcut made (default)' (Test-Path $desktopLink) $desktopLink
    Check 'data kept by the upgrade' ((Compare-Object $files (DataFiles)) -eq $null) ''

    # --- 2. the same setup again
    $null = Setup 'same setup again' @()
    Check 'service running after the second setup' (ServiceRunning) ''
    $all = Entries
    $shown = @($all | Where-Object { $_ -notmatch ' hidden$' })
    Check 'one entry in Apps' ($shown.Count -eq 1) ($all -join '; ')

    # --- 3. uninstall keeps the data
    Uninstall 'uninstall (keep data)' @()
    Check 'data kept' ((DataFiles).Count -gt 0 -and (Compare-Object $files (DataFiles)) -eq $null) "$((DataFiles).Count) files"
    Check 'program files gone' (-not (Test-Path (Join-Path $dest 'vpnsvc.exe'))) ''
    Check 'desktop shortcut removed' (-not (Test-Path $desktopLink)) ''
    $null = Setup 'reinstall without desktop shortcut' @('DesktopShortcut=0')
    Check 'no desktop shortcut when unticked' (-not (Test-Path $desktopLink)) ''

    # --- 4. uninstall with the checkbox ticked
    Remove-Item $backup -Recurse -Force -ErrorAction SilentlyContinue
    Copy-Item $data $backup -Recurse -Force
    Uninstall 'uninstall (delete data)' @('RemoveUserData=1')
    Check 'data folder gone' (-not (Test-Path $data)) $(if (Test-Path $data) { "left: $((Get-ChildItem $data -Recurse -File).Count) files" } else { '' })
} catch {
    Check 'run' $false "$_"
} finally {
    # Put the lab state back whatever happened above.
    if ((Test-Path $backup) -and -not (Test-Path $data)) {
        Copy-Item $backup $data -Recurse -Force
        Log 'data folder restored from the copy'
    }
    if (-not (Product) -and $script:setup) { $null = Setup 'reinstall at the end' @() }
    Check 'data back after reinstall' ((Compare-Object $files (DataFiles)) -eq $null) "$((DataFiles).Count) files"
    Check 'service running at the end' (ServiceRunning) ''
    Check 'desktop shortcut at the end' (Test-Path $desktopLink) ''
    Remove-Item $backup -Recurse -Force -ErrorAction SilentlyContinue
}

# --- 5. the checkbox, by eye
Write-Host ''
Write-Host 'Open Settings > Apps > Installed apps > CustomVPNClient > Uninstall.'
Write-Host 'The setup window should show the checkbox "Also delete my profiles, keys, rules, settings and logs", unticked, fully readable.'
Write-Host 'Press Cancel there (do not uninstall).'
Write-Host 'Also: double-click the CustomVPNClient icon on the desktop; the window opens with the app icon.'
$a = Read-Host 'Checkbox shown, unticked and readable, and the desktop icon works? (y/n, or a note)'
Check 'uninstall page shows the checkbox (tester)' ($a -match '^y') $a

Log ("done: {0} failure(s)" -f $script:fails)
Stop-Transcript | Out-Null
