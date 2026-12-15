# Private child of the 008 clean-install runner. The two lab profiles persist.
[CmdletBinding()]
param(
    [switch]$VM,
    [string]$LabRoot,
    [string]$ResultsDirectory,
    [ValidateSet('Prepare','Policies')][string]$Stage
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
if (!$VM -or !$Stage -or ![IO.Directory]::Exists($ResultsDirectory)) { exit 1 }
$report = [IO.Path]::Combine($ResultsDirectory, "profiles-$Stage.txt")
if ([IO.File]::Exists($report)) { exit 1 }
$curl = "$env:SystemRoot\System32\curl.exe"

function Write-Result([string]$Line) {
    [IO.File]::AppendAllText($report, $Line + [Environment]::NewLine, [Text.Encoding]::ASCII)
}
function Confirm-Check([string]$Label, [bool]$Ok) {
    if (!$Ok) { $script:step = $Label; throw 'ASSERT' }
    $script:passed++
    Write-Result "PASS $Label"
}
function Set-Missing([string]$Label) {
    $script:incomplete = $true
    Write-Result "INCOMPLETE $Label"
}
function Add-Failure([string]$Label) {
    $script:failed++
    # A lost redirected drive must not stop subsequent cleanup attempts.
    try { Write-Result "FAIL $Label" } catch {}
}

# Isolate requests so cleanup can still use the pipe after an interrupted read.
# Never log the envelope, source names, response messages, or exception text.
function Invoke-Service([string]$Method, $Params, [string]$ExpectedError) {
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::Asynchronous)
    try {
        $pipe.Connect(10000)
        $reader = [IO.StreamReader]::new($pipe)
        $writer = [IO.StreamWriter]::new($pipe)
        $writer.AutoFlush = $true
        $request = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method}
        if ($null -ne $Params) { $request.params = $Params }
        $watch = [Diagnostics.Stopwatch]::StartNew()
        $write = $writer.WriteLineAsync(($request | ConvertTo-Json -Compress -Depth 15))
        if (!$write.Wait(10000)) { throw 'WRITE' }
        while ($watch.ElapsedMilliseconds -lt 30000) {
            $read = $reader.ReadLineAsync()
            if (!$read.Wait([int][Math]::Max(1L, 30000L - $watch.ElapsedMilliseconds)) -or !$read.Result) { throw 'READ' }
            $reply = $read.Result | ConvertFrom-Json
            if ($reply.id -ne $request.id) { continue }
            if ($ExpectedError) { return ($reply.error.code -ceq $ExpectedError) }
            if ($reply.error) { throw 'SERVICE' }
            return $reply.result
        }
        throw 'TIMEOUT'
    } catch {
        Write-Result "IPC failed $Method"
        throw 'IPC'
    } finally { $pipe.Dispose() }
}

function Assert-Guest {
    $admin = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 15
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 15
    if (!$admin.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -or
        $PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or $machine.PartOfDomain -or
        $LabRoot -notmatch '^(\\\\|[A-Za-z]:\\)' -or ![IO.Directory]::Exists($LabRoot) -or ![IO.File]::Exists($curl)) { throw 'GUEST' }
    $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 15
    if ($svc.State -ne 'Running' -or !$svc.ProcessId) { throw 'SERVICE' }
    $exe = (Get-CimInstance Win32_Process -Filter "ProcessId=$($svc.ProcessId)" -OperationTimeoutSec 15).ExecutablePath
    if ($exe -ne "$env:ProgramFiles\Splitway\splitway-svc.exe") { throw 'IMAGE' }
    Confirm-Check 'Candidate 1.0.1 running' ((Invoke-Service 'hello' @{clientVersion='lab-008'}).serviceVersion -eq '1.0.1')
    Confirm-Check 'initial VPN disconnected' ((Invoke-Service 'session.status').state -eq 'Disconnected')
}

