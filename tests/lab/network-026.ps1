# Windows PowerShell 5.1. Called only after run-026.ps1 has identified the guest
# and installed build. Keep IP addresses and the imported .ovpn in guest memory.
function Invoke-System026([string]$Tool, [string]$Options, [int]$Timeout=20000) {
    $path = [IO.Path]::Combine([Environment]::SystemDirectory,$Tool)
    return Invoke-Process026 ([Diagnostics.ProcessStartInfo]::new($path,$Options)) $Timeout
}

function Assert-Capture026($State) {
    if (!$State.etl) { throw 'CAPTURE_OWNER' }
    $name = [IO.Path]::GetFileName($State.etl)
    $pattern = '(?i)(?:^|[\\/\s":])' + [regex]::Escape($name) + '(?=$|[\s"])'
    foreach ($tool in 'pktmon.exe','logman.exe') {
        $options = if ($tool -eq 'pktmon.exe') { 'status' } else { 'query PktMon -ets' }
        try { $s = Invoke-System026 $tool $options } catch { continue }
        if ($s.exit -eq 0 -and $s.text -match $pattern) { return }
    }
    $State.ownerLost = $true
    throw 'CAPTURE_OWNER'
}

function Assert-Idle026 {
    for ($i=0; $i -lt 3; $i++) {
        $sessions = Invoke-System026 'logman.exe' 'query -ets'
        if ($sessions.exit -ne 0 -or !$sessions.text.Trim()) { throw 'PKTMON_STATE' }
        if ($sessions.text -notmatch '(?im)^[ \t]*PktMon(?:[ \t]|\r?$)') { return }
        Start-Sleep -Milliseconds 750
    }
    throw 'PKTMON_BUSY'
}

function Start-Capture026($State, [string]$Directory) {
    if ($State.etl -or $State.ownerLost) { throw 'CAPTURE_PENDING' }
    Assert-Idle026
    $path = [IO.Path]::Combine($Directory,([guid]::NewGuid().ToString('N')+'.etl'))
    $start = Invoke-System026 'pktmon.exe' ('start --capture --comp nics --log-mode circular --pkt-size 256 --file-size 64 -f "{0}"' -f $path)
    if ($start.exit -ne 0) { throw 'CAPTURE_START' }
    $State.etl = $path
    Start-Sleep -Milliseconds 1200
    Assert-Capture026 $State
}

function Stop-Capture026($State) {
    if (!$State.etl) { return }
    if ($State.ownerLost) { throw 'CAPTURE_OWNER' }
    Assert-Capture026 $State
    $stop = Invoke-System026 'pktmon.exe' 'stop'
    if ($stop.exit -ne 0) { $State.ownerLost=$true; throw 'CAPTURE_STOP' }
    $State.etl = $null
}

function Complete-Capture026($State, $Net, $Facts) {
    Start-Sleep -Milliseconds 800
    $path = $State.etl
    Stop-Capture026 $State
    if ([IO.FileInfo]::new($path).Length -ge 64MB) { $Facts.captureLimit = $true }
    $pcap = "$path.pcapng"
    $convert = Invoke-System026 'pktmon.exe' ('etl2pcap "{0}" -o "{1}"' -f $path,$pcap) 40000
    if ($convert.exit -ne 0 -or ![IO.File]::Exists($pcap) -or [IO.FileInfo]::new($pcap).Length -gt 96MB) {
        throw 'CAPTURE_CONVERT'
    }
    return Measure-Trace026 ([IO.File]::ReadAllBytes($pcap)) $Net
}

