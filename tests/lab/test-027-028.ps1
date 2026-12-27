# Windows PowerShell 5.1. No service, installation, UI, packet capture or network.
$ErrorActionPreference = 'Stop'
function Expect-Error([scriptblock]$Block,[string]$Expected) {
    try { & $Block } catch { if ($_.Exception.Message -like $Expected) { return }; throw }
    throw "Expected rejection: $Expected"
}
function Get-Syntax($Text) {
    $tokens = $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseInput($Text,[ref]$tokens,[ref]$errors)
    if ($errors.Count) { throw $errors[0] }
    return $ast
}

$wanted = @{
    'run-027-028'=@('Assert-Paths','Assert-Build','Assert-Bundle','Get-Overall','Get-ChildVerdict','Get-Routes')
    'prepare-027-028'=@('Read-BinaryHashes','Add-ProbeBuild')
    'state-016'=@('Wait-Service016')
}
foreach ($file in 'prepare-027-028','run-027-028','check-027','check-028','state-016','etl-015','run-011-client','test-027','test-028') {
    $ast = Get-Syntax ([IO.File]::ReadAllText("$PSScriptRoot\$file.ps1"))
    foreach ($name in $wanted[$file]) {
        $definition = $ast.Find({
            param($node)
            $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
        },$true)
        if (!$definition) { throw "Missing $name" }
        . ([scriptblock]::Create($definition.Extent.Text))
    }
}
$source = [IO.File]::ReadAllText("$PSScriptRoot\run-011-client.ps1")
$cut = $source.IndexOf('if (!$VM -or $LabRoot -match')
if ($cut -le 0) { throw 'Kit selection missing' }
$select = [scriptblock]::Create($source.Substring(0,$cut) + 'return "$kitFolder/$kitVersion"')
$id = '20261219T010203456Z-0123456789abcdef0123456789abcdef'
$argsTest = @{VM=$true;LabRoot='fixture';UseInstalled=$true;RoutesOnly=$true;TraceTun=$true;ParentRunId=$id;Failover027=$true;InputKind='Proxy'}
if ((& $select @argsTest) -ne '027-028/1.4.270') { throw 'Kit mismatch' }
Expect-Error { & $select @argsTest -Update016 } 'Choose one parent suite'
$argsTest.TraceTun = $false
Expect-Error { & $select @argsTest } 'Nested routes*'

$root = '\\tsclient\D\Lab'
$folder = "$root\run\027-028"
$exe = "$folder\SplitwaySetup.exe"
Assert-Paths $root $folder $exe $false
Assert-Paths $root $folder '' $true
foreach ($bad in 'SplitwaySetup.exe',"$folder\client.msi","$folder\..\SplitwaySetup.exe",'D:\Lab\SplitwaySetup.exe','') {
    Expect-Error { Assert-Paths $root $folder $bad $false } 'STAGED_UNC_PATHS_REQUIRED'
}
Expect-Error { Assert-Paths $root $folder $exe $true } 'STAGED_UNC_PATHS_REQUIRED'
Expect-Error { Assert-Paths "$root\..\Lab" $folder $exe $false } 'STAGED_UNC_PATHS_REQUIRED'
$h = 'f' * 64
$build = @{version='1.4.270';installerSha256=$h;serviceSha256=$h;uiSha256=$h;helperSha256=$h;coreSha256=$h;probeSha256=$h}
Assert-Build $build
Assert-Bundle '1.4.270' $h $build
Expect-Error { Assert-Bundle '1.4.269' $h $build } 'BUNDLE_VERSION'
Expect-Error { Assert-Bundle '1.4.270' ('e'*64) $build } 'BUNDLE_HASH'
$bad = $build.Clone()
$bad.version = '1.4.269'
Expect-Error { Assert-Build $bad } 'WRONG_VERSION'
$bad.version = $build.version
$bad.helperSha256 = ''
Expect-Error { Assert-Build $bad } 'MISSING_BUILD_HASH'

