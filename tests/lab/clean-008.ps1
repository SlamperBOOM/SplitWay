# Loaded only by run-008.ps1 after its guest, privilege and tool checks.
# Pinned to the actual bundle produced by 20261214T210502023Z-7a272ecf.
$setupHash = 'EB84516FE69CD41AC9B31744C56B5337F14618580C41B2D9E02EFE953DC77E38'
$serviceHash = 'AD8E5D9F3EF3E13889C16DF7A33C9E06B373C3A30B38619BF26D39A26D65177B'
$uiHash = '4345598F191C32DCFE7007B1231C701DB39738D4D51F55777416CEA9104F89AD'

function Start-CleanStep([string]$Name) {
    $script:step = $Name
    $report.active = $Name
    Save-Report
    Write-Host "008 $Name"
}

function Get-CleanVerdict($Checks) {
    $code = Get-Verdict $Checks
    if ($code) { return $code }
    foreach ($required in 'install','repeat setup','keep data','no desktop shortcut','policy migration','purge test data',
        'final install','autostart setting','Prepare','Backup','service restart','dns','004','Policies',
        'Proxy','Subscription','Failover','final service state','candidate files') {
        if (@($Checks | Where-Object { $_.name -eq $required }).Count -ne 1) { return 2 }
    }
    return 0
}

function Test-CleanEvidence([string]$Stage, [int]$Code, [string]$Text) {
    if ($Code -notin 0,2 -or $Text -match '\b(FAIL |FAIL=[1-9]|ABORTED|[1-9]\d* failure\(s\))') { return 1 }
    if ($Code -eq 2 -or !$Text -or $Text -match '\bINCOMPLETE( |=True)') { return 2 }
    if ($Stage -eq 'Backup') {
        if ($Text -notmatch 'Backup done: 0 failure\(s\)\s*\z') { return 2 }
        foreach ($label in 'standard account 1 denied export with no archive','standard account 2 denied export with no archive',
            'administrator exported an encrypted archive','encrypted v2 envelope','merge rejects bad password','replace rejects bad password',
            'merge failure preserved data','replace failure preserved data','merge retained old and added all restored profiles',
            'merge retained readable keys','replace published original snapshot','replace preserved local update preference',
            'replace retained readable keys','restored local preference') {
            if (!$Text.Contains("PASS $label")) { return 2 }
        }
        return 0
    }
    if ($Text -notmatch "\b008 $Stage PASS=([1-9]\d*) FAIL=0 INCOMPLETE=False\s*\z") { return 2 }
    if ([regex]::Matches($Text, '(?m)^PASS ').Count -ne [int]$Matches[1]) { return 2 }
    $labels = switch ($Stage) {
        'Prepare' { 'amneziawg IPv4 egress differs from direct'; 'openvpn IPv4 egress differs from direct'; 'openvpn direct egress restored' }
        'Policies' { 'blacklist still connected to test profile'; 'whitelist still connected to test profile' }
        'Proxy' { 'proxy imported'; 'blacklisted egress'; 'proxy reconnect ms=' }
        'Subscription' { 'subscription URL private'; 'refresh preserves IDs'; 'live refresh stable' }
        'Failover' { 'single primary to backup event'; 'three primary attempts count=3'; 'backup connected ms=' }
        default { return 1 }
    }
    if ($Stage -in 'Prepare','Policies') { $labels += 'VPN off, both profiles retained' }
    else { $labels += 'original profiles policies subscriptions and disconnected state restored'; $labels += 'direct egress restored' }
    foreach ($label in $labels) {
        if (!$Text.Contains("PASS $label")) { return 2 }
    }
    return 0
}

function Invoke-CleanChild([string]$Stage) {
    $options = " -VM -Stage $Stage"
    if ($Stage -eq 'Backup') {
        $scriptName = 'run-backup.ps1'
        $outputName = 'backup.txt'
        $options = ' -AuditOnly -PreparedPair'
    } else {
        $group = if ($Stage -in 'Prepare','Policies') { 'profiles' } else { 'connections' }
        $scriptName = "$group-008.ps1"
        $outputName = "$group-$Stage.txt"
    }
    $path = [IO.Path]::Combine($out, $outputName)
    if ([IO.File]::Exists($path)) { throw 'EXISTING_LOG' }
    $code = Invoke-LabChild $Stage ([IO.Path]::Combine($kitDir, $scriptName)) $options
    $log = if ([IO.File]::Exists($path)) { [IO.File]::ReadAllText($path) } else { '' }
    $result = Test-CleanEvidence $Stage $code $log
    $reason = @('OBSERVED','STAGE_FAILED','MISSING_EVIDENCE')[$result]
    Add-Result $Stage $result $reason $code
    if ($log) { $report.checks[-1].log = $outputName }
}