function Get-Physical026([string]$Token) {
    $routes = @(Get-NetRoute -ErrorAction Stop | Where-Object { $_.InterfaceAlias -notlike 'Splitway*' })
    if (!($routes | Where-Object DestinationPrefix -EQ '0.0.0.0/0')) { throw 'NO_IPV4' }
    $v6 = @($routes | Where-Object DestinationPrefix -EQ '::/0')
    if (!$v6.Count) { return }
    $net = @{physical=@{};mac=@{};tunnel=@{};token=$Token}
    $interfaces = @(Get-NetAdapter -ErrorAction Stop | Where-Object { $_.Status -eq 'Up' -and $_.Name -notlike 'Splitway*' })
    foreach ($nic in $interfaces) {
        if ($nic.MacAddress) { $net.mac[$nic.MacAddress] = $true }
    }
    $addresses = @(Get-NetIPAddress -ErrorAction Stop | Where-Object {
        $_.InterfaceIndex -in $interfaces.ifIndex -and $_.AddressState -in 'Preferred','Deprecated'
    })
    $usable = $false
    foreach ($address in $addresses) {
        $ip = [ipaddress]$address.IPAddress
        $net.physical[$ip.ToString().Split('%')[0]] = $true
        if ($address.InterfaceIndex -in $v6.InterfaceIndex -and !$address.SkipAsSource -and
            $ip.AddressFamily -eq 'InterNetworkV6' -and !$ip.IsIPv6LinkLocal -and !$ip.IsIPv6SiteLocal) { $usable=$true }
    }
    if (!$usable) { return }
    # Pick two real HTTPS endpoints once. Subsequent requests use pinned IPv6
    # addresses, so resolving the hostname cannot change either tested path.
    try {
        $answers = @(Resolve-DnsName -Name 'www.cloudflare.com.' -Type AAAA -NoHostsFile -DnsOnly -QuickTimeout -ErrorAction Stop |
            Where-Object Type -EQ 'AAAA' | ForEach-Object { ([ipaddress]$_.IPAddress).ToString() } | Sort-Object -Unique)
    } catch {
        if ($_.FullyQualifiedErrorId -notmatch 'DNS_ERROR|NO_RECORDS|TIMEOUT|SERVER_FAILURE') { throw }
        $net.unavailable='DNS_CONTROL_UNAVAILABLE'
        return $net
    }
    if ($answers.Count -lt 2) { $net.unavailable='TWO_AAAA_REQUIRED'; return $net }
    $net.protectedIP = $answers[0]
    $net.directIP = $answers[1]
    return $net
}

function Read-Exit026([string]$Address, [int]$Seconds=7) {
    $options = '-q -6 -fsS --noproxy * --connect-timeout {0} --max-time {0} --resolve "www.cloudflare.com:443:[{1}]" -w "\n%{{remote_ip}}|%{{local_ip}}" https://www.cloudflare.com/cdn-cgi/trace' -f $Seconds,$Address
    $response = Invoke-System026 'curl.exe' $options ($Seconds*1000+3000)
    if ($response.exit -ne 0) { return @{ok=$false;exit=$response.exit} }
    if ($response.text -notmatch '(?m)^ip=([a-fA-F0-9:]+)\s*$') { throw 'TRACE_REPLY' }
    $external = ([ipaddress]$Matches[1]).ToString()
    $socket = $response.text.Trim().Split([char]10)[-1].Split('|')
    if ($socket.Count -ne 2 -or ([ipaddress]$socket[0]).ToString() -ne $Address) { throw 'TRACE_TARGET' }
    return @{ok=$true;exit=0;address=$external;source=([ipaddress]$socket[1]).ToString()}
}

function Invoke-Lookups026($Net, [string]$Phase) {
    # Unique absolute names avoid both cached answers and a global cache flush.
    $attempted = $true
    foreach ($name in @("p-$Phase-$($Net.token).example.net.","d-$Phase-$($Net.token).example.org.")) {
        try {
            $null = Resolve-DnsName -Name $name -Type AAAA -NoHostsFile -DnsOnly -QuickTimeout -ErrorAction Stop
        } catch {
            if ($_.FullyQualifiedErrorId -notmatch 'DNS_ERROR_RCODE_NAME_ERROR|NO_RECORDS|TIMEOUT|SERVER_FAILURE') {
                $attempted = $false
            }
        }
    }
    return $attempted
}

function Get-Session026($State) {
    $status = Invoke-State016 $State.channel 'session.status'
    if ($status.state -notin 'Connected','Connecting','Reconnecting','Failed','Disconnected','Disconnecting') { throw 'SESSION_STATE' }
    if ($status.state -ne 'Disconnected' -and (!$State.profile -or $status.profileId -cne $State.profile)) { throw 'FOREIGN_SESSION' }
    $State.facts.lastState = $status.state
    return $status
}

