# Host-only fixtures. No service access, install, settings or network changes.
[CmdletBinding()]
param([string]$Source=$PSScriptRoot)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
. ([scriptblock]::Create([IO.File]::ReadAllText("$Source\state-016.ps1")))

function Assert-Fails016([scriptblock]$Run,[string]$Expected) {
    try { & $Run } catch {
        if ($_.Exception.Message -ceq $Expected) { return }
        throw
    }
    throw "Expected $Expected"
}

function Get-CimInstance { return $null }
Assert-Fails016 { Wait-Service016 0 } 'SERVICE_TIMEOUT'
function Open-State016($Build) { return @{pipe=[IO.MemoryStream]::new()} }

$original = @{
    updateCheck='unset'; autoDownload=$false; connectOnStart=$false; keepRunning=$false
    presetUpdates=$false; muteNotifications=$false; skippedVersion=''
    lastUpdateCheck=''; lastUpdateSuccess=''; updateFailureCount=0; updateRetryAfter=''
}
$mock = @{settings=$original.Clone(); profiles=@(); policies=@(); list=$null; loseReply=$false}
function Invoke-State016($Channel, [string]$Method, $Data=@{}) {
    switch ($Method) {
        'subscription.list' { return @() }
        'profile.list' { return $mock.profiles }
        'policy.list' { return $mock.policies }
        'settings.get' { return [pscustomobject]$mock.settings }
        'settings.set' { $mock.settings = $Data.Clone(); return }
        'policy.save' {
            $mock.policies = @(@{id='p'; name=$Data.name; mode=$Data.mode; listId='l'})
            return $mock.policies[0]
        }
        'policy.get' { return $mock.policies[0] }
        'rules.list.save' {
            $mock.list = @{id=$Data.id; rules=$Data.rules; version='v1'}
            return $mock.list
        }
        'rules.list.get' { return $mock.list }
        'profile.import' {
            if ($Data.content -cnotmatch '^vless://[a-f0-9-]{36}@192\.0\.2\.16:443#(lab016-[a-f0-9]{32})$') {
                throw 'unexpected test profile'
            }
            $mock.profiles = @(@{id='t'; name=$Matches[1]; server='192.0.2.16:443'; protocol='vless'})
            if ($mock.loseReply) { throw 'LOST_REPLY' }
            return @{profile=$mock.profiles[0]}
        }
        'profile.update' {
            $mock.profiles[0].policyId = $Data.policyId
            $mock.profiles[0].killSwitch = $Data.killSwitch
            return
        }
        'profile.delete' {
            if ($Data.id -cne 't') { throw 'foreign profile' }
            $mock.profiles = @()
            return
        }
        'policy.delete' {
            if ($Data.id -cne 'p' -or $mock.profiles.Count) { throw 'foreign or in-use policy' }
            $mock.policies = @()
            $mock.list = $null
            return
        }
        default { throw 'unexpected IPC method' }
    }
}

$fixture = New-Fixture016 'A'
Assert-Fails016 { Assert-Fixture016 'A' $fixture -Downloaded } 'SCHEDULE_MISSING'
$mock.settings.lastUpdateCheck = '2026-01-19T13:41:11.198747199Z'
$mock.settings.lastUpdateSuccess = '2026-01-19T13:41:12Z'
Assert-Fixture016 'A' $fixture -Downloaded
Assert-Fixture016 'B' $fixture -Downloaded
$mock.settings.lastUpdateSuccess = '2026-01-19T13:42:00Z'
Assert-Fails016 { Assert-Fixture016 'B' $fixture -Downloaded } 'SETTINGS_CHANGED'
$mock.settings.lastUpdateSuccess = $fixture.expected.lastUpdateSuccess
$mock.list.rules[0].value = '203.0.113.1'
Assert-Fails016 { Assert-Fixture016 'B' $fixture } 'RULE_CHANGED'
$mock.profiles[0].policyId = ''
Assert-Fails016 { Assert-Fixture016 'B' $fixture } 'PROFILE_CHANGED'
Remove-Fixture016 @('A','B') $fixture
Assert-Settings016 $mock.settings $original
$mock.loseReply = $true
Assert-Fails016 { New-Fixture016 'A' } 'LOST_REPLY'
Assert-Settings016 $mock.settings $original
if ($mock.profiles.Count -or $mock.policies.Count -or $mock.list) { throw 'fixtures left behind' }
Write-Host 'PASS 016 service timeout, persistence, schedule, changed data, cleanup and lost reply'
