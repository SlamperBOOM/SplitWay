# Windows PowerShell 5.1. Installed candidate, isolated Hyper-V guest only.
# Keep the raw IPC events, input text and public addresses in guest memory.
[CmdletBinding()]
param(
    [switch]$VM,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory)][string]$ResultsDirectory,
    [Parameter(Mandatory)][string]$BuildPath
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

function Save-Step027($Name,[int]$ExitCode,$Evidence) {
    $row = [ordered]@{name=$Name; exitCode=$ExitCode; evidence=$Evidence}
    $report.checks += $row
    [IO.File]::AppendAllText("$ResultsDirectory\027.log",($row | ConvertTo-Json -Compress -Depth 6) + [Environment]::NewLine)
    Write-Host "[027] $Name ($ExitCode)"
}

function Get-Code027($Failure) {
    $text = $Failure.Exception.Message
    if ($text -cmatch '^[A-Z_]{2,40}$') { return $text }
    return 'EXECUTION'
}

function Read-Input027([string]$Path) {
    $info = [IO.FileInfo]::new($Path)
    if (!$info.Exists -or !$info.Length -or $info.Length -gt 1MB) { throw 'INPUT' }
    return [IO.File]::ReadAllText($Path)
}

# One ordered stream for requests and events. Never persist full envelopes.
function Invoke-Rpc027([string]$Method,$Data=@{}) {
    $request = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method; params=$Data}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $limit = if ($Method -eq 'session.disconnect') { 45000 } else { 12000 }
    try {
        $send = $channel.writer.WriteLineAsync(($request | ConvertTo-Json -Compress -Depth 6))
        if (!$send.Wait(5000)) { throw 'WRITE_TIMEOUT' }
        do {
            $ms = [int]($limit - $timer.ElapsedMilliseconds)
            if ($ms -le 0) { throw 'RPC_TIMEOUT' }
            $line = $channel.reader.ReadLineAsync()
            if (!$line.Wait($ms) -or !$line.Result) { throw 'READ_TIMEOUT' }
            $msg = $line.Result | ConvertFrom-Json
            if ($msg.v -ne 1) { throw 'PROTOCOL' }
            if ($msg.event -in 'session.state','session.failover') {
                [void]$events.Add(@{kind=$msg.event; data=$msg.data; ms=$watch.ElapsedMilliseconds})
            }
        } until ($msg.id -ceq $request.id)
    } catch {
        $channel.pipe.Dispose()
        $script:channel = $null
        throw 'PIPE_ERROR'
    }
    if ($msg.error) {
        if ($msg.error.code -cmatch '^[A-Z_]{2,40}$') { $report.rpcCode=$msg.error.code }
        throw 'RPC_ERROR'
    }
    return $msg.result
}

function Get-State027 {
    $s = Invoke-Rpc027 'session.status'
    if ($s.state -cnotin 'Disconnected','Connected','Connecting','Reconnecting','Failed') { throw 'STATE' }
    if ($s.state -cne 'Disconnected' -and (!$s.profileId -or $s.profileId -notin $owned)) { throw 'FOREIGN_SESSION' }
    $report.lastState = $s.state
    if ($s.lastError.code -cmatch '^[A-Z_]{2,40}$') { $report.lastError = $s.lastError.code }
    return $s
}

function Disconnect-Profile027 {
    if ((Get-State027).state -cne 'Disconnected') { $null = Invoke-Rpc027 'session.disconnect' }
    if ((Get-State027).state -cne 'Disconnected') { throw 'DISCONNECT' }
}

function Import-Profile027($Text,$Source) {
    $p = (Invoke-Rpc027 'profile.import' @{content=$Text;sourceName=$Source}).profile
    if (!$p.id -or $p.id -in $original -or $p.id -in $owned) { throw 'PROFILE_OWNERSHIP' }
    [void]$owned.Add($p.id)
    if (!$p.killSwitch -or $p.policyId -or $p.failoverProfileId) { throw 'UNEXPECTED_PROFILE' }
    return $p
}