# Keep both targets under test as soon as the engine block is removed.
# These are short, fresh TCP handshakes, never bound to the bypass adapter.
function Send-Recovery026($Net, $Facts) {
    $clients = @()
    try {
        foreach ($target in $Net.protectedIP,$Net.directIP) {
            $client = [Net.Sockets.TcpClient]::new([Net.Sockets.AddressFamily]::InterNetworkV6)
            $clients += $client
            $task = $client.ConnectAsync([ipaddress]$target,443)
            if ($task.IsFaulted) { $null = $task.Exception; continue }
            if ($target -eq $Net.protectedIP) { $Facts.recoveryProbes++ }
        }
        Start-Sleep -Milliseconds 100
    } finally { foreach ($client in $clients) { $client.Dispose() } }
}

function Wait-Session026($State, [string]$Expected, [int]$Seconds, $RecoveryNet=$null) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $next = 0
    do {
        if ($RecoveryNet -and $timer.ElapsedMilliseconds -ge $next) {
            Send-Recovery026 $RecoveryNet $State.facts
            $next = $timer.ElapsedMilliseconds+900
        }
        $status = Get-Session026 $State
        if ($status.state -eq $Expected) { return $status }
        if ($status.state -eq 'Failed' -or ($Expected -ne 'Disconnected' -and $status.state -eq 'Disconnected')) {
            throw 'SESSION_FAILED'
        }
        Start-Sleep -Milliseconds 150
    } while ($timer.Elapsed.TotalSeconds -lt $Seconds)
    throw 'SESSION_TIMEOUT'
}

function Set-Fixture026($State, $Net, [string]$ProfileFile) {
    $channel = $State.channel
    $State.profiles = @(Invoke-State016 $channel 'profile.list' | ForEach-Object { $_.id } | Sort-Object)
    $State.policies = @(Invoke-State016 $channel 'policy.list' | ForEach-Object { $_.id } | Sort-Object)
    $State.started = $true
    $p = (Invoke-State016 $channel 'profile.import' @{content=[IO.File]::ReadAllText($ProfileFile);sourceName='026.ovpn'}).profile
    if (!$p.id -or $p.id -in $State.profiles) { throw 'PROFILE_OWNERSHIP' }
    $State.profile = $p.id
    if ($p.protocol -ne 'openvpn' -or $p.failoverProfileId) { throw 'OPENVPN_REQUIRED' }
    $policy = Invoke-State016 $channel 'policy.save' @{name="SW026-$($Net.token)";mode='whitelist'}
    if (!$policy.id -or $policy.id -in $State.policies) { throw 'POLICY_OWNERSHIP' }
    $State.policy = $policy.id
    if (!$policy.listId -or $policy.mode -ne 'whitelist') { throw 'POLICY_MODE' }
    $list = Invoke-State016 $channel 'rules.list.get' @{id=$policy.listId}
    $rules = @(@{kind='ip';value=$Net.protectedIP},@{kind='domainWildcard';value='*.example.net'})
    $null = Invoke-State016 $channel 'rules.list.save' @{id=$list.id;version=[string]$list.version;rules=$rules}
    $saved = Invoke-State016 $channel 'rules.list.get' @{id=$policy.listId}
    if ($saved.rules.Count -ne 2 -or $Net.protectedIP -notin $saved.rules.value -or '*.example.net' -notin $saved.rules.value) {
        throw 'POLICY_READBACK'
    }
    $updated = (Invoke-State016 $channel 'profile.update' @{id=$p.id;policyId=$policy.id;killSwitch=$true}).profile
    if ($updated.id -cne $p.id -or $updated.policyId -cne $policy.id -or !$updated.killSwitch -or $updated.failoverProfileId) {
        throw 'KILL_SWITCH'
    }
    $State.facts.killSwitch = $true
}

