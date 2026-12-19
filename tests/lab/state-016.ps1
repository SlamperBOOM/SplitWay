# Windows PowerShell 5.1. Dot-source from run-016.ps1 in the disposable guest.
# Never put IPC replies, request bodies or the fixture object in the report.

function Wait-Service016([int]$TimeoutMs=60000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if ($svc -and $svc.State -eq 'Running' -and $svc.ProcessId -gt 0) { return $svc }
        if ($timer.ElapsedMilliseconds -ge $TimeoutMs) { break }
        Start-Sleep -Milliseconds 500
    } while ($true)
    throw 'SERVICE_TIMEOUT'
}

function Invoke-State016($Channel, [string]$Method, $Data=@{}) {
    $request = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method; params=$Data}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    try {
        $send = $Channel.writer.WriteLineAsync(($request | ConvertTo-Json -Depth 8 -Compress))
        if (!$send.Wait(3000)) { throw 'WRITE_TIMEOUT' }
        do {
            $remaining = 10000 - [int]$timer.ElapsedMilliseconds
            if ($remaining -le 0) { throw 'RPC_TIMEOUT' }
            $line = $Channel.reader.ReadLineAsync()
            if (!$line.Wait($remaining) -or !$line.Result) { throw 'READ_TIMEOUT' }
            $msg = $line.Result | ConvertFrom-Json
            if ($msg.v -ne 1 -or $msg.PSObject.Properties['error']) { throw 'RPC_REJECTED' }
        } until ($msg.PSObject.Properties['id'] -and $msg.id -ceq $request.id)
        if ($null -eq $msg.result) { throw 'NO_RESULT' }
        return $msg.result
    } catch { throw ('IPC_' + $Method.Replace('.','_').ToUpperInvariant()) }
}