# Read only the fields needed for assertions. Neither RPC responses nor IPC
# error details are copied to disk. A disconnected session is mandatory.
function Get-CleanView([hashtable]$Change, [ValidateSet('Check','Finish')][string]$Migration) {
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::Asynchronous)
    try {
        $pipe.Connect(30000)
        $reader = [IO.StreamReader]::new($pipe)
        $writer = [IO.StreamWriter]::new($pipe)
        $writer.AutoFlush = $true
        $version = (Invoke-Service 'hello' @{clientVersion='lab-008'}).serviceVersion
        if ($version -ne $ExpectedVersion) { throw 'WRONG_CANDIDATE' }
        $status = Invoke-Service 'session.status'
        if ($status.state -ne 'Disconnected') { throw 'VPN_ACTIVE' }
        if ($ResumeRun -and !$report.Contains('statusBeforeRetry')) {
            $report.statusBeforeRetry = Get-ConnectDiagnostic $status.lastError
        }
        $profiles = @(Invoke-Service 'profile.list' | Where-Object { $_ })
        $policies = @(Invoke-Service 'policy.list' | Where-Object { $_ })
        $subs = @(Invoke-Service 'subscription.list' | Where-Object { $_ })
        if ($Migration) { return Confirm-Migration $Migration $profiles $policies $subs }
        if ($Change) { $null = Invoke-Service 'settings.set' $Change }
        $settings = Invoke-Service 'settings.get'
        if (!$settings.updateCheck) { throw 'SETTINGS_UNAVAILABLE' }
        return @{ version=$version; update=$settings.updateCheck; autostart=$settings.startWithWindows
            profiles=$profiles.Count; policies=$policies.Count; subs=$subs.Count
            saved=@($profiles | ForEach-Object { "$($_.id)|$($_.protocol)|$($_.killSwitch)|$($_.policyId)|$($_.failoverProfileId)" } | Sort-Object)
        }
    } finally { $pipe.Dispose() }
}

function Assert-EmptyGuest($State) {
    if (!$State -or $State.profiles -ne 0 -or $State.policies -ne 0 -or $State.subs -ne 0) { throw 'STORE_NOT_EMPTY' }
}

function Assert-PurgeAllowed([bool]$Owned, $State, [string]$Marker, [string]$Run) {
    if (!$Owned -or !$Run -or $Marker -cne $Run) { throw 'UNOWNED_DATA' }
    Assert-EmptyGuest $State
    if ($State.update -ne 'off') { throw 'TEST_PREFERENCE_MISSING' }
}

function Get-RegisteredApps {
    foreach ($base in 'HKLM:\SOFTWARE','HKLM:\SOFTWARE\WOW6432Node') {
        Get-ItemProperty "$base\Microsoft\Windows\CurrentVersion\Uninstall\*" -ErrorAction SilentlyContinue |
            Where-Object { $_.DisplayName -in 'Splitway','CustomVPNClient' -and $_.SystemComponent -ne 1 }
    }
}

function Assert-CleanImage {
    $image = Get-ServiceBuild
    if ($image.path -ne $svcPath -or $image.hash -ne $serviceHash -or (Get-Sha256 $ui) -ne $uiHash) { throw 'UNEXPECTED_CANDIDATE_IMAGE' }
    if (@(Get-KitGui $ui).Count) { throw 'CLOSE_GUI_IN_GUEST' }
    $pending = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager' -Name PendingFileRenameOperations -ErrorAction SilentlyContinue).PendingFileRenameOperations
    if (@($pending | Where-Object { $_ -match '\\Splitway\\' }).Count) { throw 'RESTART_PENDING' }
}

function Invoke-VerifiedSetup([string[]]$Extra = @()) {
    if ((Get-Sha256 $setup) -ne $setupHash) { throw 'INSTALLER_HASH' }
    $options = @('/quiet','/norestart','/log',"$kitDir\setup.log") + $Extra
    $null = Invoke-CandidateProcess 'setup' $setup $kitDir $options 600
}

