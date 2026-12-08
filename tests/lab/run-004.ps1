#Requires -RunAsAdministrator
# Feature 004 validation (specs/004-simple-policies quickstart Q1-Q3, SC-001, SC-002), run INSIDE
# the lab VM from an elevated PowerShell, host VPN off, with the bundle's SplitwaySetup.exe next
# to this script:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\004\run-004.ps1
# 0. Snapshots policies and profile assignments, installs SplitwaySetup.exe, then checks
#    that the active rules survived and version-1 policies were converted once (Q4 on the VM).
# Q1 An AmneziaWG profile without a policy, kill switch on: the VPN address is used, the LAN
#    gateway (and <lab>\lan-host.txt "host[:port]", if present) answers directly, the exit's DNS
#    server answers and its route does not use the physical adapter.
# Q2 A whitelist naming a private range (<lab>\vpn-private-range.txt, else 10.250.0.0/16) routes
#    that range away from the physical adapter; the gateway still answers directly.
# Q3 Leak test: captures IPv4 and IPv6 at network adapters with pktmon. Probes a listed and an
#    unlisted address in each family, with a direct baseline to prove the capture sees them.
# Writes <lab>\results\004-<time>.txt. The profile's policy and kill switch are restored and the
# lab policies deleted at the end. Configs are read from the lab folder only.
param(
    [string]$LabRoot = (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent),
    [string]$ProfileName,
    [switch]$SkipInstall
)
$ErrorActionPreference = 'Stop'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = (Resolve-Path -LiteralPath $LabRoot).ProviderPath
$res = Join-Path $lab ("results\004-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$work = Join-Path $env:TEMP ('splitway-004-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force $work | Out-Null
$script:passed = 0; $script:fails = 0; $script:skipped = 0
$data = Join-Path $env:ProgramData 'Splitway'
$ours = @('Splitway-Rules', 'Splitway-AmneziaWG', 'Splitway-OpenVPN')
$local = @('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16', '224.0.0.0/4', '255.255.255.255/32', 'fe80::/10', 'fc00::/7', 'ff00::/8')

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if ($ok) { $script:passed++ } else { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Skip([string]$what, [string]$reason) {
    $script:skipped++
    Log "SKIP ${what}: $reason"
}
function Ip([string]$target = '1.1.1.1') {
    $urlHost = if ($target.Contains(':')) { "[$target]" } else { $target }
    $out = & curl.exe -s --noproxy '*' --max-time 6 "https://$urlHost/cdn-cgi/trace"
    if ($LASTEXITCODE) { return '' }
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() } else { return '' }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:rid = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    Ok 'hello' @{ clientVersion = 'lab-004' }
}
function Close-Pipe {
    if ($script:pipe) { $script:pipe.Dispose(); $script:pipe = $null }
}
function Rpc([string]$method, $params) {
    $script:rid++
    $req = [ordered]@{ v = 1; id = "r$script:rid"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(60000)) { throw "no answer from the service to $method within 60 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event) { continue }
        if ($m.id -eq "r$script:rid") { return $m }
    }
}
function Ok([string]$method, $params) {
    $r = Rpc $method $params
    if ($r.error) { throw "${method}: $($r.error.code) $($r.error.message)" }
    $r.result
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = Ok 'session.status'
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}
function Connect([string]$id) {
    $null = Ok 'session.connect' @{ profileId = $id }
    $s = WaitSession @('Connected', 'Disconnected', 'Failed') 45
    if ($s.state -ne 'Connected' -or $s.profileId -ne $id) { throw "connect: $($s.state), $($s.lastError.code) $($s.lastError.message)" }
}
function Disconnect {
    $null = Ok 'session.disconnect'
    if ((WaitSession @('Disconnected') 20).state -ne 'Disconnected') { throw 'session did not disconnect' }
}
function InstalledService {
    $svc = Get-Service splitway-svc -ErrorAction SilentlyContinue
    if ($svc) { return $svc }
    Get-Service Splitway -ErrorAction SilentlyContinue
}
function SetPolicy([string]$profileId, [string]$policyId) {
    $null = Ok 'profile.update' @{ id = $profileId; policyId = $policyId }
}
function PolicySnapshot {
    $policies = @{}
    foreach ($policy in (Ok 'policy.list')) {
        $listID = $policy.listId
        if ($policy.blacklistListId -and $policy.mode -eq 'blacklist') { $listID = $policy.blacklistListId }
        if ($policy.whitelistListId -and $policy.mode -eq 'whitelist') { $listID = $policy.whitelistListId }
        $ruleJSON = ''
        if ($listID) {
            $list = Ok 'rules.list.get' @{ id = $listID }
            $ruleJSON = ConvertTo-Json -InputObject @($list.rules | Where-Object { $_ }) -Compress -Depth 20
        }
        $policies[$policy.id] = @{ Name = $policy.name; Mode = $policy.mode; ListID = $listID; Rules = $ruleJSON }
    }
    $profiles = @{}
    foreach ($p in (Ok 'profile.list')) { $profiles[$p.id] = [string]$p.policyId }
    @{ Policies = $policies; Profiles = $profiles }
}
function ConversionCount {
    $logs = Get-ChildItem -LiteralPath (Join-Path $data 'logs') -File -Filter 'vpnsvc.log*' -ErrorAction SilentlyContinue
    if (-not $logs) { return 0 }
    @($logs | Select-String -SimpleMatch 'converted policies to version 2').Count
}
function CheckMigration($before, $after, [int]$conversionsBefore) {
    $expected = @($before.Policies.Values | Where-Object { $_.Mode -ne 'off' }).Count
    $same = $after.Policies.Count -eq $expected
    foreach ($id in $before.Policies.Keys) {
        $old = $before.Policies[$id]
        $new = $after.Policies[$id]
        if ($old.Mode -eq 'off') {
            if ($new) { $same = $false }
        } elseif (-not $new -or $new.Name -cne $old.Name -or $new.Mode -ne $old.Mode -or $new.Rules -cne $old.Rules) {
            $same = $false
            Log "Q4 policy changed unexpectedly (ID $id)"
        }
    }
    if ($expected -eq 0 -and $same) {
        Skip 'Q4 preserve active rules' 'the v1 baseline had no blacklist or whitelist policies'
    } else { Check 'Q4 policy names, types and active rules survived' $same "$expected expected policy/policies" }
    $same = $before.Profiles.Count -eq $after.Profiles.Count
    foreach ($id in $before.Profiles.Keys) {
        $want = $before.Profiles[$id]
        if ($before.Policies.ContainsKey($want) -and $before.Policies[$want].Mode -eq 'off') { $want = '' }
        if (-not $after.Profiles.ContainsKey($id) -or $after.Profiles[$id] -ne $want) { $same = $false }
    }
    Check 'Q4 profile assignments survived and mode-off assignments were cleared' $same "$($before.Profiles.Count) profiles"
    $converted = ConversionCount
    Check 'Q4 conversion logged once during upgrade' ($converted -eq $conversionsBefore + 1) "before $conversionsBefore, after $converted"
    Close-Pipe
    Restart-Service -InputObject (InstalledService)
    $null = Open-Pipe
    $null = Ok 'policy.list'
    $restarted = ConversionCount
    Check 'Q4 no second conversion after service restart' ($restarted -eq $converted) "after restart $restarted"
}
function InPrefix([string]$ip, [string]$cidr) {
    $net, $bits = $cidr.Split('/')
    $a = [Net.IPAddress]::Parse($ip).GetAddressBytes(); $n = [Net.IPAddress]::Parse($net).GetAddressBytes()
    if ($a.Length -ne $n.Length) { return $false }
    for ($i = 0; $i -lt $a.Length; $i++) {
        $take = [Math]::Max(0, [Math]::Min(8, [int]$bits - 8 * $i))
        $mask = [byte]((0xFF -shl (8 - $take)) -band 0xFF)
        if (($a[$i] -band $mask) -ne ($n[$i] -band $mask)) { return $false }
    }
    $true
}
function RouteAlias([string]$ip) { (Find-NetRoute -RemoteIPAddress $ip -ErrorAction SilentlyContinue | Select-Object -First 1).InterfaceAlias }
function Reach([string]$target) {
    if ($target -match '^(?:\[([^\]]+)\]|([^:]+)):(\d+)$') {
        $hostName = if ($Matches[1]) { $Matches[1] } else { $Matches[2] }
        return (Test-NetConnection $hostName -Port ([int]$Matches[3]) -WarningAction SilentlyContinue).TcpTestSucceeded
    }
    Test-Connection $target -Count 2 -Quiet
}
# pktmon writes little-endian pcapng enhanced packet blocks for Ethernet adapters.
function Destinations([string]$pcap, [string[]]$sources) {
    $b = [IO.File]::ReadAllBytes($pcap); $out = @{}; $i = 0
    $packets = 0; $ipPackets = 0
    while ($i + 12 -le $b.Length) {
        $type = [BitConverter]::ToUInt32($b, $i); $len = [BitConverter]::ToUInt32($b, $i + 4)
        if ($len -lt 12 -or $i + $len -gt $b.Length) { throw 'invalid pcapng block length' }
        if ($type -eq 6 -and $len -ge 32) {
            $packets++
            $p = $i + 28; $cap = [BitConverter]::ToUInt32($b, $i + 20)
            if ($cap -ge 14 -and $cap -le ($len - 32)) {
                $etherType = ([int]$b[$p + 12] -shl 8) -bor $b[$p + 13]
                $header = $p + 14
                if ($cap -ge 18 -and $etherType -in 0x8100, 0x88A8) {
                    $etherType = ([int]$b[$p + 16] -shl 8) -bor $b[$p + 17]
                    $header += 4
                }
                $ipLength = $cap - ($header - $p)
                $s = ''; $d = ''
                if ($etherType -eq 0x0800 -and $ipLength -ge 20) {
                    $s = ($b[($header + 12)..($header + 15)]) -join '.'
                    $d = ($b[($header + 16)..($header + 19)]) -join '.'
                } elseif ($etherType -eq 0x86DD -and $ipLength -ge 40) {
                    $s = [Net.IPAddress]::new([byte[]]$b[($header + 8)..($header + 23)]).ToString()
                    $d = [Net.IPAddress]::new([byte[]]$b[($header + 24)..($header + 39)]).ToString()
                }
                if ($s) {
                    $ipPackets++
                    if ($s -in $sources) { $out[$d] = 1 + [int]$out[$d] }
                }
            }
        }
        $i += $len
    }
    @{ Destinations = $out; Packets = $packets; IPPackets = $ipPackets }
}
function Capture([string]$name, [string[]]$sources, [string[]]$components, [scriptblock]$action) {
    $etl = Join-Path $work "$name.etl"; $pcap = Join-Path $work "$name.pcapng"
    $start = pktmon start --capture --comp @components --pkt-size 128 --file-size 16 -f $etl
    if ($LASTEXITCODE) { throw "pktmon start failed: $start" }
    try { & $action } finally {
        $stop = pktmon stop
        if ($LASTEXITCODE) { throw "pktmon stop failed: $stop" }
    }
    $out = pktmon etl2pcap $etl -o $pcap
    if ($LASTEXITCODE -or -not (Test-Path -LiteralPath $pcap)) { throw "pktmon conversion failed: $out" }
    $capture = Destinations $pcap $sources
    if ($capture.Packets -eq 0) {
        Log "pktmon recorded no packets for '${name}' (ETL $((Get-Item -LiteralPath $etl).Length) bytes, pcapng $((Get-Item -LiteralPath $pcap).Length) bytes)"
        Log "pktmon start: $($start -join ' ')"
        Log "pktmon stop: $($stop -join ' ')"
        Log "pktmon conversion: $($out -join ' ')"
        Log "pktmon filters: $((pktmon filter list) -join ' ')"
    }
    Remove-Item -LiteralPath $etl, $pcap
    $capture
}
function Browse([string[]]$targets) {
    foreach ($target in $targets) { $null = Ip $target }
    foreach ($url in 'https://www.example.com/', 'https://www.wikipedia.org/', 'https://www.iana.org/') {
        & curl.exe -s --noproxy '*' --max-time 4 -o NUL $url
    }
    foreach ($name in 'example.net', 'iana.org', 'mozilla.org') {
        try { $null = Resolve-DnsName $name -Type A -DnsOnly -QuickTimeout -ErrorAction Stop } catch {}
    }
}

Log "004 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$awg = $null; $imported = ''; $changedProfile = $false; $made = @()
try {
    $setup = Join-Path $bundle 'SplitwaySetup.exe'
    if (-not $SkipInstall -and -not (Test-Path -LiteralPath $setup)) { throw 'put SplitwaySetup.exe next to this script, or use -SkipInstall' }
    $previous = $null; $schema = 0; $alreadyLogged = 0
    $beforeService = InstalledService
    if ($beforeService) {
        Start-Service -InputObject $beforeService
        $previousVersion = (Open-Pipe).serviceVersion
        if ((Ok 'session.status').state -notin 'Disconnected', 'Failed') { throw 'disconnect Splitway in the VM before running this script' }
        if (-not $SkipInstall) {
            $policyFile = Join-Path $data 'policies.json'
            if (Test-Path -LiteralPath $policyFile) { $schema = (Get-Content -LiteralPath $policyFile -Raw | ConvertFrom-Json).schemaVersion }
            $previous = PolicySnapshot
            $alreadyLogged = ConversionCount
        }
        Close-Pipe
        Log "installed service before test: $previousVersion; policy schema $schema"
    }

    if (-not $SkipInstall) {
        $installerVersion = (Get-Item -LiteralPath $setup).VersionInfo.ProductVersion
        $copy = Join-Path $work 'SplitwaySetup.exe' # msiexec refuses \\tsclient
        Copy-Item -LiteralPath $setup -Destination $copy
        $setupLog = Join-Path $work 'setup.log'
        $savedSetupLog = $res -replace '\.txt$', '-setup.txt'
        $logLocation = $setupLog
        try {
            $x = Start-Process $copy -ArgumentList '/passive', '/norestart', '/log', "`"$setupLog`"" -WindowStyle Hidden -Wait -PassThru
        } finally {
            if (Test-Path -LiteralPath $setupLog) {
                try {
                    Copy-Item -LiteralPath $setupLog -Destination $savedSetupLog
                    $logLocation = $savedSetupLog
                } catch { Log "could not copy the setup log; see $setupLog" }
            }
            Remove-Item -LiteralPath $copy -ErrorAction SilentlyContinue
        }
        if ($x.ExitCode -eq 3010) { throw 'setup requires a reboot; reboot the VM and rerun with -SkipInstall' }
        if ($x.ExitCode -ne 0) { throw "setup failed: $($x.ExitCode), see $logLocation" }
    }
    $installedService = InstalledService
    if (-not $installedService) { throw 'Splitway service is missing' }
    Start-Service -InputObject $installedService
    $version = (Open-Pipe).serviceVersion
    Log "service under test: $version"
    if (-not $SkipInstall -and $version -ne $installerVersion) { throw "setup version $installerVersion does not match service $version" }
    if ((Ok 'session.status').state -notin 'Disconnected', 'Failed') { throw 'Splitway connected after setup; disconnect it and rerun' }
    $current = PolicySnapshot
    $bad = @($current.Policies.Values | Where-Object { -not $_.ListID -or $_.Mode -notin 'blacklist', 'whitelist' })
    $uniqueLists = @($current.Policies.Values | ForEach-Object { $_.ListID } | Sort-Object -Unique)
    if ($bad.Count -or $current.Policies.Count -ne $uniqueLists.Count) { throw 'expected version-2 policies with one distinct list each' }
    Check 'version-2 policy shape' $true "$($current.Policies.Count) policies"
    if ($previous -and $schema -eq 1) {
        CheckMigration $previous $current $alreadyLogged
    } else { Skip 'Q4 upgrade migration' 'no v1 baseline with installer; restore a VM snapshot with v1 data to test migration' }

    $own = Ip
    if (-not $own) { throw 'the direct IPv4 probe is unavailable in the VM' }
    $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object { $_.InterfaceAlias -notin $ours } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    if (-not $route -or $route.NextHop -eq '0.0.0.0') { throw 'no IPv4 LAN gateway found' }
    $phys = $route.InterfaceAlias; $gw = $route.NextHop
    $route6 = Get-NetRoute -DestinationPrefix '::/0' -ErrorAction SilentlyContinue | Where-Object { $_.InterfaceAlias -notin $ours } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    $indices = @($route.InterfaceIndex; if ($route6) { $route6.InterfaceIndex }) | Sort-Object -Unique
    $sources = @(Get-NetIPAddress -InterfaceIndex $indices | ForEach-Object { [Net.IPAddress]::Parse($_.IPAddress).ToString() -replace '%\d+$', '' })
    $profiles = @((Ok 'profile.list') | Where-Object { $_.protocol -eq 'amneziawg' })
    $awg = $profiles | Where-Object { -not $ProfileName -or $_.name -eq $ProfileName } | Select-Object -First 1
    if ($ProfileName -and -not $awg) { throw 'the selected AmneziaWG profile does not exist' }
    if (-not $awg) {
        $f = Get-ChildItem -LiteralPath $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf' } | Select-Object -First 1
        if (-not $f) { throw 'no AmneziaWG profile and no .vpn/.conf in the lab folder' }
        $awg = (Ok 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }).profile
        $imported = $awg.id
        Check 'imported profile has no policy (FR-004)' (-not $awg.policyId) ''
    } else { Skip 'profile import' 'using an existing AmneziaWG profile' }
    $origPolicy = [string]$awg.policyId; $origKs = [bool]$awg.killSwitch
    $server = $awg.settings.peer.endpoint.host
    if (-not $server) { throw 'the AmneziaWG profile has no endpoint' }
    $address = $null
    $serverIPs = if ([Net.IPAddress]::TryParse($server, [ref]$address)) {
        $address.ToString()
    } else { [Net.Dns]::GetHostAddresses($server) | ForEach-Object { $_.ToString() } }
    if (-not $serverIPs) { throw 'could not resolve the AmneziaWG endpoint' }
    $dnsServers = @($awg.settings.dns | Where-Object { $_ })
    if (-not $dnsServers.Count) { $dnsServers = @('1.1.1.1') } # AmneziaWG's default resolver
    $changedProfile = $true
    $null = Ok 'profile.update' @{ id = $awg.id; policyId = ''; killSwitch = $true }

    # --- Q1 no policy, kill switch on
    Log '=== Q1 no policy, kill switch on'
    Connect $awg.id
    $ip = Ip
    Check 'Q1 public IPv4 changes when connected' ([bool]$ip -and $ip -ne $own) ''
    $gatewayAlias = RouteAlias $gw
    Check 'Q1 LAN gateway answers directly' ((Reach $gw) -and $gatewayAlias -eq $phys) "route $gatewayAlias"
    $lanHost = Join-Path $lab 'lan-host.txt'
    if (Test-Path -LiteralPath $lanHost) {
        $lanTarget = (Get-Content -LiteralPath $lanHost -TotalCount 1).Trim()
        Check 'Q1 optional LAN device answers' (Reach $lanTarget) ''
    } else { Skip 'Q1 optional LAN device' 'add lan-host.txt with a host or host:port to test a specific device' }
    foreach ($dns in $dnsServers) {
        $answered = try { $null = Resolve-DnsName 'example.com' -Server $dns -Type A -DnsOnly -QuickTimeout -ErrorAction Stop; $true } catch { $false }
        $alias = RouteAlias $dns
        Check 'Q1 exit DNS answers through the tunnel (FR-007)' ($answered -and $alias -in $ours) "answered $answered, route $alias"
    }

    # --- Q2 whitelist naming a private range
    Log '=== Q2 whitelist naming a private range'
    $rangeFile = Join-Path $lab 'vpn-private-range.txt'
    $range = if (Test-Path -LiteralPath $rangeFile) { (Get-Content -LiteralPath $rangeFile -TotalCount 1).Trim() } else { '10.250.0.0/16' }
    $probe = $range.Split('/')[0]
    $originalRoute = RouteAlias $probe
    Disconnect
    $wl = Ok 'policy.save' @{ name = '004 lab whitelist'; mode = 'whitelist' }; $made += $wl.id
    $null = Ok 'rules.list.save' @{ id = $wl.listId; name = $wl.name; rules = @(@{ kind = 'cidr'; value = $range; comment = '004 Q2' }) }
    SetPolicy $awg.id $wl.id
    Connect $awg.id
    $alias = RouteAlias $probe
    Check "Q2 whitelisted $range uses a VPN interface (FR-008)" ($alias -in $ours) "before: $originalRoute, after: $alias"
    $gatewayAlias = RouteAlias $gw
    Check 'Q2 LAN gateway still direct' ((Reach $gw) -and $gatewayAlias -eq $phys) "route $gatewayAlias"

    # --- Q3 leak test
    Disconnect
    Log '=== Q3 direct capture baseline'
    $adapterMacs = @(Get-NetAdapter | Where-Object { $_.ifIndex -in $indices -and $_.MacAddress } | ForEach-Object { $_.MacAddress -replace '[:-]', '' })
    $components = @(pktmon list | ForEach-Object {
        if ($_ -match '^\s*(\d+)\s+((?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2})\s+' -and ($Matches[2] -replace '[:-]', '') -in $adapterMacs) { $Matches[1] }
    } | Sort-Object -Unique)
    if (-not $components.Count) { $components = @('nics') }
    Log "Q3 pktmon components: $($components -join ', ')"
    # The VPN server and exit resolver already have explicit routes regardless of the policy.
    $reserved = @($serverIPs) + $dnsServers
    $candidates = @(@{ Family = 'IPv4'; Addresses = @('1.0.0.1', '1.1.1.1', '1.0.0.2', '1.1.1.2', '1.0.0.3', '1.1.1.3') })
    if ($route6 -and (Ip '2606:4700:4700::1111')) {
        $candidates += @{ Family = 'IPv6'; Addresses = @('2606:4700:4700::1001', '2606:4700:4700::1111', '2606:4700:4700::1002', '2606:4700:4700::1112') }
    } else { Skip 'Q3 IPv6 probes' 'the VM could not reach the public IPv6 baseline' }
    $baselineTargets = @($candidates | ForEach-Object { $_.Addresses } | Where-Object { $_ -notin $reserved })
    $baselineCapture = Capture 'baseline' $sources $components { Browse $baselineTargets }
    $direct = $baselineCapture.Destinations
    Log "Q3 capture counted $($baselineCapture.Packets) packet records, $($baselineCapture.IPPackets) IPv4/IPv6 frames and $($direct.Count) distinct destinations from ($($sources -join ', '))"
    $probeGroups = @()
    foreach ($group in $candidates) {
        $visible = @($group.Addresses | Where-Object { $_ -notin $reserved -and $direct.ContainsKey($_) })
        $available = @($group.Addresses | Where-Object { $_ -notin $reserved })
        Check "Q3 $($group.Family) direct capture baseline" ($visible.Count -ge 2) "sent to: $($available -join ', '); seen: $($visible -join ', ')"
        if ($visible.Count -ge 2) { $probeGroups += @{ Family = $group.Family; Listed = $visible[0]; Control = $visible[1] } }
    }
    if (-not $probeGroups.Count) { throw 'Q3 could not establish a direct capture baseline' }
    $probeTargets = @($probeGroups | ForEach-Object { $_.Listed; $_.Control })
    $probeRules = @($probeGroups | ForEach-Object { @{ kind = 'ip'; value = $_.Listed; comment = '004 Q3' } })
    $bl = Ok 'policy.save' @{ name = '004 lab blacklist'; mode = 'blacklist' }; $made += $bl.id
    $null = Ok 'rules.list.save' @{ id = $bl.listId; name = $bl.name; rules = $probeRules }
    $null = Ok 'rules.list.save' @{ id = $wl.listId; name = $wl.name; rules = $probeRules }
    foreach ($case in @(@{ name = 'no policy'; id = '' }, @{ name = 'blacklist'; id = $bl.id }, @{ name = 'whitelist'; id = $wl.id })) {
        Log "=== Q3 leak test: $($case.name)"
        SetPolicy $awg.id $case.id
        Connect $awg.id
        $dst = (Capture ($case.name -replace ' ', '-') $sources $components { Browse $probeTargets }).Destinations
        Check "Q3 $($case.name) capture saw VPN endpoint traffic" (@($serverIPs | Where-Object { $dst.ContainsKey($_) }).Count -gt 0) ''
        foreach ($group in $probeGroups) {
            $listed = $dst.ContainsKey($group.Listed)
            $control = $dst.ContainsKey($group.Control)
            Check "Q3 $($case.name) $($group.Family) probe routing" ($listed -eq ($case.name -eq 'blacklist') -and $control -eq ($case.name -eq 'whitelist')) "listed direct=$listed, unlisted direct=$control"
        }
        if ($case.name -ne 'whitelist') {
            $allowed = @($serverIPs) + @(if ($case.name -eq 'blacklist') { $probeRules | ForEach-Object { $_.value } })
            $leaks = @($dst.Keys | Where-Object { $d = $_; $d -notin $allowed -and -not ($local | Where-Object { InPrefix $d $_ }) })
            Check "Q3 $($case.name) only allowed direct destinations" ($leaks.Count -eq 0) ($leaks -join ', ')
        }
        Disconnect
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe -and ($changedProfile -or $imported -or $made.Count)) {
        try { Disconnect } catch { Check 'cleanup disconnect' $false "$_" }
        if ($imported) {
            try { $null = Ok 'profile.delete' @{ id = $imported } } catch { Check 'cleanup temporary profile' $false "$_" }
        } elseif ($changedProfile) {
            try { $null = Ok 'profile.update' @{ id = $awg.id; policyId = $origPolicy; killSwitch = $origKs } } catch { Check 'cleanup restore profile' $false "$_" }
        }
        foreach ($id in $made) {
            try { $null = Ok 'policy.delete' @{ id = $id } } catch { Check 'cleanup temporary policy' $false "$_" }
        }
    }
    Close-Pipe
    Log "004 done: PASS=$script:passed FAIL=$script:fails SKIP=$script:skipped. Results: $res"
}
if ($script:fails) { exit 1 }
exit 0
