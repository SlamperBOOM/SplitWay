# Windows PowerShell 5.1. Host and CI fixtures only: no user clipboard,
# service, network, installation or packet capture.
[CmdletBinding()]
param([string]$StagedDirectory)
$ErrorActionPreference = 'Stop'

function Check026([bool]$Pass,[string]$Case) {
    if (!$Pass) { throw "026 failed: $Case" }
    $stats.passed++
}
function Reject026([scriptblock]$Block,[string]$Reason) {
    try { & $Block } catch {
        if ($_.Exception.Message -like $Reason) { $stats.passed++; return }
        throw
    }
    throw "Expected rejection: $Reason"
}
function Get-Ast026([string]$File) {
    $tokens = $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseInput([IO.File]::ReadAllText($File), [ref]$tokens, [ref]$errors)
    if ($errors.Count) { throw "Syntax error in $File at line $($errors[0].Extent.StartLineNumber)" }
    return $ast
}

$stats = @{passed=0}
$repo = [IO.Path]::GetFullPath("$PSScriptRoot\..\..")
$files = @('run-026','clipboard-026','packets-026','network-026','state-016')
$sourceFiles = @($files | ForEach-Object { "$PSScriptRoot\$_.ps1" }) +
    @("$PSScriptRoot\prepare-026.ps1")
foreach ($file in $sourceFiles) {
    $ast = Get-Ast026 $file
    # Import definitions only. Never invoke a script entry point from fixtures.
    foreach ($node in $ast.EndBlock.Statements) {
        if ($node -is [Management.Automation.Language.FunctionDefinitionAst]) {
            . ([scriptblock]::Create($node.Extent.Text))
        }
    }
}

$ci = [IO.File]::ReadAllText("$repo\.github\workflows\ci.yml")
$workflow = [IO.File]::ReadAllText("$repo\.github\workflows\installer.yml")
foreach ($yaml in $ci,$workflow) {
    $uses = @($yaml -split '\r?\n' | Where-Object { $_ -match '^\s*(-\s*)?uses:' })
    Check026 ($uses.Count -gt 0) 'workflow actions'
    foreach ($line in $uses) {
        Check026 ($line -cmatch 'uses:\s+actions/[\w-]+@[0-9a-f]{40}\s+# v[0-9.]+\s*$') 'full action commit'
    }
}
Check026 ($ci -notmatch 'secrets\.|environment: release') 'PR requires no signing secrets'
# Only the tag job signs update manifests. Both Windows downloads must
# match the versioned installer uploaded by build.
$jobs = $workflow -split '(?m)^  release:\s*$'
Check026 ($jobs.Count -eq 2 -and $jobs[0] -notmatch 'secrets\.|environment: release') 'untagged build'
$release = $jobs[1]
Check026 ($release.Contains("inputs.tag != ''") -and $release.Contains('environment: release') -and
    $release.Contains('needs: [checks, build, linux]')) 'protected tag job'
Check026 ($jobs[0].Contains('steps.bundle.outputs.sha256') -and $jobs[0].Contains('steps.bundle.outputs.size') -and
    $release.Contains('needs.build.outputs.sha256') -and $release.Contains('needs.build.outputs.size')) 'Windows build metadata'
Check026 ($jobs[0].Contains('name: installers-Windows-') -and $release.Contains('name: installers-Windows-') -and
    $release.Contains('exe="dist/SplitwaySetup-$VERSION.exe"')) 'versioned download'
Check026 ($release.Contains('secrets.SPLITWAY_UPDATE_SEED') -and $release.Contains('dist/update.json.sig') -and
    $release.Contains('dist/update-linux-amd64.json.sig')) 'signed update manifests for both platforms'
$download = $release.IndexOf('sha256sum --check -')
$copy = $release.IndexOf('cp "$exe" dist/SplitwaySetup.exe')
$manifest = $release.IndexOf('-target windows-amd64')
$verify = $release.IndexOf('.size == $bytes and .sha256 == $digest')
Check026 ($download -gt 0 -and $download -lt $copy -and $copy -lt $manifest) 'check before copying and signing the manifest'
Check026 ($manifest -lt $release.LastIndexOf('sha256sum --check -') -and
    $manifest -lt $verify -and $verify -lt $release.IndexOf('gh release create')) 'check signed metadata before creating a draft'

