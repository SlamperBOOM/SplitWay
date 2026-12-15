# Host-only fixtures. Load only RPC functions. No guest entry point, pipe or network.
$ErrorActionPreference = 'Stop'
$file = [IO.Path]::Combine($PSScriptRoot,'connections-008.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($file,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'connections-008.ps1 parse failure' }
foreach ($name in 'Get-RpcDiagnostic','Get-FetchDiagnostic','Invoke-Service') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    },$true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}

$clock = [Diagnostics.Stopwatch]::StartNew()
$events = [Collections.ArrayList]::new()
$writer = [pscustomobject]@{}
$reader = [pscustomobject]@{}
$checks = 0
function Close-Channel { $fixture.closed++ }
function New-TestTask([bool]$Ready, $Line) {
    $task = [pscustomobject]@{ready=$Ready; Result=$Line}
    Add-Member -InputObject $task -MemberType ScriptMethod -Name Wait -Value {
        param([int]$Limit)
        if ($Limit -lt 1 -or $Limit -gt 30000) { throw 'mock deadline' }
        return $this.ready
    }
    return $task
}
Add-Member -InputObject $writer -MemberType ScriptMethod -Name WriteLineAsync -Value {
    param([string]$Line)
    $fixture.req = $Line | ConvertFrom-Json
    if ($fixture.mode -eq 'WRITE') { throw 'fixture-secret' }
    return New-TestTask ($fixture.mode -ne 'WRITE_TIMEOUT') $null
}
Add-Member -InputObject $reader -MemberType ScriptMethod -Name ReadLineAsync -Value {
    $fixture.reads++
    if ($fixture.reads -gt 2) { throw 'unexpected extra read' }
    switch ($fixture.mode) {
        'READ'         { throw 'fixture-secret' }
        'READ_TIMEOUT' { return New-TestTask $false $null }
        'PIPE_CLOSED'  { return New-TestTask $true $null }
        'DECODE'       { return New-TestTask $true '{"fixture-secret":]' }
        'EVENT_LIMIT'  { return New-TestTask $true '{"event":"session.state"}' }
        'OK' {
            if ($fixture.reads -eq 1) { return New-TestTask $true '{"event":"subscription.updated"}' }
            $reply = @{id=$fixture.req.id; result=@{subscription=@{id='new'}}}
        }
        default { $reply = @{id=$fixture.req.id; error=@{code=$fixture.code; message=$fixture.detail}} }
    }
    return New-TestTask $true ($reply | ConvertTo-Json -Compress -Depth 6)
}

function Test-Rpc([string]$Mode, [string]$Expected, [string]$Code, [string]$Detail) {
    $script:fixture = @{mode=$Mode; code=$Code; detail=$Detail; reads=0; closed=0}
    $script:step = 'add subscription'
    $events.Clear()
    if ($Mode -eq 'EVENT_LIMIT') {
        for ($i=0; $i -lt 512; $i++) { [void]$events.Add(@{}) }
    }
    $rejection = $Mode -eq 'REJECT'
    $url = if ($rejection) { 'http://example.invalid/fixture-secret' } else { 'https://example.invalid/fixture-secret' }
    $params = @{url=$url}
    $caught = ''
    try { $reply = Invoke-Service 'subscription.add' $params -ExpectRejection:$rejection }
    catch { $caught = $_.Exception.Message }
    if ($fixture.req.method -ne 'subscription.add' -or $fixture.req.params.url -ne $params.url) { throw 'request mismatch' }
    if ("$step $caught" -match 'fixture-secret|example\.invalid|https?://') { throw 'unsafe diagnostic' }
    if ($Mode -in 'OK','REJECT') {
        if ($caught -or $fixture.closed -or $step -ne 'add subscription') { throw 'unexpected failure' }
        if ($rejection) {
            if ($reply.error.code -ne 'BAD_REQUEST') { throw 'expected HTTP rejection lost' }
        } elseif ($reply.subscription.id -ne 'new') { throw 'success result lost' }
    } else {
        $prefix = [regex]::Escape("add subscription rpc=subscription.add category=$Expected ms=")
        if ($caught -ne 'SERVICE' -or $fixture.closed -ne 1 -or $step -cnotmatch ('^' + $prefix + '[0-9]+$')) {
            throw "Incorrect failure handling for $Expected"
        }
    }
    $script:checks++
}
Test-Rpc OK
Test-Rpc REJECT '' BAD_REQUEST 'fixture-secret'
foreach ($mode in 'WRITE','WRITE_TIMEOUT','READ','READ_TIMEOUT','PIPE_CLOSED','DECODE','EVENT_LIMIT') {
    Test-Rpc $mode $mode
}
foreach ($code in 'BAD_REQUEST','INTERNAL','NOT_FOUND') {
    Test-Rpc RPC "RPC $code" $code 'fixture-secret'
}
Test-Rpc RPC 'RPC UNKNOWN' 'BAD_REQUEST fixture-secret' 'fixture-secret'
$samples = [ordered]@{
    HTTP_401='the server answered HTTP 401'
    HTTP_403='the server answered HTTP 403'
    HTTP_404='the server answered HTTP 404'
    HTTP_429='the server answered HTTP 429'
    HTTP_5XX='the server answered HTTP 503'
    HTTP_OTHER='the server answered HTTP 400'
    TIMEOUT='no answer within 15s'
    INVALID_URL='the subscription URL is invalid'
    HTTPS_REDIRECT='the subscription cannot be fetched: only https:// subscription URLs are supported'
    DNS='the subscription cannot be fetched: dial tcp: lookup example.invalid: no such host'
    TLS='the subscription cannot be fetched: tls: fixture-secret'
    NETWORK='the subscription cannot be fetched: https://example.invalid/fixture-secret'
    READ='the subscription cannot be read'
    TOO_LARGE='the subscription exceeds 1 MiB'
    NON_TEXT='the subscription is not text'
    NO_SHARE_LINKS='the subscription holds no share links (Clash and sing-box formats are not supported)'
    NO_USABLE_PROFILES='the subscription contains no usable profiles (2 rejected)'
    TLS_REVIEW_REQUIRED='the provider requested weaker TLS verification; review this change before updating'
    UNKNOWN='the server answered HTTP 403 fixture-secret'
}
foreach ($key in $samples.Keys) {
    Test-Rpc RPC "RPC SUBSCRIPTION_FETCH_FAILED $key" SUBSCRIPTION_FETCH_FAILED $samples[$key]
}
Write-Host "PASS 008 synthetic RPC diagnostics ($checks cases)"
