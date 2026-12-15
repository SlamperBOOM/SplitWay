# Host-only fixtures. Load the decision functions without running the VM entry point.
$ErrorActionPreference = 'Stop'
$source = [IO.Path]::Combine($PSScriptRoot, 'run-008.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw 'run-008.ps1 did not parse' }
foreach ($name in 'Test-Evidence','Add-Result','Get-Verdict','Assert-SavedState') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    }, $true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}
function Expect([string]$Case, [int]$Want, $Got) {
    if ($null -eq $Got -or $Got -ne $Want) { throw "$Case expected $Want, got $Got" }
}

$dns = @(
    'DNS all interfaces, both directions: bypass=8 exactBypass=4 protected=6'
    foreach ($mode in 'blacklist','whitelist') {
        "$mode physical IPV4 ifIndex=5 sent=5 control=3 systemBefore=0 bypass=1 public=0 protected=0"
        "PASS $mode IPV4 no protected DNS from cold start: "
        "PASS $mode protected lookup answered: "
    }
    'DNS done: PASS=4 FAIL=0 INCOMPLETE=False'
) -join [Environment]::NewLine
Expect 'dns pass' 0 (Test-Evidence dns 0 $dns $false)
Expect 'dns dual stack' 0 (Test-Evidence dns 0 ($dns + [Environment]::NewLine + $dns.Replace('IPV4','IPV6').Replace('bypass=1','bypass=0')) $true)
Expect 'no DNS control' 2 (Test-Evidence dns 0 ($dns.Replace('control=3','control=0')) $false)
Expect 'no bypass' 2 (Test-Evidence dns 0 ($dns.Replace('bypass=1','bypass=0')) $false)
Expect 'leak even with missing evidence' 1 (Test-Evidence dns 2 ($dns.Replace('protected=0','protected=1')) $false)
Expect 'no dual-stack evidence' 2 (Test-Evidence dns 0 $dns $true)
Expect 'failed child' 1 (Test-Evidence dns 1 $dns $false)
Expect 'absent log' 2 (Test-Evidence dns 0 '' $false)
$routes = @(
    foreach ($step in 'before','removed') { "009 $step physical IPv4 ifIndex=5 private=3 LAN=2" }
    foreach ($step in 'added','engine-loss') {
        "009 $step physical IPv4 ifIndex=5 private=0 LAN=1"
        "PASS 009 $step protected overlap: "
    }
    'PASS 009 session recovered after engine exit: '
    'PASS 009 live edit applied protected=True: rules=2'
    'PASS 009 live edit applied protected=False: rules=1'
    'Q3 IPv4 physical baseline answering probes=2'
    foreach ($mode in 'no policy','blacklist','whitelist') {
        "PASS Q3 $mode capture saw VPN endpoint traffic: "
        "PASS Q3 $mode IPv4 tunnel egress: compared with direct baseline"
        "PASS Q3 $mode IPv4 probe routing: listed direct=$($mode -eq 'blacklist'), unlisted direct=$($mode -eq 'whitelist')"
    }
    '004 done: INCOMPLETE=False PASS=24 FAIL=0 SKIP=3. Results: fixture'
) -join [Environment]::NewLine
Expect 'routes pass' 0 (Test-Evidence '004' 0 $routes $false)
Expect 'wrong route' 1 (Test-Evidence '004' 0 ($routes.Replace('listed direct=True','listed direct=False')) $false)
Expect 'missing LAN control' 2 (Test-Evidence '004' 0 ($routes.Replace('LAN=1','LAN=0')) $false)
Expect 'missing direct control' 2 (Test-Evidence '004' 0 ($routes.Replace('private=3','private=0')) $false)
Expect 'protected packet' 1 (Test-Evidence '004' 0 ($routes.Replace('private=0','private=1')) $false)
Expect 'failed cleanup' 1 (Test-Evidence '004' 0 ($routes + ' FAIL cleanup guest captures') $false)
Expect 'no checks' 2 (Get-Verdict @())
$report = [ordered]@{ checks=@() }
Add-Result dns 0 'OBSERVED' 0
Expect 'pass' 0 (Get-Verdict $report.checks)
Add-Result '004' 2 'MISSING_EVIDENCE' 2
Expect 'incomplete over pass' 2 (Get-Verdict $report.checks)
Add-Result '004 cleanup' 1 'RESTORE_FAILED'
Expect 'failure over incomplete' 1 (Get-Verdict $report.checks)
Write-Host '008 verdict fixtures passed.'

