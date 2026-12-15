# Host-only fixtures. Read the source, never execute its entry point or load
# its implementations of the pipe, guest checks, network, logging or file I/O.
$ErrorActionPreference = 'Stop'
$file = [IO.Path]::Combine($PSScriptRoot, 'profiles-008.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseInput([IO.File]::ReadAllText($file), [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw 'profiles-008.ps1 did not parse' }
foreach ($name in 'Confirm-Check','Set-Missing','Add-Failure','Import-LabPair','Get-LabPair',
    'Connect-Lab','Disconnect-Lab','Test-LabProfiles','New-LabPolicy','Test-PolicyExchange',
    'Test-Explanation','Test-Egress','Test-LabPolicies','Invoke-ProfileChecks') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    }, $true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}

$curl = 'C:\Windows\System32\curl.exe'
function Assert-Guest {}
function Start-Sleep { throw 'unexpected poll' }
function Write-Result([string]$Line) { $fake.log += $Line }
function Get-LabFiles {
    return @(@{Name='private.vpn'; Extension='.vpn'},@{Name='private.ovpn'; Extension='.ovpn'})
}
function Read-LabContent($File) {
    if ($File.Extension -eq '.vpn') { return 'vpn://private' }
    return 'remote private'
}
function New-AppProbe {
    $fake.probe = $true
    $script:appDir = 'C:\Test\Listed'
    return "$appDir\labcurl.exe"
}
function Remove-AppProbe { $fake.probe = $false }
function New-Record([string]$Protocol) {
    return [pscustomobject]@{ id="private-$Protocol"; protocol=$Protocol; policyId=''; killSwitch=$true; settings=@{obfuscated=$true} }
}
function Get-Egress([string]$Target, [string]$Executable = $curl) {
    if ($fake.fault -eq 'empty') { return }
    if (!$fake.connected) { return 'direct' }
    if ($fake.fault -eq 'leak') { return 'direct' }
    if (!$fake.policy) { return 'tunnel' }
    if ($fake.fault -eq 'missing' -and $Target -eq 'www.cloudflare.com') { return }
    $listed = $Target -ne '1.0.0.1' -or $Executable -ne $curl
    if ($fake.fault -eq 'wrong-app' -and $Executable -ne $curl) { $listed = !$listed }
    if ($listed -eq ($fake.policy -eq 'blacklist')) { return 'direct' }
    return 'tunnel'
}
function Invoke-Service([string]$Method, $Params, [string]$ExpectedError) {
    switch ($Method) {
        'profile.list' {
            foreach ($protocolName in $fake.protocols) {
                $row = New-Record $protocolName
                if ($protocolName -eq 'amneziawg') { $row.policyId = $fake.policy }
                $row
            }
            return
        }
        'profile.import' {
            $kind = if ($Params.sourceName -eq 'private.vpn') { 'amneziawg' } else { 'openvpn' }
            if ($kind -eq 'openvpn' -and $fake.fault -eq 'bad-import') { throw 'private' }
            $fake.protocols += $kind
            $fake.imports++
            return @{profile=(New-Record $kind)}
        }
        'profile.delete' {
            $fake.protocols = @($fake.protocols | Where-Object { "private-$_" -ne $Params.id })
            return
        }
        'profile.update' {
            $fake.policy = $Params.policyId
            return @{profile=@{id=$Params.id; policyId=$fake.policy}}
        }
        'session.connect' { $fake.connected = $Params.profileId; $fake.connects++; return }
        'session.disconnect' { $fake.connected = ''; return }
        'session.status' {
            if ($fake.connected) { return @{state='Connected'; profileId=$fake.connected} }
            return @{state='Disconnected'}
        }
        'policy.list' { foreach ($key in $fake.ids) { @{id=$key} }; return }
        'policy.save' {
            $fake.ids += $Params.mode
            $fake.name = $Params.name
            return @{id=$Params.mode; listId=$Params.mode; mode=$Params.mode; name=$Params.name}
        }
        'policy.export' {
            $portable = @($fake.rules | Where-Object { $_.kind -ne 'app' })
            if ($fake.fault -eq 'shared-app') { $portable = $fake.rules }
            return @{omittedApps=1; document=@{format='splitway-policy'; version=1; name=$fake.name; mode='blacklist'; rules=$portable}}
        }
        'policy.import' {
            $fake.ids += 'copy'
            $fake.copy = $Params.document.rules
            return @{id='copy'; listId='copy'; mode='blacklist'; name=$Params.document.name}
        }
        'policy.delete' {
            if ($Params.id -eq 'keep' -or $Params.id -eq $fake.policy) { throw 'unexpected deletion' }
            $fake.ids = @($fake.ids | Where-Object { $_ -ne $Params.id })
            return
        }
        'rules.import' {
            $lines = $Params.content -split '\r?\n'
            $fake.rules = @(@{kind='domain';value='www.cloudflare.com'},@{kind='domainWildcard';value='*.ipify.org'},
                @{kind='ip';value=$lines[2]},@{kind='cidr';value=$lines[3]},@{kind='app';value=$lines[4].Substring(4)})
            return @{added=5;skipped=1;errors=@(@{line=6})}
        }
        'rules.export' { return @{content=('www.cloudflare.com # lab' + [Environment]::NewLine + 'app:' + $fake.rules[4].value)} }
        'rules.list.get' {
            if ($Params.id -eq 'copy') { return @{id='copy'; rules=$fake.copy} }
            return @{id=$Params.id; version='1'; rules=$fake.rules}
        }
        'rules.list.save' {
            if ($Params.id -eq 'copy') { return @{id='copy';rules=@()} }
            return ($ExpectedError -eq 'RULE_LIST_CHANGED' -and $Params.version -eq '')
        }
        'rules.presets.list' { return @{id='demo'; version='1'; ruleCount=1} }
        'rules.presets.preview' { return @{revision='rev'; changed=$false; version='1'} }
        'rules.presets.apply' {
            $added = if ($Params.revision -eq 'rev') { 0 } else { 1 }
            return @{list=@{rules=@(@{source='demo'})}; added=$added; removed=0}
        }
        'rules.explain' {
            $value = $Params.target.value
            $ruleKind = ''
            switch ($Params.target.kind) {
                'domain' { $ruleKind = if ($value -eq 'api.ipify.org') { 'domainWildcard' } else { 'domain' } }
                'app' { if ($value -ne $curl) { $ruleKind = 'app' } }
                'ip' {
                    if ($value -eq $fake.rules[2].value) { $ruleKind = 'ip' }
                    elseif ($value -ne '1.0.0.1') { $ruleKind = 'cidr' }
                }
            }
            $verdict = if ([bool]$ruleKind -eq ($fake.policy -eq 'blacklist')) { 'bypass' } else { 'tunnel' }
            if (!$ruleKind) { return @{action=$verdict} }
            return @{action=$verdict; matchedRule=@{kind=$ruleKind}}
        }
        default { throw "Unexpected call $Method" }
    }
}

. ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot,'clean-008.ps1'))))
function Test-Case([string]$Stage, [string]$Fault, [int]$ExitCode, [int]$Existing, [int]$Imports, [int]$Connects) {
    $fake = @{fault=$Fault; protocols=@(); ids=@('keep'); imports=0; connects=0; connected=''; policy=''; log=@(); probe=$false}
    if ($Existing -ge 1) { $fake.protocols += 'amneziawg' }
    if ($Existing -eq 2) { $fake.protocols += 'openvpn' }
    $actual = Invoke-ProfileChecks
    $verdict = Test-CleanEvidence $Stage $actual ($fake.log -join [Environment]::NewLine)
    if ($verdict -ne $ExitCode) { throw "Coordinator rejected $Stage $Fault ($verdict)" }
    $expectedCount = if ($Fault -eq 'bad-import') { $Existing } else { 2 }
    if ($actual -ne $ExitCode -or $fake.imports -ne $Imports -or $fake.connects -ne $Connects -or
        $fake.protocols.Count -ne $expectedCount -or $fake.connected -or $fake.policy -or $fake.probe -or
        ($fake.ids -join ',') -ne 'keep' -or ($fake.log -match 'private|https://|[A-Z]:\\') -or
        $fake.log[-1] -cne "008 $Stage PASS=$passed FAIL=$failed INCOMPLETE=$incomplete") {
        throw "Fixture $Stage $Fault exit=$actual expected=$ExitCode checks=$($fake.log -join ', ')"
    }
}
Test-Case Prepare fresh 0 0 2 2
Test-Case Prepare partial 0 1 1 2
Test-Case Prepare reuse 0 2 0 2
Test-Case Prepare bad-import 1 0 1 0
Test-Case Prepare bad-import 1 1 0 0
Test-Case Prepare empty 2 2 0 0
Test-Case Prepare leak 1 2 0 1
Test-Case Policies pass 0 2 0 2
Test-Case Policies shared-app 1 2 0 0
Test-Case Policies wrong-app 1 2 0 1
Test-Case Policies missing 2 2 0 2
Write-Host '008 profile and policy fixtures passed (11 cases).'
