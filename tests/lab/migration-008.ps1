# The exact synthetic files used in internal/policy/testdata/v1. They have
# four empty profile settings, no keys, and no connectable endpoint.
$fixtureHashes = @{
    'policies.json' = 'A1610AE7D6CB29AC402CDC96198155A0BE1D1FD923E7FCF9CCA08010599D6A58'
    'profiles.json' = '53533F1FD42DE9CEBB40064AA3B2F4C9E2EC4E5548C5B13F92963C9B0B25FB3E'
    'rulelists.json' = '72B139016C2A91B2BDE14FEAE43F64AFCD85202866BCF8185433C8E61D843CE9'
}

function Copy-MigrationInputs([string]$Source,[string]$Target,[string]$Prefix) {
    foreach ($name in $fixtureHashes.Keys) {
        $from = [IO.Path]::Combine($Source, "$Prefix$name")
        $to = [IO.Path]::Combine($Target, $name)
        if ((Get-Sha256 $from) -ne $fixtureHashes[$name]) { throw 'V1_FIXTURE_HASH' }
        [IO.File]::Copy($from, $to, $false)
        if ((Get-Sha256 $to) -ne $fixtureHashes[$name]) { throw 'V1_COPY_HASH' }
    }
}

function Assert-MigratedState($Profiles, $Policies, $Lists) {
    if ($Profiles.Count -ne 4 -or $Policies.Count -ne 3 -or $Lists.Count -ne 3) { throw 'MIGRATION_COUNTS' }
    $links = @{'p-banks'='banks'; 'p-work'='work'; 'p-default'=''; 'p-missing'=''}
    foreach ($key in $links.Keys) {
        $profileRows = @($Profiles | Where-Object { $_.id -ceq $key })
        if ($profileRows.Count -ne 1 -or $profileRows[0].secretRef -or
            $profileRows[0].policyId -cne $links[$key]) { throw 'MIGRATION_ASSIGNMENTS' }
    }
    $copy = @($Policies | Where-Object { $_.id -ceq 'shared' })
    if ($copy.Count -ne 1 -or $copy[0].listId -notmatch '^[0-9a-f-]{36}$') { throw 'MIGRATION_SHARED_LIST' }
    $banks = 'domain=bank.example:|cidr=203.0.113.0/24:bank range'
    $work = 'domainWildcard=*.corp.example:|cidr=10.20.0.0/16:'
    foreach ($want in @(
        @{id='banks'; name='Banks'; mode='blacklist'; list='b1'; rules=$banks}
        @{id='work'; name='Work'; mode='whitelist'; list='w2'; rules=$work}
        @{id='shared'; name='Shared'; mode='blacklist'; list=$copy[0].listId; rules=$banks}
    )) {
        $p = @($Policies | Where-Object { $_.id -ceq $want.id })
        $list = $Lists[$want.list]
        $actual = @($list.rules | ForEach-Object { "$($_.kind)=$($_.value):$($_.comment)" }) -join '|'
        if ($p.Count -ne 1 -or $p[0].name -cne $want.name -or $p[0].mode -cne $want.mode -or
            $p[0].listId -cne $want.list -or $list.name -cne $want.name -or $actual -cne $want.rules) {
            throw 'MIGRATION_ACTIVE_RULES'
        }
    }
    return $copy[0].listId
}

function Confirm-Migration([string]$Mode, $Profiles, $Policies, $Subs) {
    if (!$owned -or $Subs.Count -or [IO.File]::ReadAllText($marker) -cne $id) { throw 'UNOWNED_DATA' }
    $lists = @{}
    foreach ($p in $Policies) { $lists[$p.listId] = Invoke-Service 'rules.list.get' @{id=$p.listId} }
    $copyId = Assert-MigratedState $Profiles $Policies $lists
    foreach ($name in 'policies.json','rulelists.json') {
        $content = [IO.File]::ReadAllText([IO.Path]::Combine($data,$name)) | ConvertFrom-Json
        if ($content.schemaVersion -ne 2 -or $content.data.Count -ne 3) { throw 'MIGRATION_SCHEMA' }
    }
    $logs = Get-ChildItem -LiteralPath ([IO.Path]::Combine($data,'logs')) -File -Filter 'vpnsvc.log*'
    $messages = @($logs | Select-String -SimpleMatch 'converted policies to version 2')
    if ($messages.Count -ne 1) { throw 'MIGRATION_LOG_COUNT' }
    if ($Mode -eq 'Finish') {
        if ($firstCopy -cne $copyId) { throw 'MIGRATION_REPEATED' }
        foreach ($p in $Profiles) { $null = Invoke-Service 'profile.delete' @{id=$p.id} }
        foreach ($p in $Policies) { $null = Invoke-Service 'policy.delete' @{id=$p.id} }
    }
    return $copyId
}