$root = '\\tsclient\D\Lab'
$launch = "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$root\run\026\run-026.ps1' -VM -UseInstalled -LabRoot '$root'"
Check026 (Test-LaunchText026 $launch $root) 'allow exact launch line'
Check026 (!(Test-LaunchText026 ($launch + ' extra') $root)) 'reject unrelated contents'
Check026 (!(Test-LaunchText026 'do not modify this clipboard' $root)) 'preserve other text'
Assert-Paths026 $root "$root\run\026"
foreach ($path in 'Lab','D:\Lab','\\other\D\Lab',"$root\..\Lab") {
    Reject026 { Assert-Paths026 $path "$path\run\026" } 'LAB_UNC_REQUIRED'
}
Reject026 { Assert-Paths026 $root "$root\run\009" } 'LAB_UNC_REQUIRED'
$build = @{suite='026';version='1.4.270'}
foreach ($key in 'serviceSha256','uiSha256','coreSha256','helperSha256','openvpnSha256','probeSha256','clipboardSourceSha256') {
    $build[$key] = 'a'*64
}
Assert-Build026 $build
$build.probeSha256 = 'a'*63
Reject026 { Assert-Build026 $build } 'MISSING_HASH'
$build.version = 'unknown'
Reject026 { Assert-Build026 $build } 'BUILD_ID'

$entry = Get-Ast026 "$PSScriptRoot\run-026.ps1"
$parameter = $entry.ParamBlock.Parameters | Where-Object { $_.Name.VariablePath.UserPath -eq 'Suite' }
Check026 ($parameter.DefaultValue.Value -eq 'Clipboard') 'default to clipboard checks'
foreach ($selection in $parameter.DefaultValue.Value,'All','Clipboard') {
    Check026 (((Get-Scripts026 $selection) -join ',') -ceq 'run-026.ps1,clipboard-026.ps1') 'no network dependency for 026'
}
Check026 ('network-026.ps1' -in (Get-Scripts026 'IPv6')) 'explicit separate network run'
$runner = $entry.Extent.Text
Check026 ($runner.Contains('Cross-device clipboard sync (outside 026 acceptance)')) 'sync exclusion is explicit'
Check026 ($runner -notmatch "Save-Stage026 'second-device'") 'no mandatory second device'

$history = @{subscriptionExact=$true;profileExact=$true;historyRead=$true;start=$true;finish=$true;cleanup=$true}
Check026 ((Get-ClipboardCode026 $history) -eq 0) 'control pair and both exact pastes'
foreach ($key in 'start','finish','historyRead','subscriptionExact','profileExact') {
    $bad = $history.Clone()
    $bad.Remove($key)
    Check026 ((Get-ClipboardCode026 $bad) -eq 2) "missing $key"
}
foreach ($key in 'subscription','profile','wrongText','probeFailed') {
    $bad = @{readError=$true}
    $bad[$key] = $true
    Check026 ((Get-ClipboardCode026 $bad) -eq 1) "reject $key even without controls"
}
Check026 ((Get-ClipboardCode026 @{cleanup=$false}) -eq 1) 'clipboard cleanup'
Check026 ((Get-Result026 @(0,0)) -eq 0) 'success'
Check026 ((Get-Result026 @(0,2,0)) -eq 2) 'missing local evidence'
Check026 ((Get-Result026 @(2,1,0)) -eq 1) 'failure wins'
Check026 ((Get-Result026 @()) -eq 2) 'empty run'