function Open-State016($Build) {
    # During rollback the caller can supply both candidate builds. Select exactly
    # one by the running service's digest and require its version over the pipe.
    $svc = Wait-Service016
    $folder = [IO.Path]::Combine([Environment]::GetFolderPath('ProgramFiles'),'Splitway')
    $exe = "$folder\splitway-svc.exe"
    $process = Get-CimInstance Win32_Process -Filter "ProcessId=$($svc.ProcessId)" -OperationTimeoutSec 5
    if (!$process -or $process.ExecutablePath -ne $exe -or $svc.PathName -ne ('"{0}" run' -f $exe)) {
        throw 'SERVICE_PATH'
    }
    foreach ($path in @($folder,$exe)) {
        if ([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) { throw 'LINK_PATH' }
    }
    $digest = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
    $match = @($Build | Where-Object { $_.serviceSha256 -eq $digest })
    if ($digest -notmatch '^[A-Fa-f0-9]{64}$' -or $match.Count -ne 1) { throw 'SERVICE_HASH' }
    if (!('Splitway016Pipe' -as [type])) {
        Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class Splitway016Pipe {
    [DllImport("kernel32.dll", SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(SafePipeHandle pipe, out int pid);
}
'@
    }
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway',[IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    try {
        $pipe.Connect(15000)
        $server = 0
        if (![Splitway016Pipe]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
            $server -ne $svc.ProcessId) { throw 'PIPE_OWNER' }
        $utf8 = [Text.UTF8Encoding]::new($false)
        $channel = @{
            servicePid=$server; folder=$folder; pipe=$pipe
            writer=[IO.StreamWriter]::new($pipe,$utf8,1024,$true)
            reader=[IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
        }
        $channel.writer.AutoFlush = $true
        $hello = Invoke-State016 $channel 'hello' @{clientVersion=$match[0].version}
        if ($hello.protocol -ne 1 -or $hello.serviceVersion -cne $match[0].version) { throw 'SERVICE_VERSION' }
        if ((Invoke-State016 $channel 'session.status').state -cne 'Disconnected') { throw 'VPN_BUSY' }
        if ((Invoke-State016 $channel 'settings.get').connectOnStart -ne $false) { throw 'AUTOCONNECT' }
        return $channel
    } catch { $pipe.Dispose(); throw }
}

function Assert-Install016($Build) {
    $channel = Open-State016 $Build
    try {
        $folder = $channel.folder
        $files = @{
            uiSha256="$folder\splitway-ui.exe"; helperSha256="$folder\splitway-update.exe"
            coreSha256="$folder\engines\sing-box\splitway-core.exe"
        }
        foreach ($path in @("$folder\engines","$folder\engines\sing-box") + @($files.Values)) {
            if ([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) { throw 'LINK_PATH' }
        }
        foreach ($key in $files.Keys) {
            $digest = (Get-FileHash -LiteralPath $files[$key] -Algorithm SHA256).Hash
            if (!$digest -or $digest -ne $Build.$key) { throw 'CLIENT_HASH' }
        }
        $desktop = [IO.Path]::Combine([Environment]::GetFolderPath('CommonDesktopDirectory'),'Splitway.lnk')
        $menu = [IO.Path]::Combine([Environment]::GetFolderPath('CommonPrograms'),'Splitway.lnk')
        if (![IO.File]::Exists($menu) -or ![IO.File]::Exists($desktop)) { throw 'SHORTCUT_MISSING' }
        $link = (New-Object -ComObject WScript.Shell).CreateShortcut($desktop)
        if ($link.TargetPath -ne $files.uiSha256 -or $link.Arguments) { throw 'SHORTCUT_TARGET' }
        return @{servicePid=$channel.servicePid; guiPath=$files.uiSha256}
    } finally { $channel.pipe.Dispose() }
}

function Assert-Settings016($Actual,$Expected) {
    foreach ($key in $Expected.Keys) {
        if ($null -eq $Actual.$key -or $Actual.$key -cne $Expected[$key]) { throw 'SETTINGS_CHANGED' }
    }
}

function Assert-Fixture016($Build,$Fixture,[switch]$Downloaded) {
    $channel = Open-State016 $Build
    try {
        $settings = Invoke-State016 $channel 'settings.get'
        if ($Downloaded -and !$Fixture.expected.lastUpdateSuccess) {
            # Remember the first successful check on A. Restarting on B inside the
            # six-hour interval must preserve both times without another check.
            if (!$settings.lastUpdateCheck -or !$settings.lastUpdateSuccess -or
                ([datetimeoffset]$settings.lastUpdateSuccess -lt [datetimeoffset]$settings.lastUpdateCheck)) {
                throw 'SCHEDULE_MISSING'
            }
            $Fixture.expected.lastUpdateCheck = $settings.lastUpdateCheck
            $Fixture.expected.lastUpdateSuccess = $settings.lastUpdateSuccess
        }
        Assert-Settings016 $settings $Fixture.expected
        $profiles = @(Invoke-State016 $channel 'profile.list')
        if ($profiles.Count -ne 1 -or $profiles[0].id -cne $Fixture.profileId -or
            $profiles[0].name -cne $Fixture.name -or $profiles[0].protocol -cne 'vless' -or
            $profiles[0].server -cne '192.0.2.16:443' -or $profiles[0].killSwitch -ne $true -or
            $profiles[0].policyId -cne $Fixture.policyId) { throw 'PROFILE_CHANGED' }
        $policy = Invoke-State016 $channel 'policy.get' @{id=$Fixture.policyId}
        if ($policy.id -cne $Fixture.policyId -or $policy.name -cne $Fixture.name -or
            $policy.mode -cne 'whitelist' -or $policy.listId -cne $Fixture.listId) { throw 'POLICY_CHANGED' }
        $list = Invoke-State016 $channel 'rules.list.get' @{id=$Fixture.listId}
        if ($list.id -cne $Fixture.listId -or $list.version -cne $Fixture.listVersion -or
            $list.rules.Count -ne 1 -or $list.rules[0].kind -cne 'ip' -or
            $list.rules[0].value -cne '198.51.100.16' -or $list.rules[0].comment -cne $Fixture.name) {
            throw 'RULE_CHANGED'
        }
    } finally { $channel.pipe.Dispose() }
}

function New-Fixture016($Build) {
    $channel = Open-State016 $Build
    $fixture = $null
    try {
        if (@(Invoke-State016 $channel 'profile.list').Count -or @(Invoke-State016 $channel 'policy.list').Count -or
            @(Invoke-State016 $channel 'subscription.list').Count) { throw 'NOT_CLEAN' }
        $settings = Invoke-State016 $channel 'settings.get'
        $expected = @{
            updateCheck='on'; autoDownload=$true; connectOnStart=$false; keepRunning=$true
            presetUpdates=$false; muteNotifications=$true; skippedVersion='1.0.0'
            lastUpdateCheck=''; lastUpdateSuccess=''; updateFailureCount=0; updateRetryAfter=''
        }
        $saved = @{}
        foreach ($key in $expected.Keys) {
            if ($null -eq $settings.$key) { throw 'SETTINGS_MISSING' }
            $saved[$key] = $settings.$key
        }
        $fixture = @{
            name='lab016-' + [guid]::NewGuid().ToString('N'); original=$saved; expected=$expected
            policyId=''; profileId=''; listId=''; listVersion=''
        }
        $null = Invoke-State016 $channel 'settings.set' $expected
        $policy = Invoke-State016 $channel 'policy.save' @{name=$fixture.name; mode='whitelist'}
        $fixture.policyId = $policy.id
        $fixture.listId = $policy.listId
        if (!$fixture.policyId -or !$fixture.listId) { throw 'POLICY_CREATE' }
        $rule = @{kind='ip'; value='198.51.100.16'; comment=$fixture.name}
        $list = Invoke-State016 $channel 'rules.list.save' @{id=$fixture.listId; version=''; rules=@($rule)}
        $fixture.listVersion = $list.version
        if (!$fixture.listVersion) { throw 'RULE_CREATE' }
        # TEST-NET profile for persistence only. Never connect to this endpoint.
        $link = 'vless://{0}@192.0.2.16:443#{1}' -f [guid]::NewGuid(),$fixture.name
        $profile = (Invoke-State016 $channel 'profile.import' @{content=$link; sourceName='lab016.txt'}).profile
        $fixture.profileId = $profile.id
        if (!$fixture.profileId) { throw 'PROFILE_CREATE' }
        $null = Invoke-State016 $channel 'profile.update' @{id=$fixture.profileId; policyId=$fixture.policyId; killSwitch=$true}
        Assert-Fixture016 $Build $fixture
        return $fixture
    } catch {
        if ($fixture) { Remove-Fixture016 $Build $fixture }
        throw
    } finally { $channel.pipe.Dispose() }
}

function Remove-Fixture016($Build,$Fixture) {
    $channel = Open-State016 $Build
    $failed = $false
    try {
        # A lost create reply can leave an object with no returned ID. The
        # baseline was empty and a fresh random marker is unique to this run.
        foreach ($kind in 'profile','policy') {
            try {
                $knownId = $Fixture[$kind + 'Id']
                $owned = @(Invoke-State016 $channel "$kind.list" | Where-Object {
                    $_.name -ceq $Fixture.name -and (!$knownId -or $_.id -ceq $knownId)
                })
                if ($owned.Count -eq 1 -and $owned[0].id) {
                    $null = Invoke-State016 $channel "$kind.delete" @{id=$owned[0].id}
                }
                if (@(Invoke-State016 $channel "$kind.list").Count) { $failed = $true }
            } catch { $failed = $true }
        }
        $null = Invoke-State016 $channel 'settings.set' $Fixture.original
        Assert-Settings016 (Invoke-State016 $channel 'settings.get') $Fixture.original
        if ($failed) { throw 'RESTORE_FAILED' }
    } finally { $channel.pipe.Dispose() }
}