function Confirm-Installed([bool]$Shortcut) {
    Assert-CleanImage
    $apps = @(Get-RegisteredApps)
    if ($apps.Count -ne 1 -or $apps[0].DisplayName -ne 'Splitway' -or !$apps[0].BundleCachePath -or
        $apps[0].DisplayVersion -notin $ExpectedVersion,"$ExpectedVersion.0") { throw 'APP_REGISTRATION' }
    if (![IO.File]::Exists($menuLink) -or [IO.File]::Exists($desktopLink) -ne $Shortcut) { throw 'SHORTCUTS' }
    foreach ($name in 'wintun.dll','engines\engines.lock','engines\sing-box\sing-box.exe','engines\openvpn\openvpn.exe',
        'engines\ovpn-dco\ovpn-dco.inf','licenses\THIRD-PARTY-NOTICES.txt') {
        if (![IO.File]::Exists([IO.Path]::Combine($install, $name))) { throw 'PAYLOAD_MISSING' }
    }
    $actions = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Services\splitway-svc').FailureActions
    if ($actions.Length -lt 28 -or [BitConverter]::ToUInt32($actions,20) -ne 1) { throw 'SERVICE_RECOVERY' }
    $view = Get-CleanView
    $report.build = @{ version=$view.version; serviceSha256=$serviceHash; uiSha256=$uiHash }
    return $view
}

function Confirm-Removed {
    if (@(Get-RegisteredApps).Count -or (Get-Service splitway-svc -ErrorAction SilentlyContinue) -or
        [IO.File]::Exists($svcPath) -or [IO.File]::Exists($ui) -or [IO.File]::Exists($desktopLink) -or
        [IO.File]::Exists($menuLink)) { throw 'UNINSTALL_LEFTOVERS' }
}

function Test-SetupCycle {
    Start-CleanStep 'install'
    Invoke-VerifiedSetup
    $first = Confirm-Installed $true
    Assert-EmptyGuest $first
    if ($first.update -ne 'unset') { throw 'NOT_DEFAULT_SETTINGS' }
    Add-Result $step 0 'REGISTERED_RUNNING_FILES_LINKS_RECOVERY_VERIFIED' 0
    Start-CleanStep 'repeat setup'
    Invoke-VerifiedSetup
    Assert-EmptyGuest (Confirm-Installed $true)
    Add-Result $step 0 'SINGLE_REGISTRATION_SERVICE_RUNNING' 0

    # No imported profiles or other pre-existing data may enter the purge cycle.
    Start-CleanStep 'keep data'
    $marker = [IO.Path]::Combine($data, "lab-$id.txt")
    if ([IO.File]::GetAttributes($data) -band [IO.FileAttributes]::ReparsePoint) { throw 'UNSAFE_DATA_PATH' }
    [IO.File]::WriteAllText($marker, $id)
    if ((Get-CleanView @{updateCheck='off'}).update -ne 'off') { throw 'TEST_PREFERENCE_WRITE' }
    Invoke-VerifiedSetup @('/uninstall')
    Confirm-Removed
    if ([IO.File]::ReadAllText($marker) -cne $id) { throw 'DATA_NOT_PRESERVED' }
    Add-Result $step 0 'APPLICATION_REMOVED_MARKER_PRESERVED' 0

    Start-CleanStep 'stage v1 fixtures'
    if (!$owned -or [IO.File]::GetAttributes($data) -band [IO.FileAttributes]::ReparsePoint) { throw 'UNSAFE_DATA_PATH' }
    Copy-MigrationInputs $kitDir $data ''
    Start-CleanStep 'no desktop shortcut'
    Invoke-VerifiedSetup @('DesktopShortcut=0')
    $saved = Confirm-Installed $false
    if ([IO.File]::GetAttributes($data) -band [IO.FileAttributes]::ReparsePoint) { throw 'UNSAFE_DATA_PATH' }
    if ($saved.update -ne 'off') { throw 'TEST_PREFERENCE_MISSING' }
    Add-Result $step 0 'PREFERENCE_PRESERVED_DESKTOP_LINK_ABSENT' 0
    Start-CleanStep 'policy migration'
    $firstCopy = Get-CleanView -Migration Check
    Restart-CleanService
    $null = Get-CleanView -Migration Finish
    Assert-PurgeAllowed $owned (Get-CleanView) ([IO.File]::ReadAllText($marker)) $id
    Add-Result $step 0 'V1_TO_V2_RULES_AND_ASSIGNMENTS_CONVERTED_ONCE'

    Start-CleanStep 'purge test data'
    Invoke-VerifiedSetup @('/uninstall','RemoveUserData=1')
    Confirm-Removed
    if ([IO.Directory]::Exists($data) -or [IO.File]::Exists($data)) { throw 'TEST_DATA_REMAIN' }
    Add-Result $step 0 'OWNED_TEST_DATA_REMOVED' 0
    Start-CleanStep 'final install'
    Invoke-VerifiedSetup
    $final = Confirm-Installed $true
    Assert-EmptyGuest $final
    if ($final.update -ne 'unset') { throw 'SETTINGS_NOT_RESET' }
    Add-Result $step 0 'VERIFIED_CANDIDATE_DEFAULTS' 0
}