function Get-LabFiles {
    $files = @(Get-ChildItem -LiteralPath $LabRoot -File -Force | Where-Object { $_.Extension -in '.vpn','.ovpn' })
    $vpn = @($files | Where-Object { $_.Extension -eq '.vpn' })
    $ovpn = @($files | Where-Object { $_.Extension -eq '.ovpn' })
    Confirm-Check 'one vpn and one ovpn input' ($vpn.Count -eq 1 -and $ovpn.Count -eq 1)
    foreach ($file in $files) {
        if ($file.Length -le 0 -or $file.Length -gt 1MB -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'INPUT' }
    }
    return @($vpn[0],$ovpn[0])
}
function Read-LabContent($File) {
    return [IO.File]::ReadAllText($File.FullName, [Text.UTF8Encoding]::new($false,$true))
}
function Import-LabPair {
    foreach ($file in (Get-LabFiles)) {
        $protocol = if ($file.Extension -eq '.vpn') { 'amneziawg' } else { 'openvpn' }
        if ($protocol -in $original.protocol) { Write-Result "REUSE $protocol existing profile"; continue }
        $script:step = "$protocol import"
        $content = Read-LabContent $file
        if (($protocol -eq 'amneziawg' -and !$content.TrimStart().StartsWith('vpn://')) -or
            ($protocol -eq 'openvpn' -and $content -notmatch '(?im)^\s*remote\s+\S+')) { throw 'FORMAT' }
        $saved = (Invoke-Service 'profile.import' @{content=$content; sourceName=$file.Name}).profile
        $content = $null
        if ($saved.id) { $script:imported += $saved.id }
        Confirm-Check "$protocol imported without policy" ($saved.id -and $saved.protocol -eq $protocol -and !$saved.policyId)
    }
}

function Get-LabPair {
    $all = @(Invoke-Service 'profile.list')
    $a = @($all | Where-Object { $_.protocol -eq 'amneziawg' })
    $o = @($all | Where-Object { $_.protocol -eq 'openvpn' })
    if ($all.Count -ne 2 -or $a.Count -ne 1 -or $o.Count -ne 1 -or !$a[0].settings.obfuscated -or
        $a[0].id -eq $o[0].id) { throw 'PAIR' }
    foreach ($p in $all) {
        if (!$p.id -or $p.policyId -or $p.failoverProfileId -or $p.subscriptionId) { throw 'PROFILE_STATE' }
        if ($p.id -notin $imported -and $p.id -notin $original.id) { throw 'PROFILE_CHANGED' }
    }
    return @{amneziawg=$a[0]; openvpn=$o[0]}
}

function Connect-Lab($Record, [string]$Label) {
    $script:step = "$Label connect"
    if ((Invoke-Service 'session.status').state -ne 'Disconnected') { throw 'BUSY' }
    $script:sessionOwner = $Record.id
    $null = Invoke-Service 'session.connect' @{profileId=$Record.id}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $status = Invoke-Service 'session.status'
        if ($status.state -in 'Connected','Failed','Disconnected') { break }
        Start-Sleep -Milliseconds 300
    } while ($timer.Elapsed.TotalSeconds -lt 65)
    if ($status.state -ne 'Connected' -and $status.state -in 'Failed','Disconnected','Connecting','Reconnecting','Disconnecting') {
        Write-Result "Last session state $($status.state)"
    }
    Confirm-Check "$Label connected" ($status.state -eq 'Connected' -and $status.profileId -eq $Record.id)
}

function Disconnect-Lab {
    if (!$sessionOwner) { return }
    $status = Invoke-Service 'session.status'
    if ($status.profileId -and $status.profileId -ne $sessionOwner) { throw 'OTHER_SESSION' }
    if ($status.state -ne 'Disconnected') {
        $null = Invoke-Service 'session.disconnect'
        if ((Invoke-Service 'session.status').state -ne 'Disconnected') { throw 'DISCONNECT' }
    }
    $script:sessionOwner = ''
}

