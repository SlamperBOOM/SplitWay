#Requires -RunAsAdministrator
# US11 validation (feature 003 T109, quickstart Q11), run INSIDE the lab VM from an elevated
# PowerShell on a client installed by SplitwaySetup.exe:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\subscription\run-subscription.ps1
# Reads the test subscription URL from <lab>\subscription-url.txt (supplied by the user, never
# in the repository; the URL is not written to the results).
#   1. subscription.add: title, traffic, expiry and one profile per supported link; links the
#      client cannot run are listed with their reason.
#   2. Every subscription profile connects with the kill switch and tunnels.
#   3. One profile gets another policy and its kill switch off; subscription.refresh keeps the
#      same profile ids and those local settings.
#   4. Refresh while connected: the session stays Connected (not torn down).
#   5. subscription.delete with its profiles: the profiles are gone.
# Writes <lab>\results\subscription-<time>.txt.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$res = Join-Path $lab ("results\subscription-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Ip {
    $out = & curl.exe -s --max-time 6 'https://1.1.1.1/cdn-cgi/trace' 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-subscription' }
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
function SubProfiles($subId) { @((Rpc 'profile.list').result | Where-Object { $_ -and $_.subscriptionId -eq $subId }) }
function Describe($s) {
    $u = $s.usage
    "'$($s.title)', every $($s.intervalHours) h, used $($u.upload + $u.download) of $($u.total) B, expire $($u.expire), $(@($s.profileIds).Count) profiles, $(@($s.rejected | Where-Object { $_ }).Count) rejected"
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US11 subscription run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$sub = $null; $office = $null
try {
    $urlFile = Join-Path $lab 'subscription-url.txt'
    if (-not (Test-Path $urlFile)) { throw "put the test subscription URL in $urlFile" }
    $url = (Get-Content $urlFile | Where-Object { $_.Trim() } | Select-Object -First 1).Trim()
    $own = Ip
    Log "baseline address: $own"
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    # A VPN on the host or router makes the VM's address a lab server's (lab run 2026-12-07: the
    # subscription host did not resolve through it). Addresses are compared, never logged.
    foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
        foreach ($m in [regex]::Matches([IO.File]::ReadAllText($f.FullName), '(?m)^\s*(?:Endpoint\s*=\s*([^:\s]+):\d+|remote\s+(\S+))')) {
            $h = if ($m.Groups[1].Success) { $m.Groups[1].Value } else { $m.Groups[2].Value }
            $ips = try { @([Net.Dns]::GetHostAddresses($h) | ForEach-Object { $_.ToString() }) } catch { @() }
            if ($ips -contains $own) { throw "the VM's public address equals a lab VPN server: switch off the VPN on the host or router, then run again" }
        }
    }
    if (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) { throw 'Splitway is not installed: install it with SplitwaySetup.exe first' }
    Start-Service splitway-svc
    Start-Sleep 2
    Open-Pipe

    # --- 1 add
    $r = Rpc 'subscription.add' @{ url = 'http://insecure.example.com/sub' }
    Check 'plain http URL refused' ($r.error.code -eq 'BAD_REQUEST') "$($r.error.code) $($r.error.message)"
    $t0 = Get-Date
    $r = Rpc 'subscription.add' @{ url = $url }
    if ($r.error) { throw "subscription.add: $($r.error.code) $($r.error.message)" }
    $sub = $r.result.subscription
    Check 'subscription added with profiles' (@($sub.profileIds).Count -gt 0) ("{0} in {1:N1} s" -f (Describe $sub), ((Get-Date) - $t0).TotalSeconds)
    foreach ($x in @($sub.rejected | Where-Object { $_ })) { Log "rejected: $($x.name): $($x.reason)" }
    $raw = (Rpc 'subscription.list').result | ConvertTo-Json -Compress -Depth 6
    Check 'subscription.list does not show the URL' (-not $raw.Contains($url) -and -not $raw.Contains('urlRef')) ''
    $ps = @(SubProfiles $sub.id) # a function returning one item unrolls it, and PS 5.1 gives a lone object no Count
    Log "profiles: $(($ps | ForEach-Object { "$($_.name) [$($_.protocol)] $($_.server)" }) -join '; ')"

    # --- 2 connect each
    foreach ($p in $ps) {
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 45
        $ip = if ($s.state -eq 'Connected') { Ip } else { '' }
        Check "$($p.name) [$($p.protocol)] connects and tunnels" ($s.state -eq 'Connected' -and $ip -ne $own -and $ip -notlike 'FAILED*') "$($s.state) $($s.lastError.code) $ip"
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 20
    }

    # --- 3 local settings survive a refresh
    $first = $ps[0]
    $pols = @((Rpc 'policy.list').result | Where-Object { $_ })
    $def = $pols | Where-Object { $_.id -eq $first.policyId }
    $r = Rpc 'policy.save' @{ name = 'US11 lab'; mode = 'off'; blacklistListId = $def.blacklistListId; whitelistListId = $def.whitelistListId; allowLocalNetwork = $true }
    if ($r.error) { throw "policy.save: $($r.error.code) $($r.error.message)" }
    $office = $r.result
    $null = Rpc 'profile.update' @{ id = $first.id; policyId = $office.id; killSwitch = $false }
    $before = ($ps | ForEach-Object { $_.id } | Sort-Object) -join ','
    $r = Rpc 'subscription.refresh' @{ id = $sub.id }
    Check 'subscription.refresh' (-not $r.error) "$($r.error.code) $($r.error.message) $(if (-not $r.error) { Describe $r.result.subscription })"
    if ($r.error) {
        # Same URL from curl (never logged): does the whole system fail to reach it right now?
        $code = & curl.exe -s -o NUL -w '%{http_code} in %{time_total} s' --max-time 15 $url 2>&1
        Log "after the failed refresh, curl to the subscription URL: $code (exit $LASTEXITCODE)"
    }
    $after = SubProfiles $sub.id
    Check 'refresh keeps the profile ids (FR-024)' ((($after | ForEach-Object { $_.id } | Sort-Object) -join ',') -eq $before) ''
    $f = $after | Where-Object { $_.id -eq $first.id }
    Check 'refresh keeps policy and kill switch' ($f.policyId -eq $office.id -and -not $f.killSwitch) "policy $($f.policyId) killSwitch $($f.killSwitch)"

    # --- 4 refresh while connected
    $null = Rpc 'session.connect' @{ profileId = $first.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    if ($s.state -eq 'Connected') {
        $startedAt = $s.startedAt
        $r = Rpc 'subscription.refresh' @{ id = $sub.id }
        Start-Sleep 3
        $s = (Rpc 'session.status').result
        Check 'refresh while connected does not tear the session down' (-not $r.error -and $s.state -eq 'Connected' -and $s.startedAt -eq $startedAt) "$($s.state) $($r.error.code)"
    } else { Check 'connect before the refresh' $false "$($s.state) $($s.lastError.code)" }
    $null = Rpc 'session.disconnect'
    $null = WaitSession @('Disconnected') 20

    # --- 5 delete with profiles
    $r = Rpc 'subscription.delete' @{ id = $sub.id; deleteProfiles = $true }
    # Other subscriptions the tester added in the GUI stay: only this one must be gone.
    $left = @(SubProfiles $sub.id).Count
    $still = @((Rpc 'subscription.list').result | Where-Object { $_ -and $_.id -eq $sub.id }).Count
    # Not $id: Where-Object runs its block in the script scope, and Rpc counts requests in $script:id.
    $now = @((Rpc 'profile.list').result | Where-Object { $_ } | ForEach-Object { $_.id })
    $gone = @($ps | Where-Object { $now -notcontains $_.id }).Count
    Check 'subscription.delete with its profiles' (-not $r.error -and $left -eq 0 -and $still -eq 0 -and $gone -eq $ps.Count) "$($r.error.code) $($r.error.message); profiles still linked $left, subscription listed $still, profiles deleted $gone of $($ps.Count)"
    $sub = $null
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe) {
        try {
            $null = Rpc 'session.disconnect'
            if ($sub) { $null = Rpc 'subscription.delete' @{ id = $sub.id; deleteProfiles = $true } }
            if ($office) { $null = Rpc 'policy.delete' @{ id = $office.id } }
        } catch { Log "cleanup failed: $_" }
    }
    Log "service: $((Get-Service splitway-svc -ErrorAction SilentlyContinue).Status); address $(Ip)"
    $log = Join-Path $env:ProgramData 'Splitway\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1500 | Select-Object -Last 150) -join "`n")" } else { Log 'no service log' }
    Log "US11 subscription done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