function Start-Trace027([string]$Bind) {
    $exe = [IO.Path]::Combine([Environment]::SystemDirectory,'curl.exe')
    $psi = [Diagnostics.ProcessStartInfo]::new($exe)
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $psi.RedirectStandardError = $true
    $opt = ''
    if ($Bind) {
        if ($Bind -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { throw 'BAD_NIC' }
        $opt = "--interface $Bind"
    }
    $psi.Arguments = "-q -4 -s --noproxy * --fail --connect-timeout 4 --max-time 8 $opt https://1.1.1.1/cdn-cgi/trace"
    $proc = [Diagnostics.Process]::Start($psi)
    return @{process=$proc;body=$proc.StandardOutput.ReadToEndAsync();errors=$proc.StandardError.ReadToEndAsync()}
}

function Complete-Trace027($Trace,[switch]$Blocked) {
    $proc = $Trace.process
    try {
        if (!$proc.WaitForExit(10000)) { $proc.Kill(); throw 'TRACE_TIMEOUT' }
        if (!$Trace.body.Wait(1500) -or !$Trace.errors.Wait(1500)) { throw 'TRACE_IO' }
        if ($Blocked) {
            if ($proc.ExitCode -eq 0) { throw 'PHYSICAL_LEAK' }
            # A TLS error, invalid binding or HTTP failure cannot prove a block.
            if ($proc.ExitCode -notin 7,28) { return $false }
            return $true
        }
        if ($proc.ExitCode -ne 0 -or $Trace.body.Result -notmatch '(?m)^ip=([a-fA-F0-9.:]+)\s*$') { throw 'TRACE' }
        return [ipaddress]$Matches[1]
    } finally { $proc.Dispose() }
}

function Connect-Profile027($Profile) {
    if ((Get-State027).state -cne 'Disconnected') { throw 'VPN_BUSY' }
    $null = Invoke-Rpc027 'session.connect' @{profileId=$Profile.id}
    $timeout = [Diagnostics.Stopwatch]::StartNew()
    do {
        $s = Get-State027
        if ($s.state -ceq 'Connected' -and $s.profileId -ceq $Profile.id) {
            $address = Complete-Trace027 (Start-Trace027)
            $s = Get-State027
            if ($s.state -cne 'Connected' -or $s.profileId -cne $Profile.id) { throw 'UNSTABLE_EXIT' }
            if ($address -eq $direct) { throw 'DIRECT_EXIT' }
            return $address
        }
        if ($s.state -cne 'Connecting') { throw 'ENDPOINT_DOWN' }
        Start-Sleep -Milliseconds 150
    } while ($timeout.Elapsed.TotalSeconds -lt 50)
    throw 'CONNECT_TIMEOUT'
}

function Select-Backup027 {
    # Probe each candidate in isolation before inducing the primary failure.
    # A backup on the same public exit cannot establish a change of server.
    $rejected = @()
    foreach ($kind in 'amneziawg','proxy') {
        if ($kind -eq 'amneziawg') {
            if (!$awgFile) { continue }
            $candidates = @(Read-Input027 $awgFile)
            $source = '027-backup.vpn'
        } else {
            if (![IO.File]::Exists("$LabRoot\proxy-links.txt")) { continue }
            $candidates = @((Read-Input027 "$LabRoot\proxy-links.txt") -split '\r?\n' | ForEach-Object { $_.Trim() } |
                Where-Object { $_ -match '^(vless|vmess|trojan|ss|hysteria2|hy2)://' } | Select-Object -First 3)
            $source = '027-proxy.txt'
        }
        foreach ($candidate in $candidates) {
            try {
                $p = Import-Profile027 $candidate $source
                if ($kind -eq 'amneziawg' -and $p.protocol -ne 'amneziawg') { throw 'BAD_INPUT' }
                $address = Connect-Profile027 $p
                if ($address -eq $primaryExit) { throw 'SAME_EXIT' }
                return @{profile=$p;address=$address;kind=$kind}
            } catch {
                $code = Get-Code027 $_
                if ($code -notin 'SAME_EXIT','ENDPOINT_DOWN','UNSTABLE_EXIT','TRACE','BAD_INPUT' -and
                    !($code -eq 'RPC_ERROR' -and $report.rpcCode -eq 'PROFILE_INVALID')) { throw }
                $rejected += @{kind=$kind;reason=$code}
                $report.rejected = $rejected
            } finally { if ($channel) { Disconnect-Profile027 } }
        }
    }
    throw 'NO_DISTINCT_BACKUP'
}

# On a previously connected A stop only this session's verified service child.
function Get-PrimaryProcess027 {
    $rows = @(Get-CimInstance Win32_Process -Filter "Name='openvpn.exe' AND ParentProcessId=$($channel.servicePid)" -OperationTimeoutSec 5 |
        Where-Object { $_.ExecutablePath -eq $openVPN })
    if ($rows.Count -ne 1) { return }
    $process = $null
    try {
        $process = [Diagnostics.Process]::GetProcessById([int]$rows[0].ProcessId)
        $null = $process.Handle
        if ($process.MainModule.FileName -ne $openVPN -or $process.HasExited -or
            [math]::Abs(($process.StartTime - $rows[0].CreationDate).TotalMilliseconds) -gt 1000) {
            throw 'OPENVPN_OWNER'
        }
        return $process
    } catch {
        # An observed retry can exit between the CIM snapshot and pinning.
        # The destructive path requires an unambiguous live process.
        if ($process) { $process.Dispose() }
        return
    }
}

function Block-Primary027 {
    $name = 'SplitWay-027-' + [guid]::NewGuid().ToString('N')
    $script:ruleName = $name
    $null = New-NetFirewallRule -Name $name -DisplayName $name -Direction Outbound -Program $openVPN -Profile Any -Action Block
    $script:ruleCreated = $true
    $rule = Get-NetFirewallRule -Name $name -PolicyStore ActiveStore
    if ($rule.Enabled -ne 'True' -or $rule.Action -ne 'Block' -or $rule.Direction -ne 'Outbound' -or
        ($rule | Get-NetFirewallApplicationFilter).Program -ne $openVPN) { throw 'FIREWALL_RULE' }
}

function Unblock-Primary027 {
    if (!$ruleName) { return }
    $mine = Get-NetFirewallRule -Name $ruleName -ErrorAction SilentlyContinue
    if (!$mine -and $ruleCreated) { throw 'RULE_MISSING' }
    if ($mine) {
        if (($mine | Get-NetFirewallApplicationFilter).Program -ne $openVPN) { throw 'RULE_OWNERSHIP' }
        $mine | Remove-NetFirewallRule -Confirm:$false
        $script:ruleCreated = $false
    }
    if (Get-NetFirewallRule -Name $ruleName -PolicyStore ActiveStore -ErrorAction SilentlyContinue) { throw 'RULE_REMOVE' }
    $script:ruleName = ''
}


function Measure-Transition027($Sequence,$Mode,$A,$B,$ThirdExitToReadyMs,$Blocked,$CorrectExit) {
    $observed = @()
    $switches = 0
    $retries = @()
    $switchAt = $readyAt = $thirdAt = $null
    foreach ($ev in $Sequence) {
        $d = $ev.data
        if ($ev.kind -ceq 'session.failover') {
            $switches++
            $switchAt = $ev.ms
            $observed += if ($d.from -ceq $A -and $d.to -ceq $B) { 'A>B' } else { 'other' }
            continue
        }
        if ($ev.kind -cne 'session.state') { continue }
        $role = if ($d.profileId -ceq $A) { 'A' } elseif ($d.profileId -ceq $B) { 'B' } else { '?' }
        if ($d.state -cnotin 'Connecting','Connected','Reconnecting','Disconnected','Failed' -or
            $null -eq $d.attempt -or [int]$d.attempt -notin (0..5)) { $observed += 'unexpected'; continue }
        $observed += "$role.$($d.state).$([int]$d.attempt)"
        if ($role -eq 'A' -and $d.state -eq 'Reconnecting') {
            $retries += [int]$d.attempt
            if ($d.attempt -eq 3) { $thirdAt = $ev.ms }
        }
        if ($role -eq 'B' -and $d.state -eq 'Connected') { $readyAt = $ev.ms }
    }
    $expected = @('A.Connecting.0')
    if ($Mode -eq 'drop') { $expected += 'A.Connected.0' }
    $expected += 'A.Reconnecting.1','A.Reconnecting.2','A.Reconnecting.3','A>B','B.Reconnecting.4','B.Connected.0'
    $e = [ordered]@{
        sequence=$observed; retries=$retries; switches=$switches; physicalBlocked=$Blocked
        backupExitMatches=$CorrectExit; limitMs=15000; switchToReadyMs=$null
        thirdExitToReadyMs=$ThirdExitToReadyMs; thirdStartToReadyMs=$null
    }
    $code = 0
    if (($observed -join ',') -cne ($expected -join ',') -or !$CorrectExit) {
        $code = 1
    } else {
        $e.switchToReadyMs = $readyAt - $switchAt
        $e.thirdStartToReadyMs = $readyAt - $thirdAt
        # The service does not emit a timestamp at the exact failure. OpenVPN
        # exits before Start returns an error. Use that upper bound, or the
        # entire last attempt when the process was too short-lived to sample.
        $bound = $ThirdExitToReadyMs
        if ($null -eq $bound) { $bound = $e.thirdStartToReadyMs }
        if ($e.switchToReadyMs -gt 15000) { $code = 1 }
        elseif (!$Blocked -or $bound -lt 0 -or $bound -gt 15000 -or $e.switchToReadyMs -lt 0) { $code = 2 }
    }
    return @{code=$code;evidence=$e}
}

function Invoke-Outage027($Mode) {
    $child = $third = $probe = $null
    $blocked = $false
    try {
        if ((Get-State027).state -cne 'Disconnected') { throw 'VPN_BUSY' }
        $events.Clear()
        if ($Mode -eq 'initial') {
            Block-Primary027
            $null = Invoke-Rpc027 'session.connect' @{profileId=$primary.id}
        } else {
            if ((Connect-Profile027 $primary) -ne $primaryExit) { throw 'UNSTABLE_EXIT' }
            $child = Get-PrimaryProcess027
            if (!$child) { throw 'OPENVPN_OWNER' }
            Block-Primary027
            if (!$child.HasExited) { $child.Kill() }
            if (!$child.WaitForExit(5000)) { throw 'OPENVPN_STOP' }
        }
        $start = $watch.ElapsedMilliseconds
        $seenRetry = $false
        do {
            $s = Get-State027
            if ($s.state -in 'Failed','Disconnected' -or $s.attempt -gt 4) { throw 'NO_HANDOFF' }
            if ($s.profileId -ceq $primary.id) {
                if ($s.state -ceq 'Connected' -and ($Mode -eq 'initial' -or $seenRetry)) { throw 'PRIMARY_UP' }
                if ($s.state -ceq 'Reconnecting') {
                    if (!$seenRetry) { $probe = Start-Trace027 $nicIP; $seenRetry = $true }
                    if (!$third -and $s.attempt -eq 3 -and (Get-Process openvpn -ErrorAction SilentlyContinue)) {
                        $third = Get-PrimaryProcess027
                    }
                }
            } elseif ($s.profileId -ceq $backup.profile.id -and $s.state -ceq 'Connected') {
                break
            }
            Start-Sleep -Milliseconds 100
        } while (($watch.ElapsedMilliseconds - $start) -lt 190000)
        if ($s.state -cne 'Connected' -or $s.profileId -cne $backup.profile.id -or $s.attempt -ne 0) { throw 'NO_HANDOFF' }
        $upper = $null
        if ($third -and $third.HasExited -and $s.startedAt) {
            $upper = [math]::Ceiling((([datetimeoffset]$s.startedAt).UtcDateTime - $third.ExitTime.ToUniversalTime()).TotalMilliseconds)
        }
        if ($probe) {
            $captured = $probe
            $probe = $null
            $blocked = Complete-Trace027 $captured -Blocked
        }
        $address = Complete-Trace027 (Start-Trace027)
        $again = Get-State027
        if ($again.state -cne 'Connected' -or $again.profileId -cne $s.profileId -or $again.startedAt -ne $s.startedAt) {
            throw 'BACKUP_DROPPED'
        }
        return Measure-Transition027 $events $Mode $primary.id $backup.profile.id $upper $blocked ($address -eq $backup.address)
    } finally {
        if ($child) { $child.Dispose() }
        if ($third) { $third.Dispose() }
        try {
            if ($probe) { $null = Complete-Trace027 $probe -Blocked }
        } finally {
            try { if ($channel) { Disconnect-Profile027 } }
            finally { Unblock-Primary027 }
        }
    }
}

function Assert-Guest027 {
    if (!$VM -or $PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'GUEST' }
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'ELEVATION' }
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000) { throw 'GUEST' }
    if (Get-Process splitway-ui,openvpn -ErrorAction SilentlyContinue) { throw 'BUSY' }
    if ((Get-Service MpsSvc).Status -ne 'Running') { throw 'FIREWALL' }
}