function Get-Egress([string]$Target, [string]$Executable = $curl) {
    $response = & $Executable -q -fs --noproxy '*' -4 --max-time 8 "https://$Target/cdn-cgi/trace"
    $code = $LASTEXITCODE
    if ($code -ne 0) { return }
    $lines = @($response | Where-Object { $_ -match '^ip=(\d{1,3}\.){3}\d{1,3}$' })
    $address = $null
    if ($lines.Count -eq 1 -and [Net.IPAddress]::TryParse($lines[0].Substring(3), [ref]$address)) { return $address.ToString() }
}

function Test-LabProfiles {
    $script:step = 'direct control'
    $direct = Get-Egress '1.1.1.1'
    if (!$direct) {
        Write-Result 'First direct control empty, retrying once'
        $direct = Get-Egress '1.1.1.1'
    }
    if (!$direct) { Set-Missing 'direct IPv4 control absent'; return }
    Confirm-Check 'direct IPv4 control' $true
    foreach ($protocol in 'amneziawg','openvpn') {
        $record = $pair[$protocol]
        if ($record.settings.peer.endpoint.host -eq $direct -or $direct -in @($record.settings.remotes.host)) {
            $script:step = 'VPN endpoint equals direct address'
            throw 'HOST_VPN'
        }
        Connect-Lab $record $protocol
        $script:step = "$protocol tunnel egress"
        $egress = Get-Egress '1.1.1.1'
        if (!$egress) { Set-Missing "$protocol tunnel response absent" }
        else { Confirm-Check "$protocol IPv4 egress differs from direct" ($egress -ne $direct) }
        $status = Invoke-Service 'session.status'
        Confirm-Check "$protocol connected through probe" ($status.state -eq 'Connected' -and $status.profileId -eq $record.id)
        $script:step = "$protocol disconnect"
        Disconnect-Lab
        Confirm-Check "$protocol disconnected" $true
        $restored = Get-Egress '1.1.1.1'
        if (!$restored) { Set-Missing "$protocol direct response absent after disconnect"; return }
        Confirm-Check "$protocol direct egress restored" ($restored -eq $direct)
    }
}

function New-LabPolicy([string]$Mode, $Document) {
    $script:step = 'create temporary policy'
    if ($Document) { $policy = Invoke-Service 'policy.import' @{document=$Document} }
    else { $policy = Invoke-Service 'policy.save' @{mode=$Mode; name="008 lab $Mode $suffix"} }
    if (!$policy.id -or $policy.id -in $initialPolicies -or $policy.id -in $temporaryPolicies) { throw 'POLICY_ID' }
    $script:temporaryPolicies += $policy.id
    Confirm-Check "new $Mode policy with list" ($policy.mode -eq $Mode -and $policy.listId)
    return $policy
}

function Test-PolicyExchange($Policy) {
    $script:step = 'policy export'
    $share = Invoke-Service 'policy.export' @{id=$Policy.id}
    $doc = $share.document
    Confirm-Check 'portable policy omits the app' ($share.omittedApps -eq 1 -and $doc.format -eq 'splitway-policy' -and
        $doc.version -eq 1 -and $doc.mode -eq $Policy.mode -and $doc.name -ceq $Policy.name -and
        $doc.rules.Count -eq 4 -and 'app' -notin $doc.rules.kind)
    $copy = New-LabPolicy $Policy.mode $doc
    $script:step = 'policy round trip'
    $saved = Invoke-Service 'rules.list.get' @{id=$copy.listId}
    Confirm-Check 'independent policy retains portable rules in order' ($copy.listId -ne $Policy.listId -and
        $copy.name -ceq $Policy.name -and (ConvertTo-Json -InputObject $saved.rules -Compress -Depth 6) -ceq
        (ConvertTo-Json -InputObject $doc.rules -Compress -Depth 6))
    $script:step = 'attached preset'
    $preset = Invoke-Service 'rules.presets.list' | Where-Object { $_.ruleCount -gt 0 } | Sort-Object ruleCount | Select-Object -First 1
    if (!$preset.id) { throw 'CATALOG' }
    # Work on an empty, unassigned list. No preset destinations need a lookup.
    $empty = Invoke-Service 'rules.list.save' @{id=$saved.id; version=[string]$saved.version; rules=@()}
    $selection = @{listId=$empty.id; presetId=$preset.id}
    $first = Invoke-Service 'rules.presets.apply' $selection
    $tagged = @($first.list.rules | Where-Object { $_.source -eq $preset.id })
    Confirm-Check 'bundled preset applied with provenance' ($first.added -eq $preset.ruleCount -and $tagged.Count -eq $preset.ruleCount)
    $preview = Invoke-Service 'rules.presets.preview' $selection
    Confirm-Check 'preset preview unchanged' ($preview.revision -and !$preview.changed -and $preview.version -eq $preset.version)
    $selection.revision = $preview.revision
    $again = Invoke-Service 'rules.presets.apply' $selection
    Confirm-Check 'preset reapplication is idempotent' ($again.added -eq 0 -and $again.removed -eq 0 -and
        $again.list.rules.Count -eq $first.list.rules.Count)
    $unchanged = Get-LabPair
    Confirm-Check 'policy import left profiles unassigned' ($unchanged.amneziawg.id -eq $pair.amneziawg.id)
}