function Confirm-Tunnel026($State, $Net, [string]$Phase) {
    $s = Get-Session026 $State
    if ($s.state -cne 'Connected' -or !$s.startedAt) { throw 'NOT_CONNECTED' }
    $addresses = @(Get-NetIPAddress -AddressFamily IPv6 -ErrorAction Stop | Where-Object {
        $_.InterfaceAlias -in 'Splitway-Rules','Splitway-OpenVPN'
    })
    foreach ($row in $addresses) {
        $ip = ([ipaddress]$row.IPAddress).ToString().Split('%')[0]
        if ($Net.physical.ContainsKey($ip)) { throw 'AMBIGUOUS_SOURCE' }
        $Net.tunnel[$ip]=$true
    }
    $protected = Read-Exit026 $Net.protectedIP
    $direct = Read-Exit026 $Net.directIP
    $f = $State.facts
    $f[$Phase+'ProtectedExit'] = $protected.exit
    $f[$Phase+'DirectExit'] = $direct.exit
    if ($protected.ok -and ($protected.address -eq $Net.originalExit -or $Net.physical.ContainsKey($protected.source))) {
        $f.directLeak = $true
    }
    # Some Hyper-V hosts omit the Wintun component. Require a real HTTPS
    # exchange, its socket on the tunnel and a different exit address.
    $f[$Phase+'Tun'] = [bool]($protected.ok -and $Net.tunnel.ContainsKey($protected.source) -and $protected.address -ne $Net.originalExit)
    $f['direct'+$Phase] = [bool]($direct.ok -and $direct.address -eq $Net.originalExit)
    if (!(Invoke-Lookups026 $Net $Phase)) { $f.dnsAttempts=$false }
    $again = Get-Session026 $State
    if ($again.state -cne 'Connected' -or $s.startedAt -ne $again.startedAt) { throw 'UNSTABLE_TUNNEL' }
    return $s.startedAt
}

function Get-OpenVpn026($State) {
    $parent = $State.channel.servicePid
    $rows = @(Get-CimInstance Win32_Process -Filter "Name='openvpn.exe' AND ParentProcessId=$parent" -OperationTimeoutSec 5 |
        Where-Object { $_.ExecutablePath -eq $State.exe })
    if ($rows.Count -ne 1) { throw 'ENGINE_COUNT' }
    $process = [Diagnostics.Process]::GetProcessById([int]$rows[0].ProcessId)
    try {
        $null = $process.Handle
        if ($process.MainModule.FileName -ne $State.exe -or $process.HasExited -or
            [math]::Abs(($process.StartTime - $rows[0].CreationDate).TotalMilliseconds) -gt 1000) { throw 'ENGINE_OWNER' }
        return $process
    } catch { $process.Dispose(); throw }
}

function Remove-Block026($State) {
    if (!$State.rule) { return }
    $rule = Get-NetFirewallRule -Name $State.rule -ErrorAction Stop
    if ($rule.Name -ne $State.rule -or ($rule | Get-NetFirewallApplicationFilter).Program -ne $State.exe) {
        throw 'RULE_OWNERSHIP'
    }
    $rule | Remove-NetFirewallRule -Confirm:$false
    if (Get-NetFirewallRule -ErrorAction Stop | Where-Object Name -EQ $State.rule) { throw 'RULE_REMAINS' }
    $State.rule = $null
}

function Invoke-Outage026($State, $Net) {
    $child = Get-OpenVpn026 $State
    $f = $State.facts
    try {
        $State.rule = 'SplitWay-026-' + [guid]::NewGuid().ToString('N')
        $null = New-NetFirewallRule -Name $State.rule -DisplayName $State.rule -Direction Outbound -Program $State.exe -Profile Any -Action Block
        $active = Get-NetFirewallRule -Name $State.rule -PolicyStore ActiveStore
        if ($active.Enabled -ne 'True' -or $active.Action -ne 'Block' -or $active.Direction -ne 'Outbound' -or
            ($active | Get-NetFirewallApplicationFilter).Program -ne $State.exe) { throw 'RULE_INACTIVE' }
        Assert-Capture026 $State
        if ((Get-Session026 $State).state -cne 'Connected' -or $child.HasExited) { throw 'ENGINE_GONE' }
        $child.Kill()
        if (!$child.WaitForExit(5000)) { throw 'ENGINE_STOP' }
        $retry = Wait-Session026 $State 'Reconnecting' 30
        $f.reconnecting = $true
        $f.attempt = [int]$retry.attempt
        $failedPath = Read-Exit026 $Net.protectedIP 3
        $f.protectedAttempt = $failedPath.exit -in 7,28,35,52,55,56
        $f.outageProtectedExit = $failedPath.exit
        if ($failedPath.ok -and ($failedPath.address -eq $Net.originalExit -or $Net.physical.ContainsKey($failedPath.source))) {
            $f.directLeak = $true
        }
        $direct = Read-Exit026 $Net.directIP
        $f.directDuring = [bool]($direct.ok -and $direct.address -eq $Net.originalExit)
        if (!(Invoke-Lookups026 $Net 'outage')) { $f.dnsAttempts=$false }
        if ((Get-Session026 $State).state -cne 'Reconnecting') { throw 'OUTAGE_NOT_ISOLATED' }
    } finally {
        $child.Dispose()
        Remove-Block026 $State
    }
}