function Test-LogonSetting {
    Start-CleanStep 'autostart setting'
    $runKey = 'HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Run'
    $command = '"{0}" --tray' -f $ui
    $before = Get-CleanView
    $value = [Microsoft.Win32.Registry]::GetValue($runKey,'Splitway',$null)
    if ($before.autostart -or $null -ne $value) {
        Add-Result $step 2 'EXISTING_LOGON_SETTING_UNCHANGED'
        return
    }
    try {
        $enabled = Get-CleanView @{startWithWindows=$true}
        if (!$enabled.autostart -or [Microsoft.Win32.Registry]::GetValue($runKey,'Splitway',$null) -ne $command) {
            throw 'LOGON_SETTING_MISSING'
        }
    } finally {
        $disabled = Get-CleanView @{startWithWindows=$false}
        if ($disabled.autostart -or $null -ne [Microsoft.Win32.Registry]::GetValue($runKey,'Splitway',$null)) {
            throw 'LOGON_SETTING_NOT_RESTORED'
        }
    }
    Add-Result $step 0 'TRAY_COMMAND_VERIFIED_AND_REMOVED'
}

function Confirm-LabStore($Before) {
    $view = Get-CleanView
    if ($view.profiles -ne 2 -or $view.subs -or $view.policies -ne $Before.policies -or
        $view.autostart -ne $Before.autostart -or $view.update -ne $Before.update -or
        ($view.saved -join ',') -cne ($Before.saved -join ',')) { throw 'LAB_STATE_CHANGED' }
}

function Restart-CleanService {
    Assert-CleanImage
    $null = Get-CleanView
    $controller = Get-Service -Name 'splitway-svc'
    try {
        if ($controller.DependentServices.Count) { throw 'SERVICE_DEPENDENCIES' }
        $controller.Stop()
        $controller.WaitForStatus('Stopped', [timespan]::FromSeconds(60))
    } finally { $controller.Dispose() }
    $null = Wait-KitService $svcPath $serviceHash
}

function Test-ServiceRestart {
    Restart-CleanService
    Confirm-LabStore $savedStore
    Add-Result 'service restart' 0 'IPC_READY_PROFILES_PRESERVED'
}

function Invoke-CleanStages {
    Start-CleanStep 'Prepare'
    Invoke-CleanChild 'Prepare'
    if ($report.checks[-1].result -eq 'fail') { return }
    $savedStore = Get-CleanView
    if ($savedStore.profiles -ne 2 -or $savedStore.subs) { throw 'LAB_PROFILES_REQUIRED' }
    if ($owned) {
        $report.pairProof = Get-PairProof $savedStore $id
        Save-Report
    }
    Invoke-VerifiedStages @('Backup','service restart','dns','004','Policies','Proxy','Subscription','Failover') $savedStore
}

function Invoke-VerifiedStages([string[]]$Selected, $SavedStore) {
    $original = Get-State
    foreach ($stage in $Selected) {
        Start-CleanStep $stage
        try {
            if ($stage -eq 'Backup' -and !$owned) { Add-Result 'Backup' 2 'EXISTING_STORE_NOT_REPLACED' }
            elseif ($stage -eq 'service restart') { Test-ServiceRestart }
            elseif ($stage -in 'dns','004') { Invoke-Stage $stage $false }
            else { Invoke-CleanChild $stage }
        } finally {
            try {
                Assert-CleanImage
                Confirm-Restored $original
                Confirm-LabStore $savedStore
                Add-Result "$stage service state" 0 'DISCONNECTED_AND_RESTORED'
            } catch { Add-Result "$stage cleanup" 1 'RESTORE_FAILED' }
        }
        if ((Get-Verdict $report.checks) -eq 1) { return }
    }
    Start-CleanStep 'final service state'
    Assert-CleanImage
    Confirm-LabStore $savedStore
    $crash = [IO.Path]::Combine($data, 'logs', 'crash.log')
    if ([IO.File]::Exists($crash) -and [IO.FileInfo]::new($crash).Length -gt 0 -and [IO.File]::GetLastWriteTimeUtc($crash) -ge $startedUtc) { throw 'GUEST_CRASH_LOG_CHANGED' }
    Add-Result $step 0 'CANDIDATE_DISCONNECTED_TWO_TEST_PROFILES_RETAINED'
}

