# Shared 015 checks. No action on import.

# Observe only the current item. Never enumerate history, write to the clipboard
# or include a sample or its digest in evidence. Desk015 is supplied by the runner.
function Get-ClipboardSample {
    for ($attempt=0; $attempt -lt 3; $attempt++) {
        if ($attempt) { Start-Sleep -Milliseconds 50 }
        $seq = [Desk015]::GetClipboardSequenceNumber()
        $bytes = $hash = $null
        try {
            $sample = @{seq=$seq;kind='empty'}
            if ([Desk015]::IsClipboardFormatAvailable(13)) { # CF_UNICODETEXT
                $value = Get-Clipboard -Format Text -Raw -ErrorAction Stop
                if ($value -isnot [string]) { continue }
                $bytes = [Text.Encoding]::Unicode.GetBytes($value)
                $hash = [Security.Cryptography.SHA256]::Create()
                $sample.kind = 'text'
                $sample.digest = [Convert]::ToBase64String($hash.ComputeHash($bytes))
            } elseif ([Desk015]::CountClipboardFormats() -gt 0) {
                $sample.kind = 'other'
            }
            if ($seq -eq [Desk015]::GetClipboardSequenceNumber()) { return $sample }
        } catch {
            # A reader can temporarily lose access. Never print its exception.
        } finally {
            $value = $null
            if ($null -ne $bytes) { [Array]::Clear($bytes,0,$bytes.Length) }
            if ($hash) { $hash.Dispose() }
        }
    }
    return $null
}

function Compare-ClipboardSample($Before,$After) {
    if (!$Before -or !$After) { return 'unknown' }
    if ($Before.kind -ne $After.kind) { return 'changed' }
    if ($Before.kind -eq 'empty') { return 'same' }
    if ($Before.kind -eq 'text') {
        if ([string]::Equals($Before.digest,$After.digest,[StringComparison]::Ordinal)) { return 'same' }
        return 'changed'
    }
    # Do not read arbitrary file or image payloads. A new sequence alone
    # cannot tell whether a non-text item was replaced with an identical one.
    if ($Before.seq -and $Before.seq -eq $After.seq) { return 'same' }
    return 'unknown'
}

function Assert-SharingKit($Meta) {
    if ($Meta.version -cne '1.2.16' -or $Meta.revision -ne 3 -or $Meta.automatedTests -cne 'pass') { throw 'WRONG_KIT' }
    foreach ($key in 'serviceSha256','uiSha256','coreSha256','installerSha256') {
        if ($Meta.$key -notmatch '^[a-f0-9]{64}$') { throw 'BUILD_METADATA' }
    }
    foreach ($file in 'run-015.ps1','run-011-client.ps1','checks-015.ps1','access-015.ps1','etl-015.ps1') {
        $hash = (Get-FileHash -LiteralPath "$PSScriptRoot\$file" -Algorithm SHA256).Hash
        if (!$hash -or $hash -ne $Meta.scripts.$file) { throw 'SCRIPT_HASH' }
    }
}

function Assert-SharingGuest {
    foreach ($cmd in 'New-LocalUser','Remove-LocalUser','Get-LocalGroupMember','Add-LocalGroupMember','Get-LocalUser') {
        if (!(Get-Command $cmd -ErrorAction SilentlyContinue)) { throw 'LOCAL_USERS' }
    }
    foreach ($tool in 'pktmon.exe','logman.exe','curl.exe') {
        if (![IO.File]::Exists("$env:SystemRoot\System32\$tool")) { throw 'MISSING_TOOL' }
    }
    $sessions = Invoke-Monitor 'logman.exe' 'query -ets'
    if ($sessions.code -ne 0 -or !$sessions.output -or $sessions.output -match '(?im)^[ \t]*PktMon(?:[ \t]|\r?$)') {
        throw 'CAPTURE_BUSY'
    }
    if ($InstallerPath -and [IO.Directory]::Exists("$env:ProgramData\Splitway")) { throw 'CLEAN_GUEST_REQUIRED' }
}