# Synthetic Ethernet frames, no sockets. Exercise the same parser as pktmon.
function New-Frame026([string]$Source,[string]$Destination,[string]$Name='', [switch]$Reply) {
    $src = ([ipaddress]$Source).GetAddressBytes()
    $dst = ([ipaddress]$Destination).GetAddressBytes()
    $ipv6 = $src.Length -eq 16
    $header = if ($ipv6) { 40 } else { 20 }
    $transport = 14+$header
    $length = $transport + 20
    if ($Name) { $length += $Name.Length+6 }
    $b = [byte[]]::new($length)
    $proto = if ($Name) { 17 } else { 6 }
    if ($ipv6) {
        $b[12]=134; $b[13]=221; $b[14]=96; $b[19]=$length-$transport; $b[20]=$proto
        $src.CopyTo($b,22); $dst.CopyTo($b,38)
    } else {
        $b[12]=8; $b[14]=69; $b[17]=$length-14; $b[23]=$proto
        $src.CopyTo($b,26); $dst.CopyTo($b,30)
    }
    if ($Name) {
        $b[$transport+3]=53; $b[$transport+5]=$length-$transport
        if ($Reply) { $b[$transport+10]=128 }
        $b[$transport+13]=1; $b[$transport+20]=$Name.Length
        [Text.Encoding]::ASCII.GetBytes($Name).CopyTo($b,$transport+21)
    } else {
        $b[$transport+2]=1; $b[$transport+3]=187; $b[$transport+12]=80; $b[$transport+13]=2
    }
    return ,$b
}
function New-Capture026($Frames) {
    $stream = [IO.MemoryStream]::new()
    $w = [IO.BinaryWriter]::new($stream)
    try {
        foreach ($n in 0x0A0D0D0A,28,0x1A2B3C4D,1,-1,-1,28,1,20,1,65535,20) { $w.Write([int]$n) }
        foreach ($frame in $Frames) {
            $pad = (4-($frame.Length % 4))%4
            $len = 32+$frame.Length+$pad
            foreach ($n in 6,$len,0,0,0,$frame.Length,$frame.Length) { $w.Write([int]$n) }
            $w.Write([byte[]]$frame)
            $w.Write([byte[]]::new($pad))
            $w.Write([int]$len)
        }
        $w.Flush()
        return ,$stream.ToArray()
    } finally { $w.Dispose(); $stream.Dispose() }
}
$phy = '2001:db8::1'
$local4 = '192.0.2.1'
$tun = 'fd00::1'
$net = @{physical=@{$phy=$true;$local4=$true};mac=@{};tunnel=@{$tun=$true}
    protectedIP='2001:db8::2';directIP='2001:db8::3';token='abcdef'}
$data = New-Frame026 $phy $net.protectedIP
$bypass = New-Frame026 $phy $net.directIP
$viaVPN = New-Frame026 $tun $net.protectedIP
$baseFrames = @($data,$bypass,(New-Frame026 $phy $net.directIP 'd-baseline-abcdef'),(New-Frame026 $local4 '192.0.2.53' 'p-baseline-abcdef'))
$frames = @($viaVPN,$bypass,(New-Frame026 $local4 '192.0.2.53' 'd-before-abcdef'),
    (New-Frame026 $phy $net.directIP 'D-outage-abcdef'),(New-Frame026 $phy $net.directIP 'd-after-abcdef'),
    (New-Frame026 $phy $net.directIP 'p-outage-abcdef' -Reply),(New-Frame026 $tun $net.directIP 'p-after-abcdef'))
$base = Measure-Trace026 (New-Capture026 $baseFrames) $net
$active = Measure-Trace026 (New-Capture026 $frames) $net
$facts = @{killSwitch=$true;beforeTun=$true;afterTun=$true;directBefore=$true;directDuring=$true;directAfter=$true
    protectedAttempt=$true;dnsAttempts=$true;recovered=$true;reconnecting=$true;newSession=$true;recoveryProbes=1}
Check026 ($active.tunProtected -eq 1 -and $active.physicalProtected -eq 0 -and $active.directDNS4 -eq 1 -and
    $active.directDNS6 -eq 2 -and $base.protectedDNS4 -eq 1) 'IPv4 and IPv6, direction and tunnel'
Check026 ((Get-NetworkCode026 $base $active $facts) -eq 0) 'protected reconnect'
foreach ($key in @($facts.Keys)) {
    $missing = $facts.Clone()
    $missing.Remove($key)
    Check026 ((Get-NetworkCode026 $base $active $missing) -eq 2) "missing $key"
}
foreach ($key in 'outageDNS','beforeDNS','afterDNS','physicalDirect') {
    $missing = $active.Clone()
    $missing.Remove($key)
    Check026 ((Get-NetworkCode026 $base $missing $facts) -eq 2) "incomplete control $key"
}
foreach ($leak in @($data,(New-Frame026 $local4 '192.0.2.53' 'p-before-abcdef'),(New-Frame026 $phy $net.directIP 'p-outage-abcdef'))) {
    $bad = Measure-Trace026 (New-Capture026 (,$leak)) $net
    Check026 ((Get-NetworkCode026 @{} $bad @{}) -eq 1) 'leak beats absent controls'
}
Check026 ((Get-NetworkCode026 @{} @{} @{}) -eq 2) 'empty capture'
Reject026 { Measure-Trace026 ([byte[]](1,2,3)) $net } 'TRUNCATED_BLOCK'


