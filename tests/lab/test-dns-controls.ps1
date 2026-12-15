# Host-only fixtures. Load decision functions, never run either guest entry point.
$ErrorActionPreference = 'Stop'
$helpers = @{
    'run-dns.ps1' = @('Get-DnsBypassKeys','New-DnsBypassNames','Invoke-DnsBypassLookups',
        'Check-DnsCapture','Check-DnsSession','Check','Incomplete')
    'run-008.ps1' = @('Test-Evidence')
}
foreach ($file in $helpers.Keys) {
    $tokens = $errors = $null
    $source = [IO.Path]::Combine($PSScriptRoot, $file)
    $ast = [Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$errors)
    if ($errors.Count) { throw "$file did not parse" }
    foreach ($name in $helpers[$file]) {
        $def = $ast.Find({
            param($node)
            $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
        }, $true)
        if (!$def) { throw "Missing $name" }
        . ([scriptblock]::Create($def.Extent.Text))
    }
}
$IPv4Only = $true
function Log([string]$message) { $script:lines += $message }
function Lookup([string]$name, [string]$label) {
    if ($name -ne $names[$label] -or $name -cnotmatch '^[a-z]+-[0-9a-f]{12}\.example\.org$') { throw 'Unexpected name' }
    $script:queried += $name
    return $false # An empty answer alone cannot establish or disprove bypass.
}
function Start-Sleep([int]$Seconds) {
    if ($Seconds -ne 1 -or $queried.Count -ne $sleeps + 1) { throw 'Unexpected spacing' }
    $script:sleeps++
}
function Ok([string]$method) {
    if ($method -ne 'session.status') { throw 'Unexpected IPC' }
    return $status
}

$queried = @()
$sleeps = 0
foreach ($tag in 'abcdefabcdef','123456789012') {
    $names = New-DnsBypassNames $tag
    if ($names.Count -ne 10) { throw 'Expected ten names' }
    $names += @{Public='www.example.org'; SystemBefore="before-$tag.example.org"; V4="v4-$tag.example.org"}
    Invoke-DnsBypassLookups $names
}
if ($sleeps -ne 20 -or @($queried | Sort-Object -Unique).Count -ne 20) { throw 'Controls reused or missing' }

function Test-Verdict([string]$case, [int]$expected) {
    $script:passed = $script:fails = 0
    $script:incomplete = $false
    $script:lines = @()
    foreach ($mode in 'whitelist','blacklist') {
        $start = @{state='Connected'; profileId='first'; startedAt='start'}
        $status = $start.Clone()
        $counts = @{'V4.V4'=3; 'V4.Public'=1; 'V4.SystemBefore'=1; 'V6.Direct'=1}
        if ($mode -eq 'whitelist') { $counts['V4.Direct'] = 1 }
        else {
            $counts['V4.Tenth'] = 1
            switch ($case) {
                'missing' { $counts['V4.Tenth'] = 0 }
                'no-control' { $counts['V4.V4'] = 0 }
                'leak' { $counts['V4.Protected'] = 1; $counts['V4.Tenth'] = 0 }
                'random-leak' { $counts['V4.Random'] = 1 }
                'disconnected' { $status.state = 'Disconnected' }
                'other-profile' { $status.profileId = 'second' }
                'reconnected' { $status.startedAt = 'later' }
                'unknown-start' { $start.startedAt = $null }
            }
        }
        Check-DnsCapture $mode $counts @{V4=5} @{V4=10}
        Check-DnsSession $mode $start
        Check "$mode protected lookup answered" $true ''
    }
    Log "DNS done: PASS=$passed FAIL=$fails INCOMPLETE=$incomplete"
    $exitCode = if ($fails) { 1 } elseif ($incomplete) { 2 } else { 0 }
    $evidence = Test-Evidence 'dns' $exitCode ($lines -join [Environment]::NewLine) $false
    if ($exitCode -ne $expected -or $evidence -ne $expected) { throw "$case failed: $($lines -join ', ')" }
}
Test-Verdict pass 0
Test-Verdict missing 2
Test-Verdict no-control 2
foreach ($case in 'leak','random-leak','disconnected','other-profile','reconnected','unknown-start') {
    Test-Verdict $case 1
}
Write-Host 'DNS controls passed (20 unique names and 9 verdict fixtures).'