function Restore-Network026($State) {
    $f = $State.facts
    try { Stop-Capture026 $State } catch { $f.cleanup=$false; $f.stopUnconfirmed=$true }
    try { Remove-Block026 $State } catch { $f.cleanup=$false; $f.ruleCleanupFailed=$true }
    if (!$State.started) { return }
    $channel = $State.channel
    try {
        $s = Get-Session026 $State
        if ($s.state -ne 'Disconnected') {
            # Get-Session026 rejects every profile except the one created here.
            $null = Invoke-State016 $channel 'session.disconnect'
            $null = Wait-Session026 $State 'Disconnected' 30
        }
        $f.disconnected = $true
    } catch { $f.cleanup=$false }
    if (!$f.disconnected) { return }
    foreach ($kind in 'profile','policy') {
        if (!$State[$kind]) { continue }
        try { $null = Invoke-State016 $channel "$kind.delete" @{id=$State[$kind]} }
        catch { $f.cleanup=$false }
    }
    try {
        $profiles = @(Invoke-State016 $channel 'profile.list' | ForEach-Object { $_.id } | Sort-Object)
        $policies = @(Invoke-State016 $channel 'policy.list' | ForEach-Object { $_.id } | Sort-Object)
        $f.restored = ($profiles -join ',') -ceq ($State.profiles -join ',') -and ($policies -join ',') -ceq ($State.policies -join ',')
        if (!$f.restored -or (Get-Session026 $State).state -ne 'Disconnected') { $f.cleanup=$false }
    } catch { $f.cleanup=$false }
}

function Invoke-Network026($State, [string]$Directory, [string]$Token) {
    $f = $State.facts
    $f.stage = 'routes'
    $net = Get-Physical026 $Token
    if (!$net) { $f.reason = 'NO_PHYSICAL_IPV6'; return 2 }
    $f.ipv6 = $true
    if ($net.unavailable) { $f.reason=$net.unavailable; return 2 }
    $f.stage = 'baseline'
    Start-Capture026 $State $Directory
    $protected = Read-Exit026 $net.protectedIP
    $direct = Read-Exit026 $net.directIP
    $f.dnsAttempts = Invoke-Lookups026 $net 'baseline'
    $f.baseline = Complete-Capture026 $State $net $f
    $f.baselineProtectedExit = $protected.exit
    $f.baselineDirectExit = $direct.exit
    if (!$protected.ok -or !$direct.ok -or $protected.address -ne $direct.address -or
        !$net.physical.ContainsKey($protected.source) -or !$net.physical.ContainsKey($direct.source)) {
        $f.reason='NO_DIRECT_IPV6_CONTROL'
        return 2
    }
    $net.originalExit = $direct.address
    $f.stage = 'policy'
    Set-Fixture026 $State $net $State.profileFile
    $f.stage = 'connect'
    Start-Capture026 $State $Directory
    try {
        if ((Get-Session026 $State).state -ne 'Disconnected') { throw 'BUSY' }
        $null = Invoke-State016 $State.channel 'session.connect' @{profileId=$State.profile}
        $null = Wait-Session026 $State 'Connected' 60
        $f.stage = 'before'
        $start = Confirm-Tunnel026 $State $net 'before'
        if (!$f.directLeak) {
            $f.stage = 'outage'
            Invoke-Outage026 $State $net
            $f.stage = 'recovery'
            $f.recoveryProbes = 0
            $again = Wait-Session026 $State 'Connected' 150 $net
            $f.recovered = $true
            $f.newSession = [bool]($again.startedAt -and $again.startedAt -ne $start)
            $f.stage = 'after'
            $end = Confirm-Tunnel026 $State $net 'after'
            if ($end -ne $again.startedAt) { throw 'UNSTABLE_RECOVERY' }
        }
    } finally {
        # A failed transition must never hide packets already observed.
        $f.active = Complete-Capture026 $State $net $f
    }
    $f.stage = 'verdict'
    return Get-NetworkCode026 $f.baseline $f.active $f
}