# Quit can stop the on-demand service. An explicit VM retest may start only
# the verified installation. Never change its startup type or stop a pre-existing service.
function Initialize-RetestService($Meta) {
    $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
    if (!$svc) { throw 'SERVICE_MISSING' }
    $report.initialServiceState = $svc.State
    if ($svc.State -in 'Running','Start Pending') { return }
    if ($svc.State -ne 'Stopped') { throw 'SERVICE_BUSY' }
    if (!$StartIfStopped) { throw 'SERVICE_STOPPED' }
    $folder = "$env:ProgramFiles\Splitway"
    if ($svc.PathName -ne ('"{0}\splitway-svc.exe" run' -f $folder)) { throw 'PATH' }
    $files = @{serviceSha256="$folder\splitway-svc.exe";uiSha256="$folder\splitway-ui.exe"
        coreSha256="$folder\engines\sing-box\splitway-core.exe"}
    foreach ($key in $files.Keys) {
        $digest = (Get-FileHash -LiteralPath $files[$key] -Algorithm SHA256).Hash
        if (!$digest -or $digest -ne $Meta.$key) { throw 'BUILD' }
    }
    $result = Invoke-Monitor 'sc.exe' 'start splitway-svc'
    if ($result.code -ne 0) { throw 'SERVICE_START' }
    $script:startedForTest = $true
    $report.serviceStartedByTest = $true
}

function Restore-RetestService {
    $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
    if ($svc.State -eq 'Stopped') { return }
    if (!$servicePid -or $svc.ProcessId -ne $servicePid -or $state -ne 'Disconnected' -or
        (Get-Process splitway-ui -ErrorAction SilentlyContinue)) { throw 'SERVICE_RESTORE_UNSAFE' }
    if ((Invoke-Monitor 'sc.exe' 'stop splitway-svc').code -ne 0) { throw 'SERVICE_STOP' }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if ($svc.State -eq 'Stopped') { return }
        Start-Sleep -Milliseconds 300
    } while ($timer.ElapsedMilliseconds -lt 30000)
    throw 'SERVICE_STOP_TIMEOUT'
}

function Assert-LabUrl([string]$Text) {
    $uri = $null
    if (![uri]::TryCreate($Text,[UriKind]::Absolute,[ref]$uri) -or $uri.Scheme -ne 'https' -or !$uri.Host) {
        throw 'SUBSCRIPTION_INPUT'
    }
}

function Test-SecretText([string]$Text,[string]$Url) {
    if (!$Url) { throw 'SUBSCRIPTION_INPUT' }
    $normalized = $Text.Replace('\u0026','&').Replace('\/','/')
    if ($normalized.Contains($Url) -or
        $normalized -match '(?i)\b(?:vless|vmess|trojan|ss|hy2|hysteria2)://(?!\[REDACTED\])\S+') {
        throw 'SECRET_IN_OUTPUT'
    }
    # Detect a token on its own, without recording it or the matching line.
    foreach ($pair in ([uri]$Url).Query.TrimStart('?').Split('&')) {
        $parts = $pair.Split('=',2)
        if ($parts.Count -eq 2 -and $parts[1].Length -ge 12 -and $normalized.Contains($parts[1])) {
            throw 'SECRET_IN_OUTPUT'
        }
    }
}

function Get-ServiceLogMark {
    $file = [IO.FileInfo]::new("$env:ProgramData\Splitway\logs\vpnsvc.log")
    if (!$file.Exists) { return $null }
    return @{created=$file.CreationTimeUtc.Ticks;length=$file.Length}
}

