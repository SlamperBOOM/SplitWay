#Requires -RunAsAdministrator
# Feature 004 validation (specs/004-simple-policies quickstart Q1-Q3, SC-001, SC-002), run INSIDE
# the lab VM from an elevated PowerShell, host VPN off, with the bundle's SplitwaySetup.exe next
# to this script:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\004\run-004.ps1
# 0. Installs SplitwaySetup.exe over the installed client (upgrade): the version-1 policies
#    convert once (quickstart Q4 on the VM's data).
# Q1 An AmneziaWG profile without a policy, kill switch on: the VPN address is used, the LAN
#    gateway (and <lab>\lan-host.txt "host[:port]", if present) answers directly, the exit's DNS
#    server answers and its route does not use the physical adapter.
# Q2 A whitelist naming a private range (<lab>\vpn-private-range.txt, else 10.250.0.0/16) routes
#    that range away from the physical adapter; the gateway still answers directly.
# Q3 Leak test: pktmon on the physical adapter while browsing, for no policy, a blacklist naming
#    1.0.0.1 and a whitelist naming 1.0.0.1. No policy and blacklist: every outgoing packet goes
#    to the VPN server, a local range or (blacklist) 1.0.0.1. Whitelist: 1.0.0.1 never leaves
#    directly.
# Writes <lab>\results\004-<time>.txt. The profile's policy and kill switch are restored and the
# lab policies deleted at the end. Configs are read from the lab folder only.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$res = Join-Path $lab ("results\004-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$work = Join-Path $env:TEMP 'cvpn-004'
New-Item -ItemType Directory -Force $work | Out-Null
$script:fails = 0
$data = Join-Path $env:ProgramData 'Splitway'
$ours = @('Splitway-Rules', 'Splitway-AmneziaWG', 'Splitway-OpenVPN')
$local = @('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16', '224.0.0.0/4', '255.255.255.255/32')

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
$script:pipe = $null; $script:rid = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-004' }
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
        $s = (Rpc 'session.status').result
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}
function Connect([string]$id) {
    $null = Rpc 'session.connect' @{ profileId = $id }
    $s = WaitSession @('Connected', 'Disconnected', 'Failed') 45
    Check 'connect' ($s.state -eq 'Connected') "$($s.state)$(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" })"
    $s.state -eq 'Connected'
}
function Disconnect { $null = Rpc 'session.disconnect'; $null = WaitSession @('Disconnected') 20 }
function SetPolicy([string]$profileId, [string]$policyId) {
    $null = Ok 'profile.update' @{ id = $profileId; policyId = $policyId }
    $null = WaitSession @('Connected', 'Disconnected', 'Failed') 45 # a connected profile reconnects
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
    $h, $port = $target.Split(':')
    if ($port) { return (Test-NetConnection $h -Port ([int]$port) -WarningAction SilentlyContinue).TcpTestSucceeded }
    Test-Connection $h -Count 2 -Quiet
}
# IPv4 destinations of the packets from $src in a pktmon pcapng capture (Ethernet frames).
function Destinations([string]$pcap, [string]$src) {
    $b = [IO.File]::ReadAllBytes($pcap); $out = @{}; $i = 0
    while ($i + 12 -le $b.Length) {
        $type = [BitConverter]::ToUInt32($b, $i); $len = [BitConverter]::ToUInt32($b, $i + 4)
        if ($len -lt 12 -or $i + $len -gt $b.Length) { break }
        if ($type -eq 6) {
            $p = $i + 28; $cap = [BitConverter]::ToUInt32($b, $i + 20)
            if ($cap -ge 34 -and $b[$p + 12] -eq 0x08 -and $b[$p + 13] -eq 0x00) {
                $s = ($b[($p + 26)..($p + 29)]) -join '.'; $d = ($b[($p + 30)..($p + 33)]) -join '.'
                if ($s -eq $src) { $out[$d] = 1 + [int]$out[$d] }
            }
        }
        $i += $len
    }
    $out
}
function Capture([string]$ip, [scriptblock]$action) {
    $etl = Join-Path $work 'leak.etl'; $pcap = Join-Path $work 'leak.pcapng'
    Remove-Item $etl, $pcap -ErrorAction SilentlyContinue
    pktmon stop 2>&1 | Out-Null
    pktmon filter remove 2>&1 | Out-Null
    pktmon filter add L004 -i $ip | Out-Null
    $out = pktmon start --capture --pkt-size 128 -f $etl 2>&1
    if ($LASTEXITCODE) { throw "pktmon start failed: $out" }
    try { & $action } finally { pktmon stop 2>&1 | Out-Null; pktmon filter remove 2>&1 | Out-Null }
    pktmon etl2pcap $etl -o $pcap 2>&1 | Out-Null
    if (-not (Test-Path $pcap)) { throw 'pktmon wrote no capture' }
    Destinations $pcap $ip
}
function Browse {
    foreach ($u in 'https://www.example.com/', 'https://www.wikipedia.org/', 'https://1.0.0.1/cdn-cgi/trace') { $null = & curl.exe -s --max-time 8 -o NUL $u 2>&1 }
    foreach ($n in 'example.net', 'iana.org', 'mozilla.org') { try { $null = Resolve-DnsName $n -Type A -DnsOnly -QuickTimeout -ErrorAction Stop } catch {} }
    Start-Sleep 2
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "004 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$awg = $null; $origPolicy = $null; $origKs = $null; $made = @()
try {
    $own = Ip
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    $route = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    $phys = $route.InterfaceAlias; $gw = $route.NextHop
    $physIP = (Get-NetIPAddress -InterfaceIndex $route.ifIndex -AddressFamily IPv4).IPAddress | Select-Object -First 1
    Log "own address $own; physical NIC '$phys' $physIP, gateway $gw"

    # --- 0 upgrade
    $setup = Join-Path $bundle 'SplitwaySetup.exe'
    if (Test-Path $setup) {
        $copy = Join-Path $env:TEMP 'SplitwaySetup.exe' # msiexec refuses \\tsclient
        Copy-Item $setup $copy -Force
        $x = Start-Process $copy -ArgumentList '/passive', '/norestart', '/log', "`"$(Join-Path $work 'setup.log')`"" -Wait -PassThru
        Check 'setup (upgrade)' ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
    } else { Log 'no SplitwaySetup.exe in the bundle: testing the installed client' }
    Start-Service Splitway -ErrorAction SilentlyContinue
    Start-Sleep 3
    Open-Pipe
    $svcLog = Join-Path $data 'logs\vpnsvc.log'
    if (Test-Path $svcLog) {
        $conv = @(Select-String -Path $svcLog -Pattern 'converted policies to version 2')
        Log "conversion lines in the service log: $($conv.Count) $(($conv | ForEach-Object { $_.Line }) -join ' | ')"
    }
    $pols = @((Ok 'policy.list') | Where-Object { $_ })
    Check 'policies have the version-2 shape' (@($pols | Where-Object { -not $_.listId -or $_.mode -eq 'off' }).Count -eq 0) (($pols | ForEach-Object { "$($_.name)=$($_.mode)" }) -join ', ')

    $profiles = @((Ok 'profile.list') | Where-Object { $_ })
    $awg = $profiles | Where-Object { $_.protocol -eq 'amneziawg' } | Select-Object -First 1
    if (-not $awg) {
        $f = Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf' } | Select-Object -First 1
        if (-not $f) { throw 'no AmneziaWG profile and no .vpn/.conf in the lab folder' }
        $awg = (Ok 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }).profile
        Check 'imported profile has no policy (FR-004)' (-not $awg.policyId) "policyId '$($awg.policyId)'"
    }
    $origPolicy = [string]$awg.policyId; $origKs = [bool]$awg.killSwitch
    $dns = @($awg.settings.dns) | Where-Object { $_ -and $_ -notmatch ':' } | Select-Object -First 1
    $server = $awg.server.Split(':')[0]
    $serverIPs = @(if ($server -match '^\d+\.\d+\.\d+\.\d+$') { $server } else { (Resolve-DnsName $server -Type A -DnsOnly).IPAddress })
    Log "profile $($awg.name): server $($awg.server) ($($serverIPs -join ', ')), exit DNS $dns, address $(@($awg.settings.address) -join ', ')"
    $null = Ok 'profile.update' @{ id = $awg.id; policyId = ''; killSwitch = $true }

    # --- Q1 no policy, kill switch on
    Log '=== Q1 no policy, kill switch on'
    if (Connect $awg.id) {
        $ip = Ip
        Check 'Q1 traffic uses the VPN' ($ip -ne $own -and $ip -notlike 'FAILED*') $ip
        Check 'Q1 LAN gateway answers directly (SC-001)' ((Reach $gw) -and (RouteAlias $gw) -eq $phys) "route $(RouteAlias $gw)"
        $lanHost = Join-Path $lab 'lan-host.txt'
        if (Test-Path $lanHost) { $h = (Get-Content $lanHost -TotalCount 1).Trim(); Check "Q1 LAN host $h answers" (Reach $h) '' }
        if ($dns) {
            $answered = try { $null = Resolve-DnsName 'example.com' -Server $dns -Type A -DnsOnly -QuickTimeout -ErrorAction Stop; $true } catch { $false }
            Check 'Q1 exit DNS answers through the tunnel (FR-007)' ($answered -and (RouteAlias $dns) -ne $phys) "answered $answered, route $(RouteAlias $dns)"
        }
        $sub = @($awg.settings.address) | Where-Object { $_ -notmatch ':' } | Select-Object -First 1
        if ($sub) { Check "Q1 tunnel subnet $sub stays off the physical NIC" ((RouteAlias $sub.Split('/')[0]) -ne $phys) "route $(RouteAlias $sub.Split('/')[0])" }
    }

    # --- Q2 whitelist naming a private range
    Log '=== Q2 whitelist naming a private range'
    $rangeFile = Join-Path $lab 'vpn-private-range.txt'
    $range = if (Test-Path $rangeFile) { (Get-Content $rangeFile -TotalCount 1).Trim() } else { '10.250.0.0/16' }
    $wl = Ok 'policy.save' @{ name = '004 lab whitelist'; mode = 'whitelist' }; $made += $wl.id
    $null = Ok 'rules.list.save' @{ id = $wl.listId; name = $wl.name; rules = @(@{ kind = 'cidr'; value = $range; comment = '004 Q2' }) }
    SetPolicy $awg.id $wl.id
    $s = WaitSession @('Connected') 30
    if ($s.state -eq 'Connected') {
        $probe = $range.Split('/')[0] -replace '\.0$', '.1'
        Check "Q2 whitelisted $range goes to the VPN (FR-008)" ((RouteAlias $probe) -ne $phys) "route $(RouteAlias $probe)"
        Check 'Q2 LAN gateway still direct' ((Reach $gw) -and (RouteAlias $gw) -eq $phys) "route $(RouteAlias $gw)"
    } else { Check 'Q2 reconnect after the policy change' $false $s.state }

    # --- Q3 leak test
    $bl = Ok 'policy.save' @{ name = '004 lab blacklist'; mode = 'blacklist' }; $made += $bl.id
    $null = Ok 'rules.list.save' @{ id = $bl.listId; name = $bl.name; rules = @(@{ kind = 'ip'; value = '1.0.0.1'; comment = '004 Q3' }) }
    $null = Ok 'rules.list.save' @{ id = $wl.listId; name = $wl.name; rules = @(@{ kind = 'ip'; value = '1.0.0.1'; comment = '004 Q3' }) }
    foreach ($case in @(@{ name = 'no policy'; id = '' }, @{ name = 'blacklist'; id = $bl.id }, @{ name = 'whitelist'; id = $wl.id })) {
        Log "=== Q3 leak test: $($case.name)"
        SetPolicy $awg.id $case.id
        $s = WaitSession @('Connected') 30
        if ($s.state -ne 'Connected') { Check "Q3 $($case.name) connected" $false $s.state; continue }
        $dst = Capture $physIP { Browse }
        Log "destinations from ${physIP}: $(($dst.Keys | Sort-Object | ForEach-Object { "$_ x$($dst[$_])" }) -join ', ')"
        if ($case.name -eq 'whitelist') {
            Check 'Q3 whitelist: listed 1.0.0.1 never leaves directly' (-not $dst.ContainsKey('1.0.0.1')) ''
            continue
        }
        $allowed = @($serverIPs) + @(if ($case.name -eq 'blacklist') { '1.0.0.1' })
        $leaks = @($dst.Keys | Where-Object { $d = $_; -not ($allowed -contains $d) -and -not ($local | Where-Object { InPrefix $d $_ }) })
        Check "Q3 $($case.name): nothing direct beyond server, LAN$(if ($case.name -eq 'blacklist') { ', 1.0.0.1' }) (SC-002)" ($leaks.Count -eq 0) ($leaks -join ', ')
        if ($case.name -eq 'blacklist') { Check 'Q3 blacklist: 1.0.0.1 went directly' ($dst.ContainsKey('1.0.0.1')) '' }
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) {
        try {
            Disconnect
            if ($awg) { $null = Rpc 'profile.update' @{ id = $awg.id; policyId = $origPolicy; killSwitch = $origKs } }
            foreach ($id in $made) { $null = Rpc 'policy.delete' @{ id = $id } }
        } catch { Log "restore failed: $_" }
    }
    pktmon stop 2>&1 | Out-Null
    Log "service: $((Get-Service Splitway -ErrorAction SilentlyContinue).Status); address $(Ip)"
    $log = Join-Path $data 'logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1000 | Where-Object { $_ -notmatch 'openvpn management' } | Select-Object -Last 120) -join "`n")" } else { Log 'no service log' }
    Log "004 done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