# A complete rehearsal of the network coordinator. All OS and IPC actions
# are replaced at their boundaries, including the outage and its recovery.
& {
    $scenario = @{route=$false;blocked=$false;captures=0;completed=0;sent=0;leak=$false;fail=$false}
    function Get-Physical026 { if ($scenario.route) { return @{physical=@{a=$true;b=$true};tunnel=@{};protectedIP='p';directIP='d'} } }
    function Start-Capture026 { $scenario.captures++ }
    function Complete-Capture026 {
        $scenario.completed++
        if ($scenario.completed % 2 -eq 1) { return $base }
        $c = $active.Clone()
        if ($scenario.leak) { $c.physicalProtected=1 }
        return $c
    }
    function Read-Exit026($Address) {
        if ($scenario.captures % 2 -eq 0 -and $Address -eq 'p') {
            return @{ok=$true;exit=0;address='exit';source='fd00::1'}
        }
        return @{ok=$true;exit=0;address='direct';source='a'}
    }
    function Invoke-Lookups026 { return $true }
    function Set-Fixture026($State) { $State.facts.killSwitch=$true }
    function Invoke-State016($Channel,$Method) {
        if ($Method -ne 'session.connect') { throw 'UNEXPECTED_CALL' }
        $scenario.connected=$true
    }
    function Get-Session026 {
        if (!$scenario.connected) { return @{state='Disconnected'} }
        if ($scenario.blocked) { return @{state='Connected';startedAt=2} }
        return @{state='Connected';startedAt=1}
    }
    function Get-NetIPAddress { return @{InterfaceAlias='Splitway-Rules';IPAddress='fd00::1'} }
    function Invoke-Outage026($State) {
        if ($scenario.fail) { throw 'SIMULATED_DROP' }
        $scenario.blocked=$true
        $State.facts.reconnecting=$true
        $State.facts.protectedAttempt=$true
        $State.facts.directDuring=$true
    }
    function Send-Recovery026($Net,$Facts) { $Facts.recoveryProbes++; $scenario.sent++ }
    $fake = @{facts=@{}}
    Check026 ((Invoke-Network026 $fake 'fixture' 'token') -eq 2 -and $scenario.captures -eq 0) 'no IPv6, no capture'
    $scenario.route = $true
    $fake = @{facts=@{}}
    $code = Invoke-Network026 $fake 'fixture' 'token'
    Check026 ($code -eq 0 -and $scenario.sent -eq 1 -and $scenario.completed -eq 2 -and $fake.facts.newSession) 'coordinator recovery'
    $scenario.connected=$scenario.blocked=$false
    $scenario.leak=$true
    $fake = @{facts=@{}}
    Check026 ((Invoke-Network026 $fake 'fixture' 'token') -eq 1) 'coordinator leak'
    $scenario.connected=$scenario.blocked=$false
    $scenario.fail=$true
    $fake = @{facts=@{}}
    Reject026 { Invoke-Network026 $fake 'fixture' 'token' } 'SIMULATED_DROP'
    Check026 ($fake.facts.active.physicalProtected -eq 1 -and $scenario.captures -eq $scenario.completed) 'retain capture on failed transition'
}

& {
    function Invoke-System026($Tool,$Options) {
        Check026 ($Tool -eq 'curl.exe' -and $Options.Contains('www.cloudflare.com:443:[2001:db8::2]') -and
            $Options.Contains('%{remote_ip}|%{local_ip}')) 'IPv6 HTTPS pinned target'
        return @{exit=0;text=('ip=2001:db8::10'+[char]10+'2001:db8::2|fd00::1')}
    }
    $answer = Read-Exit026 '2001:db8::2'
    Check026 ($answer.ok -and $answer.source -eq 'fd00::1') 'independent TLS socket evidence'
    Reject026 { Read-Exit026 '2001:db8::3' } '026 failed: IPv6 HTTPS pinned target'
}

