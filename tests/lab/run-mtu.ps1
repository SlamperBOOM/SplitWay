#Requires -RunAsAdministrator
# US7 validation (feature 003 T072, quickstart Q7, SC-005): the AmneziaWG tunnel MTU follows a
# small link. Run INSIDE the lab VM from an elevated PowerShell with any VPN on the host or router
# switched off, on a client installed by CustomVPNClientSetup.exe:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us7-13\run-mtu.ps1
#   1. Writes a copy of the lab AmneziaWG config without its MTU line to <lab>\tmp\ (decoded from
#      the Amnezia vpn:// export when there is no .conf; the copy never leaves the lab folder) and
#      imports it as profile "MTU test" with the kill switch on.
#   2. Sets the physical NIC's IPv4 MTU to 1492 (netsh), connects, and checks the service log
#      names the link MTU 1492 and tunnel MTU 1420 and the tunnel adapter has that NlMtu.
#   3. Downloads 50 MB from speed.cloudflare.com 5 times through the tunnel (SC-005: 5 of 5) and
#      checks TLS handshakes to large sites.
#   4. With the kill switch on, `ipconfig /renew` on the NIC still works (003 US7: the DHCP
#      permits match svchost.exe only).
# The NIC MTU is restored and the test profile deleted in finally.
# Writes <lab>\results\mtu-<time>.txt. No addresses or keys are written to it.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$data = Join-Path $env:ProgramData 'CustomVPNClient'
$res = Join-Path $lab ("results\mtu-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$linkMtu = 1492

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Ip {
    $hit = (& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}

# The WireGuard config inside an Amnezia vpn:// export: base64url of Qt qCompress (4-byte size,
# then zlib) of JSON; the default container's awg.last_config is JSON with the config text.
function AmneziaConfig([string]$link) {
    $b64 = $link.Trim() -replace '^vpn://', '' -replace '-', '+' -replace '_', '/' -replace '=+$', ''
    $b64 += '=' * ((4 - $b64.Length % 4) % 4)
    $raw = [Convert]::FromBase64String($b64)
    # ::new, not New-Object: New-Object parsed the arguments as ($raw, 6, $raw.Length) - 6.
    $ms = [IO.MemoryStream]::new($raw, 6, $raw.Length - 6) # 4-byte size, 2-byte zlib header
    $ds = New-Object IO.Compression.DeflateStream($ms, [IO.Compression.CompressionMode]::Decompress)
    $json = (New-Object IO.StreamReader($ds, [Text.Encoding]::UTF8)).ReadToEnd()
    $exp = $json | ConvertFrom-Json
    $c = @($exp.containers | Where-Object { $_.container -eq $exp.defaultContainer }) + @($exp.containers) | Where-Object { $_.awg } | Select-Object -First 1
    if (-not $c) { throw 'the vpn:// export has no AmneziaWG container' }
    $conf = ($c.awg.last_config | ConvertFrom-Json).config
    if (-not $exp.dns2) { $conf = $conf.Replace(', $SECONDARY_DNS', '') }
    $conf.Replace('$PRIMARY_DNS', "$($exp.dns1)").Replace('$SECONDARY_DNS', "$($exp.dns2)")
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:rpcId = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-mtu' }
}
function Rpc([string]$method, $params) {
    $script:rpcId++
    $req = [ordered]@{ v = 1; id = "r$script:rpcId"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(45000)) { throw "no answer from the service to $method within 45 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event) { continue }
        if ($m.id -eq "r$script:rpcId") { return $m }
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

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US7 MTU run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$nic = $null; $oldMtu = $null; $test = $null
try {
    if (-not (Get-Service CustomVPNClient -ErrorAction SilentlyContinue)) { throw 'CustomVPNClient is not installed: run run-installer.ps1 -InstallOnly first' }
    $own = Ip
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    $ours = @('CustomVPNClient-Rules', 'CustomVPNClient-AmneziaWG', 'CustomVPNClient-OpenVPN')
    $nic = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1).InterfaceAlias
    $oldMtu = (Get-NetIPInterface -InterfaceAlias $nic -AddressFamily IPv4).NlMtu
    Log "physical NIC '$nic', IPv4 MTU $oldMtu"

    # --- 1: a copy of the lab AmneziaWG config without an MTU line
    $conf = $null
    $src = Get-ChildItem $lab -File -Filter '*.conf' | Select-Object -First 1
    if ($src) { $conf = [IO.File]::ReadAllText($src.FullName) }
    else {
        $src = Get-ChildItem $lab -File -Filter '*.vpn' | Select-Object -First 1
        if (-not $src) { throw 'need an AmneziaWG .conf or Amnezia .vpn export in the lab folder' }
        $conf = AmneziaConfig ([IO.File]::ReadAllText($src.FullName))
    }
    $hadMtu = $conf -match '(?im)^\s*MTU\s*='
    $conf = ($conf -split "`r?`n" | Where-Object { $_ -notmatch '^\s*MTU\s*=' }) -join "`n"
    $tmp = Join-Path $lab 'tmp'
    New-Item -ItemType Directory -Force $tmp | Out-Null
    $copy = Join-Path $tmp 'awg-no-mtu.conf'
    [IO.File]::WriteAllText($copy, $conf)
    Log "config from $($src.Name): MTU line removed $hadMtu; copy in $copy"
    Start-Service CustomVPNClient
    Open-Pipe
    $r = Rpc 'profile.import' @{ content = $conf; sourceName = 'MTU test.conf' }
    if ($r.error) { throw "import: $($r.error.code) $($r.error.message)" }
    $test = $r.result.profile
    $null = Rpc 'profile.update' @{ id = $test.id; killSwitch = $true }

    # --- 2: small link, connect
    $null = & netsh.exe interface ipv4 set subinterface "$nic" mtu=$linkMtu store=active
    Check "NIC MTU set to $linkMtu" ((Get-NetIPInterface -InterfaceAlias $nic -AddressFamily IPv4).NlMtu -eq $linkMtu) "netsh exit $LASTEXITCODE"
    $t0 = Get-Date
    $null = Rpc 'session.connect' @{ profileId = $test.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    Check 'connect over the 1492 link' ($s.state -eq 'Connected') ("{0} in {1:N1} s {2}" -f $s.state, ((Get-Date) - $t0).TotalSeconds, $s.lastError.code)
    if ($s.state -ne 'Connected') { throw 'not connected' }
    $line = Get-Content (Join-Path $data 'logs\vpnsvc.log') -Tail 300 | Where-Object { $_ -match 'amneziawg mtu from the link' } | Select-Object -Last 1
    Check 'service log: tunnel MTU from the link' ($line -match '"linkMtu":1492' -and $line -match '"mtu":1420') "$line"
    $tun = (Get-NetIPInterface -InterfaceAlias CustomVPNClient-AmneziaWG -AddressFamily IPv4 -ErrorAction SilentlyContinue).NlMtu
    Check 'tunnel adapter NlMtu 1420' ($tun -eq 1420) "$tun"
    $vpn = Ip
    Check 'tunneled traffic uses the VPN' ($vpn -ne $own -and $vpn -notlike 'FAILED*') $(if ($vpn -eq $own) { 'own address' } else { 'VPN address' })

    # --- 3: 50 MB five times, TLS handshakes
    $ok = 0
    foreach ($i in 1..5) {
        $out = & curl.exe -s -o NUL --max-time 120 -w '%{size_download} %{speed_download}' "https://speed.cloudflare.com/__down?bytes=$(50MB)" 2>&1
        $parts = "$out".Trim() -split ' '
        $good = $LASTEXITCODE -eq 0 -and [long]$parts[0] -eq 50MB
        if ($good) { $ok++ }
        Log ("download {0}: exit {1}, {2} bytes, {3:N1} Mbit/s" -f $i, $LASTEXITCODE, $parts[0], ([double]::Parse($parts[1], [Globalization.CultureInfo]::InvariantCulture) * 8 / 1e6))
    }
    Check '50 MB downloads without a stall (SC-005)' ($ok -eq 5) "$ok of 5"
    foreach ($u in 'https://www.microsoft.com/', 'https://www.youtube.com/', 'https://github.com/') {
        $code = & curl.exe -s -o NUL --max-time 20 -w '%{http_code}' $u 2>&1
        Check "TLS handshake and page from $u" ($LASTEXITCODE -eq 0 -and "$code" -match '^[23]') "exit $LASTEXITCODE http $code"
    }

    # --- 4: DHCP renew under the kill switch
    $out = & ipconfig.exe /renew "$nic" 2>&1
    $ipNow = (Get-NetIPAddress -InterfaceAlias $nic -AddressFamily IPv4 -ErrorAction SilentlyContinue | Select-Object -First 1).IPAddress
    Check 'kill switch on: ipconfig /renew on the NIC' ($LASTEXITCODE -eq 0 -and $ipNow) "exit $LASTEXITCODE; $(($out | Where-Object { $_ -match '\S' } | Select-Object -Last 1))"
    Check 'still Connected after the renew' ((Rpc 'session.status').result.state -eq 'Connected') ''
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) {
        try {
            $null = Rpc 'session.disconnect'
            $null = WaitSession @('Disconnected') 30
            if ($test) { $null = Rpc 'profile.delete' @{ id = $test.id } }
        } catch { Log "cleanup failed: $_" }
    }
    if ($nic -and $oldMtu) {
        $null = & netsh.exe interface ipv4 set subinterface "$nic" mtu=$oldMtu store=active
        Log "NIC MTU restored to $((Get-NetIPInterface -InterfaceAlias $nic -AddressFamily IPv4).NlMtu)"
    }
    $log = Join-Path $data 'logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 80) -join "`n")" }
    Log "US7 MTU done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