function Read-LogEvidence($Mark,[string]$Url) {
    $end = Get-ServiceLogMark
    if (!$Mark -or !$end -or $end.created -ne $Mark.created -or $end.length -lt $Mark.length) {
        return @{code=2;reason='missing-or-rotated'}
    }
    $size = $end.length - $Mark.length
    if ($size -le 0 -or $size -gt 10MB) { return @{code=2;reason='no-bounded-sample'} }
    $file = "$env:ProgramData\Splitway\logs\vpnsvc.log"
    $stream = [IO.File]::Open($file,'Open','Read',([IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete))
    try {
        $stream.Position = $Mark.length
        $bytes = [byte[]]::new([int]$size)
        $n = 0
        while ($n -lt $size) {
            $count = $stream.Read($bytes,$n,$size-$n)
            if (!$count) { return @{code=2;reason='short-read'} }
            $n += $count
        }
        Test-SecretText ([Text.Encoding]::UTF8.GetString($bytes)) $Url
        return @{code=0;bytesChecked=$n}
    } finally { $stream.Dispose() }
}

# The child uses the system PowerShell and a local file, not the redirected
# drive. No credentials, URI or configuration are passed on the command line.
function Invoke-AccessProbe([string]$Path,[string]$Account,[string]$Sid,[securestring]$Password) {
    $launch = [Diagnostics.ProcessStartInfo]::new()
    $launch.FileName = "$PSHOME\powershell.exe"
    $launch.WorkingDirectory = $env:SystemRoot
    $launch.UseShellExecute = $false
    $launch.CreateNoWindow = $true
    $launch.Arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" -ExpectedSid {1} -ServicePid {2} -SubscriptionId {3} -ProfileId {4}' -f
        $Path,$Sid,[int]$servicePid,[guid]$subId,[guid]$profile.id
    if ($Account) {
        $launch.UserName = $Account
        $launch.Domain = $env:COMPUTERNAME
        $launch.Password = $Password
    } else { $launch.Arguments += ' -Administrator' }
    if ($launch.FileName.Length + $launch.Arguments.Length + 4 -gt 1024) { throw 'PROBE_PATH' }
    $proc = [Diagnostics.Process]::Start($launch)
    try {
        if (!$proc.WaitForExit(60000)) {
            $proc.Kill()
            if (!$proc.WaitForExit(5000)) { throw 'PROBE_STOP' }
            throw 'PROBE_TIMEOUT'
        }
        return $proc.ExitCode
    } finally { $proc.Dispose() }
}

function Invoke-StandardProbe([string]$Path) {
    $account = 'SW015_' + [guid]::NewGuid().ToString('N').Substring(0,10)
    $password = ConvertTo-SecureString ('Sw!5' + [guid]::NewGuid().ToString('N')) -AsPlainText -Force
    $user = $null
    try {
        $user = New-LocalUser -Name $account -Password $password -AccountExpires (Get-Date).AddHours(1) -ErrorAction Stop
        $group = [Security.Principal.SecurityIdentifier]::new('S-1-5-32-545')
        if (!(Get-LocalGroupMember -SID $group -ErrorAction Stop | Where-Object { $_.SID -eq $user.SID })) {
            Add-LocalGroupMember -SID $group -Member $user -ErrorAction Stop
        }
        Invoke-AccessProbe $Path $account $user.SID.Value $password
    } finally {
        $password.Dispose()
        if ($user) {
            try {
                Remove-LocalUser -SID $user.SID -Confirm:$false -ErrorAction Stop
                if (Get-LocalUser -ErrorAction Stop | Where-Object { $_.SID -eq $user.SID }) { throw 'ACCOUNT_REMAINS' }
                $report.accountsRemoved++
            } catch { throw 'ACCOUNT_CLEANUP' }
        }
    }
}

function Invoke-SharingChecks($Meta,[string]$Url) {
    $public = @(Invoke-Rpc 'subscription.list')
    $entry = @($public | Where-Object { $_.id -eq $subId })
    if ($entry.Count -ne 1 -or $entry[0].url -or $entry[0].urlRef -or $profile.id -notin $entry[0].profileIds) {
        throw 'PUBLIC_METADATA'
    }
    Test-SecretText (ConvertTo-Json -InputObject $public -Depth 10 -Compress) $Url
    Record-Step 'public-list' 0 @{memberFound=$true}
    $dir = [IO.Path]::Combine($env:ProgramData,"Splitway015-$id")
    if ([IO.Directory]::Exists($dir)) { throw 'PROBE_DIRECTORY' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;0x1200a9;;;BU)')
    [void][IO.Directory]::CreateDirectory($dir,$acl)
    $path = "$dir\access-015.ps1"
    $report.accountsRemoved = 0
    $report.probeRemoved = $false
    try {
        [IO.File]::Copy("$PSScriptRoot\access-015.ps1",$path,$false)
        if ((Get-FileHash -LiteralPath $path).Hash -ne $Meta.scripts.'access-015.ps1') { throw 'PROBE_HASH' }
        foreach ($role in 'admin-external','standard-1','standard-2') {
            $script:stage = $role
            if ($role -eq 'admin-external') {
                $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
                $native = Invoke-AccessProbe $path '' $sid $null
            } else { $native = Invoke-StandardProbe $path }
            $report.probeExit[$role] = $native
            if ($null -eq $native -or $native -ne 0) { throw 'DENIAL_NOT_CONFIRMED' }
            Record-Step $role 0 @{nativeExit=$native;identityVerified=$true;typedDenials=6}
        }
    } finally {
        try {
            [IO.File]::Delete($path)
            [IO.Directory]::Delete($dir,$false)
            $report.probeRemoved = $true
        } catch { throw 'PROBE_CLEANUP' }
    }
}