# Replace every native call used by the capture lifecycle.
function Invoke-System026($Tool,$Options) {
    if ($Options -eq 'stop') { $monitor.stops++; return @{exit=0;text=''} }
    if ($Options -eq 'query -ets') {
        $monitor.queries++
        if ($monitor.queries -eq 1) { return @{exit=0;text='PktMon  trace'} }
        return @{exit=0;text='idle'}
    }
    if ($Options -like 'start *') {
        Check026 ($Options -match '--log-mode circular .+ -f "([^"]+\.etl)"') 'file-backed capture'
        $monitor.fileName = [IO.Path]::GetFileName($Options.Split('"')[1])
    }
    return @{exit=0;text=$monitor.fileName}
}
function Start-Sleep { param($Milliseconds,$Seconds) }
$monitor = @{stops=0;queries=0;fileName=''}
$cap = @{}
Start-Capture026 $cap 'C:\fixture'
Stop-Capture026 $cap
Check026 ($monitor.stops -eq 1 -and $monitor.queries -eq 2 -and !$cap.etl) 'wait for idle, stop only own capture'
$cap = @{etl='C:\fixture\wanted.etl'}
$monitor.fileName='unrelated-wanted.etl'
Reject026 { Stop-Capture026 $cap } 'CAPTURE_OWNER'
Check026 ($monitor.stops -eq 1 -and $cap.ownerLost -and $cap.etl) 'never stop foreign capture'
$cap.facts=@{cleanup=$true}
Restore-Network026 $cap
Check026 (!$cap.facts.cleanup -and $cap.facts.stopUnconfirmed -and $monitor.stops -eq 1) 'report lost capture'
function Get-CimInstance { return $null }
Reject026 { Wait-Service016 0 } 'SERVICE_TIMEOUT'
function Invoke-State016 { return @{state='Connected';profileId='other'} }
Reject026 { Get-Session026 @{profile='mine';facts=@{}} } 'FOREIGN_SESSION'

# Check stage aggregation and the JSON that the operator will read. Suppress
# synthetic console messages, including the intentional cleanup failure.
& {
    $out = [IO.Path]::Combine([IO.Path]::GetTempPath(),('SW026-report-'+[guid]::NewGuid().ToString('N')))
    [void][IO.Directory]::CreateDirectory($out)
    try {
        $report = [ordered]@{checks=@();result='incomplete';exitCode=2}
        Save-Stage026 'preflight' 0 @{serviceVerified=$false;verifiedScripts=2}
        Check026 ($report.checks.exitCode -notcontains 1) 'single stage result'
        Save-Stage026 'clipboard' (Get-ClipboardCode026 $history) $history
        Check026 ($report.checks.Count -eq 2 -and (Get-Result026 @($report.checks.exitCode)) -eq 0) 'complete local evidence'
        Check026 ((Get-Result026 @($report.checks.exitCode + @(0))) -eq 0) 'local checks and cleanup pass'
        Save-Stage026 'cleanup' 1 @{files=$false}
        $report.exitCode = Get-Result026 @($report.checks.exitCode)
        $report.result = @('pass','fail','incomplete')[$report.exitCode]
        $saved = ($report | ConvertTo-Json -Depth 9) | ConvertFrom-Json
        $log = [IO.File]::ReadAllText("$out\clipboard.log") | ConvertFrom-Json
        Check026 ($saved.exitCode -eq 1 -and $saved.result -ceq 'fail' -and !$saved.checks[-1].evidence.files -and
            $log.evidence.historyRead -and $saved.checks.name -notcontains 'ipv6') 'clipboard-only cleanup failure'
        $report.checks = @()
        Save-Stage026 'ipv6' 0 @{active=$active}
        $log = [IO.File]::ReadAllText("$out\ipv6.log") | ConvertFrom-Json
        Check026 ($log.evidence.active.tunProtected -eq 1 -and $log.evidence.active.physicalProtected -eq 0) 'separate IPv6 log'
    } finally { [IO.Directory]::Delete($out,$true) }
} 6>$null

if ($StagedDirectory) {
    $staged = [IO.File]::ReadAllText("$StagedDirectory\build.json") | ConvertFrom-Json
    Assert-Build026 $staged
    foreach ($file in $files) {
        $name="$file.ps1"
        $null = Get-Ast026 "$StagedDirectory\$name"
        Check026 ((Get-Hash026 "$PSScriptRoot\$name") -eq $staged.scripts.$name -and
            (Get-Hash026 "$StagedDirectory\$name") -eq $staged.scripts.$name) "copy $name"
    }
    Check026 ((Get-Hash026 "$StagedDirectory\probe-026.exe") -eq $staged.probeSha256) 'staged probe'
}
Write-Host "026: $($stats.passed) host assertions passed on Windows PowerShell $($PSVersionTable.PSVersion)."