function Initialize-LabDirectory([string[]]$Helpers) {
    $routes = @(Get-NetRoute -DestinationPrefix '0.0.0.0/0' -ErrorAction Stop | Where-Object {
        $_.InterfaceAlias -notin 'Splitway-Rules','Splitway-AmneziaWG','Splitway-OpenVPN'
    })
    if (!$routes.Count) { throw 'NO_IPV4_DEFAULT' }
    $path = [IO.Path]::Combine($root, "SplitwayLab-$id")
    if ([IO.Directory]::Exists($path)) { throw 'KIT_COLLISION' }
    $script:kitDir = [IO.Directory]::CreateDirectory($path).FullName
    $script:temp = [IO.Directory]::CreateDirectory([IO.Path]::Combine($kitDir, 'temp')).FullName
    foreach ($name in $Helpers) {
        $source = [IO.Path]::Combine($PSScriptRoot, $name)
        $dest = [IO.Path]::Combine($kitDir, $name)
        [IO.File]::Copy($source, $dest)
        $tokens = $errors = $null
        [void][Management.Automation.Language.Parser]::ParseFile($dest,[ref]$tokens,[ref]$errors)
        if ($errors.Count -or (Get-Sha256 $source) -ne (Get-Sha256 $dest)) { throw 'INVALID_HELPER' }
    }
}

function Initialize-CleanFiles {
    if ($InstallerPath -notmatch '^(\\\\|[A-Za-z]:\\)' -or ![IO.File]::Exists($InstallerPath)) { throw 'INSTALLER_PATH' }
    foreach ($pattern in '*.vpn','*.ovpn','proxy-links.txt','subscription-url.txt') {
        $matchesOnDisk = [IO.Directory]::GetFiles($LabRoot, $pattern)
        if ($matchesOnDisk.Length -ne 1 -or [IO.FileInfo]::new($matchesOnDisk[0]).Length -eq 0) { throw 'MISSING_OR_AMBIGUOUS_INPUT' }
    }
    Initialize-LabDirectory @('profiles-008.ps1','connections-008.ps1','diagnostic-008.ps1','run-backup.ps1')
    Copy-MigrationInputs $PSScriptRoot $kitDir 'v1-'
    $copy = [IO.Path]::Combine($kitDir, 'SplitwaySetup.exe')
    [IO.File]::Copy($InstallerPath, $copy)
    if ((Get-Sha256 $copy) -ne $setupHash) { throw 'INSTALLER_HASH' }
    $versionInfo = [Diagnostics.FileVersionInfo]::GetVersionInfo($copy)
    if ($versionInfo.ProductName -ne 'Splitway' -or $versionInfo.ProductVersion -ne $ExpectedVersion) { throw 'INSTALLER_VERSION' }
    $report.installer = @{ sha256=$setupHash; version=$ExpectedVersion }
    Add-Result 'clean preflight' 0 'INPUTS_AND_INSTALLER_VERIFIED'
    return $copy
}

# A retry can only reuse the same pair previously imported by this suite.
# Salt the digest with the run ID. No profile names or IDs leave the guest.
function Get-PairProof($View, [string]$Run) {
    $algo = [Security.Cryptography.SHA256]::Create()
    try {
        $bytes = [Text.Encoding]::UTF8.GetBytes($Run + '|' + ($View.saved -join ','))
        return [BitConverter]::ToString($algo.ComputeHash($bytes)).Replace('-','')
    } finally { $algo.Dispose() }
}

function Test-KnownPair($View, $Prior) {
    if (!$Prior -or $Prior.suite -ne 'Clean' -or $Prior.build.serviceSha256 -ne $serviceHash -or
        $Prior.run -notmatch '^\d{8}T\d{9}Z-[0-9a-f]{8}$' -or $View.profiles -ne 2 -or
        $View.policies -or $View.subs -or !$Prior.pairProof) { return $false }
    return $Prior.pairProof -ceq (Get-PairProof $View $Prior.run)
}