function Test-Explanation([string]$Kind, [string]$Value, [string]$Winner, [string]$Action) {
    $script:step = "$mode explain $Kind"
    $decision = Invoke-Service 'rules.explain' @{profileId=$awg.id; target=@{kind=$Kind; value=$Value}}
    Confirm-Check "$mode explain $Kind $Winner $Action" ($decision.action -eq $Action -and [string]$decision.matchedRule.kind -eq $Winner)
}

function Test-Egress([string]$Label, [string]$Target, [string]$Executable, [bool]$ExpectDirect) {
    $script:step = "$mode $Label IPv4 egress"
    if (!$controls[$Target]) { Set-Missing "$step direct control"; return }
    $answer = Get-Egress $Target $Executable
    if (!$answer) { Set-Missing "$step response"; return }
    $route = if ($ExpectDirect) { 'direct' } else { 'tunnel' }
    Confirm-Check "$step $route" (($answer -eq $controls[$Target]) -eq $ExpectDirect)
}

function New-AppProbe([string]$Suffix) {
    if (!$PSScriptRoot.StartsWith("$env:ProgramFiles\", [StringComparison]::OrdinalIgnoreCase)) { throw 'LOCAL_COPY' }
    $dir = [IO.Path]::Combine($PSScriptRoot, "app-$suffix")
    if ([IO.Directory]::Exists($dir)) { throw 'APP_DIR' }
    $script:appDir = [IO.Directory]::CreateDirectory($dir).FullName
    $app = [IO.Path]::Combine($appDir, 'labcurl.exe')
    [IO.File]::Copy($curl, $app)
    return $app
}
function Remove-AppProbe {
    [IO.File]::Delete([IO.Path]::Combine($appDir, 'labcurl.exe'))
    [IO.Directory]::Delete($appDir)
}

function Test-LabPolicies {
    $awg = $pair.amneziawg
    $suffix = [guid]::NewGuid().ToString('N').Substring(0,8)
    $script:step = 'app probe setup'
    $app = New-AppProbe $suffix
    $script:step = 'policy IPv4 baseline'
    $reserved = @($awg.settings.dns) + @($awg.settings.peer.endpoint.host)
    $controls = @{}
    $probes = @()
    foreach ($target in '1.0.0.1','1.1.1.1','1.0.0.2','1.1.1.2','1.0.0.3','1.1.1.3') {
        if ($target -in $reserved) { continue }
        $controls[$target] = Get-Egress $target
        if ($controls[$target]) { $probes += $target }
        if ($probes.Count -eq 2) { break }
    }
    $domain = 'www.cloudflare.com'
    $controls[$domain] = Get-Egress $domain
    if ($probes.Count -lt 2) { Set-Missing 'two independent direct IPv4 controls' }
    # Keep the IPC checks independent of a missing network control.
    $control = if ($probes.Count) { $probes[0] } else { '1.0.0.1' }
    $listed = if ($probes.Count -gt 1) { $probes[1] } else { '198.51.100.17' }
    if ($controls[$control]) {
        $appDirect = Get-Egress $control $app
        if (!$appDirect) { Set-Missing 'direct app control' }
        else { Confirm-Check 'same direct address for both applications' ($appDirect -eq $controls[$control]) }
    }
    foreach ($mode in 'blacklist','whitelist') {
        $policy = New-LabPolicy $mode
        $script:step = "$mode rule import"
        # Exercise an exact address and a CIDR on the wire without pulling in
        # any other address, including an exit resolver or the VPN endpoint.
        if ($mode -eq 'blacklist') {
            $ip = $listed; $prefix = '192.0.2.0/24'; $member = '192.0.2.23'; $probeKind = 'IP'
        } else {
            $ip = '192.0.2.17'; $prefix = "$listed/32"; $member = $listed; $probeKind = 'CIDR'
        }
        $lines = @('WWW.Cloudflare.com, *.ipify.org # lab', 'www.cloudflare.com', $ip,
            $prefix, "app:$app", 'bad rule text')
        $result = Invoke-Service 'rules.import' @{listId=$policy.listId; mode='replace'; content=($lines -join [Environment]::NewLine); version=''}
        Confirm-Check "$mode imported five rules, skipped duplicate and rejected invalid line" ($result.added -eq 5 -and
            $result.skipped -eq 1 -and $result.errors.Count -eq 1 -and $result.errors[0].line -eq 6)
        $export = (Invoke-Service 'rules.export' @{listId=$policy.listId}).content
        $saved = Invoke-Service 'rules.list.get' @{id=$policy.listId}
        Confirm-Check "$mode normalized text export" ($saved.rules.Count -eq 5 -and $saved.version -and
            $export.Contains('www.cloudflare.com # lab') -and $export.Contains("app:$app"))
        $stale = Invoke-Service 'rules.list.save' @{id=$policy.listId; version=''; rules=@()} 'RULE_LIST_CHANGED'
        Confirm-Check "$mode stale list rejected" ($stale -and (Invoke-Service 'rules.list.get' @{id=$policy.listId}).version -eq $saved.version)
        if ($mode -eq 'blacklist') { Test-PolicyExchange $policy }
        $script:step = "$mode assign policy"
        $script:assigned = $true
        $updated = (Invoke-Service 'profile.update' @{id=$awg.id; policyId=$policy.id}).profile
        Confirm-Check "$mode assigned" ($updated.policyId -eq $policy.id -and $updated.id -eq $awg.id)
        $bypass = $mode -eq 'blacklist'
        $hit = if ($bypass) { 'bypass' } else { 'tunnel' }
        $miss = if ($bypass) { 'tunnel' } else { 'bypass' }
        Test-Explanation 'domain' 'https://WWW.Cloudflare.com/cdn-cgi/trace' 'domain' $hit
        Test-Explanation 'domain' 'api.ipify.org' 'domainWildcard' $hit
        Test-Explanation 'ip' $ip 'ip' $hit
        Test-Explanation 'ip' $member 'cidr' $hit
        Test-Explanation 'ip' $control '' $miss
        Test-Explanation 'app' $app 'app' $hit
        Test-Explanation 'app' "$appDir\sub\helper.exe" 'app' $hit
        Test-Explanation 'app' $curl '' $miss
        if (!$probes.Count) { continue }
        Connect-Lab $awg $mode
        Test-Egress 'unlisted target' $control $curl (!$bypass)
        Test-Egress 'listed app on same target' $control $app $bypass
        Test-Egress 'listed domain' $domain $curl $bypass
        Test-Egress "listed $probeKind" $listed $curl $bypass
        $script:step = "$mode session stability"
        $state = Invoke-Service 'session.status'
        Confirm-Check "$mode still connected to test profile" ($state.state -eq 'Connected' -and $state.profileId -eq $awg.id)
        $script:step = "$mode disconnect"
        Disconnect-Lab
        $restored = Get-Egress $control
        if (!$restored) { Set-Missing "$mode direct response absent after disconnect"; return }
        Confirm-Check "$mode direct egress restored" ($restored -eq $controls[$control])
    }
}

function Invoke-ProfileChecks {
    $script:passed = $script:failed = 0
    $script:incomplete = $false
    $script:step = 'guest prerequisites'
    $script:sessionOwner = ''
    $script:temporaryPolicies = @()
    $script:imported = @()
    $script:assigned = $false
    $script:appDir = $null
    $pairReady = $false
    try {
        Assert-Guest
        Write-Result "008 $Stage IPv4 only, no plain WireGuard"
        $script:step = 'profile and policy inventory'
        $initialPolicies = @(Invoke-Service 'policy.list' | ForEach-Object { $_.id } | Sort-Object)
        $original = @(Invoke-Service 'profile.list')
        foreach ($p in $original) {
            if (!$p.id -or $p.policyId -or $p.subscriptionId -or $p.failoverProfileId -or
                $p.protocol -notin 'amneziawg','openvpn' -or
                ($p.protocol -eq 'amneziawg' -and !$p.settings.obfuscated)) { throw 'EXISTING_PROFILE' }
        }
        if ($original.Count -gt 2 -or ($original.Count -eq 2 -and $original[0].protocol -eq $original[1].protocol)) { throw 'EXTRA_PROFILE' }
        if ($Stage -eq 'Prepare' -and $original.Count -lt 2) { Import-LabPair }
        elseif ($Stage -eq 'Prepare') { Write-Result 'REUSE both existing profiles, fresh import not measured' }
        $script:step = 'verify saved profile pair'
        $pair = Get-LabPair
        $pairReady = $true
        Confirm-Check 'saved AmneziaWG and OpenVPN without policy or failover' $true
        if ($Stage -eq 'Prepare') { Test-LabProfiles } else { Test-LabPolicies }
    } catch {
        Add-Failure $step
    } finally {
        try { Disconnect-Lab } catch { Add-Failure 'cleanup disconnect test VPN' }
        if ($assigned) {
            try {
                $current = @(Invoke-Service 'profile.list' | Where-Object { $_.id -eq $pair.amneziawg.id })
                if ($current.Count -ne 1) { throw 'MISSING_PROFILE' }
                if ($current[0].policyId -in $temporaryPolicies) {
                    $null = Invoke-Service 'profile.update' @{id=$pair.amneziawg.id; policyId=[string]$pair.amneziawg.policyId}
                }
            } catch { Add-Failure 'cleanup restore policy assignment' }
        }
        foreach ($policyId in $temporaryPolicies) {
            try { $null = Invoke-Service 'policy.delete' @{id=$policyId} }
            catch { Add-Failure 'cleanup delete temporary policy' }
        }
        if ($appDir) {
            try { Remove-AppProbe } catch { Add-Failure 'cleanup app probe' }
        }
        if (!$pairReady) {
            foreach ($newId in $imported) {
                try { $null = Invoke-Service 'profile.delete' @{id=$newId} }
                catch { Add-Failure 'cleanup partial import' }
            }
        } else {
            try {
                if ((Invoke-Service 'session.status').state -ne 'Disconnected') { throw 'ACTIVE' }
                $after = Get-LabPair
                foreach ($protocol in 'amneziawg','openvpn') {
                    if ($after[$protocol].id -ne $pair[$protocol].id -or $after[$protocol].killSwitch -ne $pair[$protocol].killSwitch) { throw 'CHANGED' }
                }
                $remaining = @(Invoke-Service 'policy.list' | ForEach-Object { $_.id } | Sort-Object)
                if (($remaining -join ',') -ne ($initialPolicies -join ',')) { throw 'LEFTOVERS' }
                Confirm-Check 'VPN off, both profiles retained, assignments and kill switches restored, no extra policies' $true
            } catch { Add-Failure 'verify final session, profiles and policies' }
        }
    }
    if (!$passed -and !$failed) { Set-Missing 'no checks' }
    Write-Result "008 $Stage PASS=$passed FAIL=$failed INCOMPLETE=$incomplete"
    if ($failed) { return 1 }
    if ($incomplete) { return 2 }
    return 0
}
exit (Invoke-ProfileChecks)