$helper = [IO.Path]::Combine($PSScriptRoot, 'candidate-008.ps1')
. ([scriptblock]::Create([IO.File]::ReadAllText($helper)))
function Expect-Rejection([string]$Reason, [scriptblock]$Action) {
    try { & $Action } catch {
        if ($_.Exception.Message -eq $Reason) { return }
        throw
    }
    throw "Expected $Reason"
}
$baseBuild = @{ version='1.0.0'; serviceSha256='old' }
$kit = @{ version='1.0.1'; baseVersion='1.0.0'; baseSha256='old'; serviceSha256='new' }
Assert-CandidateBase $kit $baseBuild '1.0.1'
Expect-Rejection WRONG_BASELINE_OR_KIT { Assert-CandidateBase $kit $baseBuild '1.0.2' }
$kit.serviceSha256 = 'old'
Expect-Rejection WRONG_BASELINE_OR_KIT { Assert-CandidateBase $kit $baseBuild '1.0.1' }
$kit.serviceSha256 = 'new'
$baseBuild.serviceSha256 = 'other'
Expect-Rejection WRONG_BASELINE_OR_KIT { Assert-CandidateBase $kit $baseBuild '1.0.1' }
$a = @{ id='test'; policyId='p'; killSwitch=$true; policies=@('p'); version='1.0.0' }
$b = $a.Clone()
$b.version = '1.0.1'
Assert-SavedState $a $b
$b.killSwitch = $false
Expect-Rejection STATE_MISMATCH { Assert-SavedState $a $b }
$names = @('TestFirst','TestSecond')
$ok = @('--- PASS: TestFirst (0.01s)','--- PASS: TestSecond (0.01s)','PASS') -join [Environment]::NewLine
Expect 'all test names required' 0 (Test-GoEvidence $ok $names)
Expect 'no test results' 2 (Test-GoEvidence 'PASS' $names)
Expect 'missing test' 2 (Test-GoEvidence ($ok.Replace('TestFirst','TestSecond')) $names)
Expect 'skipped test' 2 (Test-GoEvidence ($ok.Replace('PASS: TestFirst','SKIP: TestFirst')) $names)
Expect 'failed test' 1 (Test-GoEvidence ($ok.Replace('PASS: TestFirst','FAIL: TestFirst')) $names)
Write-Host '008 candidate fixtures passed.'

$kit.uiSha256 = 'ui'
if ((Get-KitMode $kit '1.0.1' 'old' 'prior') -ne 'upgrade') { throw 'Expected upgrade' }
if ((Get-KitMode $kit '1.0.1' 'new' 'ui') -ne 'retest') { throw 'Expected retest' }
Expect-Rejection WRONG_UI { Get-KitMode $kit '1.0.1' 'new' 'other' }
Expect-Rejection WRONG_BASELINE_OR_KIT { Get-KitMode $kit '1.0.1' 'other' 'ui' }
Expect-Rejection WRONG_BASELINE_OR_KIT { Get-KitMode $kit '1.0.2' 'old' 'prior' }

# Mock every OS operation. No installed app, SCM, pipe or VPN is touched.
& {
    $exe = 'C:\Program Files\Splitway\splitway-svc.exe'
    $fake = @{ starts=0; hash='old'; command=('"'+$exe+'" run'); states=[Collections.Queue]::new() }
    function Get-CimInstance {
        if (!$fake.states.Count) { throw 'UNEXPECTED_POLL' }
        return @{ State=$fake.states.Dequeue(); PathName=$fake.command; ProcessId=123 }
    }
    function Get-ServiceBuild { return @{ path=$exe; hash=$fake.hash } }
    function Get-Sha256 { return $fake.hash }
    function Get-Service {
        $controller = [pscustomobject]@{ Status='Stopped' }
        $controller | Add-Member ScriptMethod Start { $fake.starts++ }
        $controller | Add-Member ScriptMethod Dispose {}
        return $controller
    }
    function Start-Sleep {}
    $fake.states.Enqueue('Running')
    $null = Wait-KitService $exe 'old'
    Expect 'running service left alone' 0 $fake.starts
    foreach ($s in 'Stop Pending','Stopped','Start Pending','Running') { $fake.states.Enqueue($s) }
    $null = Wait-KitService $exe 'old'
    Expect 'service started once' 1 $fake.starts
    $fake.states.Enqueue('Stopped')
    Expect-Rejection UNEXPECTED_SERVICE_IMAGE { Wait-KitService $exe 'new' }
    $fake.command = '"C:\other\splitway-svc.exe" run'
    $fake.states.Enqueue('Stopped')
    Expect-Rejection UNEXPECTED_SERVICE_IMAGE { Wait-KitService $exe 'old' }
    Expect 'unexpected service not started' 1 $fake.starts
}
& {
    $ui = 'C:\Program Files\Splitway\splitway-ui.exe'
    $mine = [Diagnostics.Process]::GetCurrentProcess().SessionId
    $gui = [pscustomobject]@{ SessionId=$mine; HasExited=$false; MainModule=@{ FileName=$ui } }
    Expect 'tray process accepted' 1 @(Get-KitGui $ui @($gui)).Count
    $gui.SessionId = $mine + 1
    Expect-Rejection UNEXPECTED_GUI_INSTANCE { Get-KitGui $ui @($gui) }
    $gui.SessionId = $mine
    Expect-Rejection UNEXPECTED_GUI_INSTANCE { Get-KitGui 'C:\other\splitway-ui.exe' @($gui) }
    $gui | Add-Member ScriptMethod Kill { $this.HasExited = $true }
    $gui | Add-Member ScriptMethod WaitForExit { param($ms) return $ms -eq 10000 }
    function Get-KitGui { if (!$gui.HasExited) { $gui } }
    Close-KitGui $ui
    if (!$gui.HasExited) { throw 'GUI not closed' }
    Close-KitGui $ui
}
& {
    $fake = @{ state='Connected'; profileId='other'; count=0 }
    function Invoke-Service($Method) {
        if ($Method -eq 'session.status') { return $fake }
        if ($Method -ne 'session.disconnect') { throw 'UNEXPECTED_METHOD' }
        $fake.count++
        $fake.state='Disconnected'
    }
    Expect-Rejection OTHER_SESSION { Disconnect-KitProfile 'lab' }
    Expect 'other profile left alone' 0 $fake.count
    $fake.profileId='lab'
    Disconnect-KitProfile 'lab'
    Disconnect-KitProfile 'lab'
    Expect 'only the connected test profile is disconnected' 1 $fake.count
}
Write-Host '008 unattended preparation fixtures passed.'