function Test-KnownGuest($View) {
    $runs = [IO.Path]::GetDirectoryName($out)
    $dirs = [IO.Directory]::GetDirectories($runs) | Sort-Object -Descending | Select-Object -First 30
    foreach ($dir in $dirs) {
        $json = [IO.Path]::Combine($dir,'report.json')
        if ($dir -eq $out -or ![IO.File]::Exists($json)) { continue }
        try { $prior = [IO.File]::ReadAllText($json) | ConvertFrom-Json } catch { continue }
        if (Test-KnownPair $View $prior) { return $true }
    }
    return $false
}

# An uninstaller can leave an empty directory behind. Never reuse a
# file, a junction or a directory with even one hidden entry.
function Test-OccupiedPath([string]$Parent) {
    $paths = [IO.Directory]::GetFileSystemEntries($Parent,'Splitway')
    if (!$paths.Length) { return $false }
    if ($paths.Length -ne 1 -or ![IO.Directory]::Exists($paths[0]) -or
        ([IO.File]::GetAttributes($paths[0]) -band [IO.FileAttributes]::ReparsePoint)) { return $true }
    return [IO.Directory]::GetFileSystemEntries($paths[0]).Length -gt 0
}

function Invoke-CleanSuite {
    $startedUtc = [datetime]::UtcNow
    $report.networkScope = 'IPv4'
    $report.exclusions = @('IPv6 (out of scope)','plain WireGuard (out of scope)','upgrade and Go tests (previous run)',
        'GUI, tray and notification appearance','actual Windows logon and reboot','sleep and physical network change',
        'optional second LAN device','Linux CI and native release build')
    Start-CleanStep 'clean preflight'
    $root = [Environment]::GetFolderPath('ProgramFiles')
    $common = [Environment]::GetFolderPath('CommonApplicationData')
    if (!$root -or !$common -or $common -ne $env:ProgramData) { throw 'INVALID_SYSTEM_PATHS' }
    $install = [IO.Path]::Combine($root,'Splitway')
    $svcPath = [IO.Path]::Combine($install,'splitway-svc.exe')
    $ui = [IO.Path]::Combine($install,'splitway-ui.exe')
    $data = [IO.Path]::Combine($common,'Splitway')
    $desktopLink = [IO.Path]::Combine([Environment]::GetFolderPath('CommonDesktopDirectory'),'Splitway.lnk')
    $menuLink = [IO.Path]::Combine([Environment]::GetFolderPath('CommonPrograms'),'Splitway.lnk')
    if (@(Get-KitGui $ui).Count) { throw 'CLOSE_GUI_IN_GUEST' }
    if ($ResumeRun) {
        Invoke-RemainingSuite
        return
    }
    $setup = Initialize-CleanFiles
    $existing = @(Get-RegisteredApps)
    $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 15
    $owned = $false
    if ($existing.Count -or $svc -or [IO.File]::Exists($svcPath) -or [IO.File]::Exists($ui)) {
        # A retry may use the exact same build. No removal or backup.replace.
        Start-CleanStep 'existing Candidate'
        if (!$svc -or $existing.Count -ne 1 -or $existing[0].DisplayName -ne 'Splitway' -or
            (Get-Sha256 $ui) -ne $uiHash) { throw 'CLEAN_GUEST_REQUIRED' }
        Assert-CleanImage
        $view = Get-CleanView
        if (!(Test-KnownGuest $view)) {
            Add-Result 'install' 2 'UNKNOWN_STORE_UNCHANGED_USE_CLEAN_SNAPSHOT'
            return
        }
        $report.build = @{ version=$view.version; serviceSha256=$serviceHash; uiSha256=$uiHash }
        Add-Result 'install' 2 'ALREADY_INSTALLED_NO_UNINSTALL'
    } else {
        if ((Test-OccupiedPath $common) -or (Test-OccupiedPath $root) -or
            [IO.File]::Exists($desktopLink) -or [IO.File]::Exists($menuLink) -or
            $null -ne [Microsoft.Win32.Registry]::GetValue('HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Run','Splitway',$null)) {
            Add-Result 'install' 2 'EXISTING_FILES_UNCHANGED_USE_CLEAN_SNAPSHOT'
            return
        }
        $owned = $true
        Test-SetupCycle
    }
    Test-LogonSetting
    Invoke-CleanStages
}