function Get-Result027($Checks,$Cleanup) {
    if (!$Cleanup -or $Checks.exitCode -contains 1) { return 1 }
    if ($Checks.exitCode -contains 2 -or
        ($Checks.name -join ',') -cne 'preflight,endpoints,initial,drop,restored') { return 2 }
    return 0
}

if (!$VM -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\[^":\r\n]+$' -or
    [IO.Path]::GetFullPath($LabRoot) -ne $LabRoot -or $PSScriptRoot -ne "$LabRoot\run\027-028" -or
    $BuildPath -ne "$PSScriptRoot\build.json" -or [IO.Path]::GetDirectoryName($ResultsDirectory) -ne "$PSScriptRoot\runs" -or
    [IO.Path]::GetFullPath($ResultsDirectory) -ne $ResultsDirectory -or ![IO.Directory]::Exists($ResultsDirectory) -or
    [IO.File]::Exists("$ResultsDirectory\027.json")) {
    throw 'FRESH_GUEST_RUN_REQUIRED'
}
$report = [ordered]@{
    suite='027'; run=[IO.Path]::GetFileName($ResultsDirectory)
    result='incomplete'; exitCode=2; checks=@(); cleanup=$true
}
$events = [Collections.ArrayList]::new()
$owned = [Collections.ArrayList]::new()
$watch = [Diagnostics.Stopwatch]::StartNew()
$channel = $ruleName = $null
$ruleCreated = $false
$original = $null
$stage = 'preflight'
try {
    Assert-Guest027
    . "$PSScriptRoot\state-016.ps1"
    $build = [IO.File]::ReadAllText($BuildPath) | ConvertFrom-Json
    $channel = Open-State016 $build
    $openVPN = "$($channel.folder)\engines\openvpn\openvpn.exe"
    foreach ($path in @("$($channel.folder)\engines","$($channel.folder)\engines\openvpn",$openVPN)) {
        if ([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) { throw 'LINK_PATH' }
    }
    $original = @(Invoke-Rpc027 'profile.list' | ForEach-Object { $_.id } | Sort-Object)
    $files = Get-ChildItem -LiteralPath $LabRoot -File
    $ovpn = @($files | Where-Object Extension -EQ '.ovpn')
    $awg = @($files | Where-Object Extension -EQ '.vpn')
    if (!$awg.Count) { $awg = @($files | Where-Object Extension -EQ '.conf') }
    if ($ovpn.Count -ne 1 -or $awg.Count -gt 1) { throw 'INPUT_COUNT' }
    $awgFile = if ($awg.Count) { $awg[0].FullName }
    if (!$awgFile -and ![IO.File]::Exists("$LabRoot\proxy-links.txt")) { throw 'BACKUP_INPUT' }
    $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object InterfaceAlias -NotLike 'Splitway*' |
        Sort-Object @{Expression={$_.RouteMetric + $_.InterfaceMetric}} | Select-Object -First 1
    if (!$route) { throw 'NO_ROUTE' }
    $network = Get-NetConnectionProfile -InterfaceIndex $route.InterfaceIndex
    $fw = Get-NetFirewallProfile -Name $network.NetworkCategory.ToString() -PolicyStore ActiveStore
    if ($fw.Enabled -ne 'True') { throw 'FIREWALL' }
    $nicIP = Get-NetIPAddress -InterfaceIndex $route.InterfaceIndex -AddressFamily IPv4 -AddressState Preferred |
        Where-Object { !$_.SkipAsSource } | Select-Object -ExpandProperty IPAddress -First 1
    if (!$nicIP) { throw 'NO_NIC' }
    $direct = Complete-Trace027 (Start-Trace027 $nicIP)
    if ((Complete-Trace027 (Start-Trace027)) -ne $direct) { throw 'UNSTABLE_DIRECT' }
    Save-Step027 $stage 0 @{serviceVerified=$true;physicalControl=$true}

    $stage = 'endpoints'
    $primary = Import-Profile027 (Read-Input027 $ovpn[0].FullName) '027-primary.ovpn'
    if ($primary.protocol -ne 'openvpn') { throw 'PRIMARY_INPUT' }
    try { $primaryExit = Connect-Profile027 $primary } finally { if ($channel) { Disconnect-Profile027 } }
    $backup = Select-Backup027
    $updated = (Invoke-Rpc027 'profile.update' @{id=$primary.id;failoverProfileId=$backup.profile.id;killSwitch=$true}).profile
    if ($updated.id -cne $primary.id -or $updated.failoverProfileId -cne $backup.profile.id -or !$updated.killSwitch) {
        throw 'FAILOVER_LINK'
    }
    Save-Step027 $stage 0 @{primary='openvpn';backup=$backup.kind;distinctExits=$true;killSwitch=$true}

    foreach ($stage in 'initial','drop') {
        $outcome = Invoke-Outage027 $stage
        if (!$channel -or $ruleName -or (Get-State027).state -cne 'Disconnected') { throw 'RESET' }
        Save-Step027 $stage $outcome.code $outcome.evidence
        if ($outcome.code -eq 1) { break }
    }
} catch {
    $reason = Get-Code027 $_
    Save-Step027 $stage 1 @{reason=$reason}
} finally {
    try { Unblock-Primary027 } catch { $report.cleanup = $false }
    if ($null -ne $original) {
        try {
            if (!$channel) { $channel = Open-State016 $build }
            Disconnect-Profile027
            foreach ($id in $owned) {
                try { $null = Invoke-Rpc027 'profile.delete' @{id=$id} }
                catch { $report.cleanup = $false }
            }
            $after = @(Invoke-Rpc027 'profile.list' | ForEach-Object { $_.id } | Sort-Object)
            if (($original -join ',') -cne ($after -join ',') -or (Get-State027).state -cne 'Disconnected') {
                $report.cleanup = $false
            }
            if ($owned.Count -and (Complete-Trace027 (Start-Trace027 $nicIP)) -ne $direct) { $report.cleanup = $false }
        } catch { $report.cleanup = $false }
    }
    if ($channel) { $channel.pipe.Dispose() }
    $cleanupCode = if ($report.cleanup) { 0 } else { 1 }
    Save-Step027 'restored' $cleanupCode @{ok=$report.cleanup}
    $report.exitCode = Get-Result027 $report.checks $report.cleanup
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    [IO.File]::WriteAllText("$ResultsDirectory\027.json", ($report | ConvertTo-Json -Depth 9))
}
exit $report.exitCode