$lines = foreach ($binary in 'svc','ui','update') { "C:\test folder\splitway-$binary.exe: go1.27.5 SHA256=$h" }
$hashes = Read-BinaryHashes ($lines -join [Environment]::NewLine)
if ($hashes.Count -ne 3 -or $hashes.update -ne $h) { throw 'Hash extraction' }
Expect-Error { Read-BinaryHashes $lines[0] } 'Missing release binary hashes.'
$bootstrap = [IO.File]::ReadAllText("$PSScriptRoot\..\..\installer\bootstrap.ps1")
$patched = Add-ProbeBuild $bootstrap
$ast = Get-Syntax $patched
# PS 5.1 can split an unquoted flag at a dot before the wrapper receives it.
# Inspect the actual generated commands without running the build or the UI.
$probeCalls = @($ast.FindAll({
    param($node)
    $node -is [Management.Automation.Language.CommandAst] -and
        $node.GetCommandName() -eq 'Invoke-BuildTool' -and $node.Extent.Text.Contains('probe-028.exe')
},$true))
if ($probeCalls.Count -ne 2 -or $probeCalls[0].Extent.StartOffset -lt $patched.IndexOf("'build.ps1'")) {
    throw 'Expected a probe build and asset check after the installer build'
}
$compile = $probeCalls[0].CommandElements
$verify = $probeCalls[1].CommandElements
if ($compile.Count -ne 9 -or $compile[5].Value -cne '-overlay=overlay.json') { throw 'Invalid Go overlay argument' }
if ($verify.Count -ne 4 -or $verify[2].Value -cne '-test.run=^TestLab028Assets$' -or
    $verify[3].Value -cne '-test.timeout=30s') { throw 'Invalid probe test arguments' }
Expect-Error { Add-ProbeBuild ($bootstrap+$bootstrap) } 'Unexpected bootstrap script.'

function Get-CimInstance { return @{State='Start Pending';ProcessId=0} }
Expect-Error { Wait-Service016 0 } 'SERVICE_TIMEOUT'
if ((Get-Overall @()) -ne 2 -or (Get-Overall @(0,0)) -ne 0 -or
    (Get-Overall @(0,2)) -ne 2 -or (Get-Overall @(2,1)) -ne 1) { throw 'Verdict precedence' }
foreach ($name in '027','028') {
    $checkNames = if ($name -eq '027') { 'preflight','endpoints','initial','drop','restored' }
        else { 'notifications','reminders','skip-restart','tray-actions','download','window-activation','tray-confirmation','standard-user' }
    $checks = @($checkNames | ForEach-Object { [pscustomobject]@{name=$_;exitCode=0} })
    $child = [pscustomobject]@{run=$id;suite=$name;result='pass';exitCode=0;cleanup=$true;checks=$checks}
    if ((Get-ChildVerdict $child $name $id 0) -ne 0) { throw "Rejected good $name" }
    if ((Get-ChildVerdict $child $name 'stale' 0) -ne 1 -or (Get-ChildVerdict $null $name $id 0) -ne 1 -or
        (Get-ChildVerdict $child $name $id 1) -ne 1) { throw 'Bad child accepted' }
    $child.cleanup = $false
    if ((Get-ChildVerdict $child $name $id 0) -ne 1) { throw 'Cleanup failure missed' }
    $child.cleanup = $true
    $child.result = 'incomplete'
    $child.exitCode = 2
    if ((Get-ChildVerdict $child $name $id 2) -ne 2) { throw 'Incomplete lost' }
    $checks[0].exitCode = 1
    if ((Get-ChildVerdict $child $name $id 2) -ne 1) { throw 'Failed observation missed' }
    $child.result = 'pass'
    $child.exitCode = 0
    $child.checks = @($checks[1])
    if ((Get-ChildVerdict $child $name $id 0) -ne 2) { throw 'Partial child accepted' }
    $child.checks = @()
    if ((Get-ChildVerdict $child $name $id 0) -ne 2) { throw 'Empty child accepted' }
}

$names = 'service','baseline','input','policy','connect','closed-tcp','bypass','interfaces','capture-cleanup','cleanup'
$route = [pscustomobject]@{run=$id;suite='027-routes';revision=1;traceTun=$true;build=$build.Clone();result='pass';exitCode=0
    checks=@($names | ForEach-Object { [pscustomobject]@{name=$_;exitCode=0} })}
if ((Get-Routes $route $build $id 0) -ne 0) { throw 'Valid route evidence rejected' }
$route.build.uiSha256 = 'a'*64
if ((Get-Routes $route $build $id 0) -ne 1) { throw 'Wrong route build accepted' }
$route.build.uiSha256 = $h
$route.checks[7].exitCode = 1
if ((Get-Routes $route $build $id 0) -ne 1) { throw 'Leak missed' }
$route.checks[7].exitCode = 2
if ((Get-Routes $route $build $id 0) -ne 2) { throw 'Missing control accepted' }
$route | Add-Member -NotePropertyName manualCaptureCheck -NotePropertyValue $true
if ((Get-Routes $route $build $id 0) -ne 1) { throw 'Unowned capture accepted' }
Write-Host 'PASS 027-028 host and VM guards, build metadata, evidence and cleanup'
