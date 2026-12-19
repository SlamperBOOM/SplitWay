$ErrorActionPreference='Stop'
if ($PSVersionTable.PSVersion.ToString() -notlike '5.1.*') { throw 'Use Windows PowerShell' }
foreach ($scriptName in 'run-bench','bench-ipc','bench-data','test-bench') {
    $errors=$null
    $null=[Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\$scriptName.ps1",[ref]$null,[ref]$errors)
    if ($errors) { throw "$errors" }
}
. "$PSScriptRoot\bench-data.ps1"
function Expect-Error($Expected,$Action) {
    try { & $Action } catch { if ($_.Exception.Message -eq $Expected) { return }; throw }
    throw "Expected $Expected"
}
$ookla='{"type":"result","server":{"id":17},"interface":{"internalIp":"a","externalIp":"b"},"ping":{"latency":4},"download":{"bandwidth":12500000},"upload":{"bandwidth":125000}}' | ConvertFrom-Json
$s=Read-Speed $ookla 17
if ($s.downMbps -ne 100 -or $s.upMbps -ne 1) { throw 'units' }
Expect-Error SERVER_CHANGED { Read-Speed $ookla 99 }
Expect-Error MISSING_SPEED { Read-Speed @{} 0 }
$test='{"start":{"connected":[{"local_host":"a","remote_host":"b"}],"test_start":{"reverse":1}},"end":{"sum_received":{"seconds":20,"bits_per_second":123000000}}}' | ConvertFrom-Json
if ((Read-Iperf $test a b 1 $true 20) -ne 123) { throw 'iperf units' }
Expect-Error WRONG_PATH { Read-Iperf $test x b 1 $true 20 }
Expect-Error MISSING_IPERF { Read-Iperf $test a b 8 $true 20 }
Expect-Error DIRECTION { Read-Iperf $test a b 1 $false 20 }
$rows=@(9,4,1,6 | ForEach-Object { [pscustomobject]@{client='a';metric='b';value=$_} })
if ((Get-Summary $rows).median -ne 5 -or (Get-Summary $rows[0..2]).median -ne 4) { throw 'median' }
function Log {}
function Get-Session { @{state='Disconnected'} }
function Invoke-Tool { if (!$started) { throw 'start' } }
function Invoke-Rpc { if ($owned -ne 'test') { throw 'ownership' } }
function Wait-Path { 'vpn' }
function Measure-Client {
    $script:seen+=$stage
    if ($stage -eq $fault) { throw 'SIMULATED' }
}
function Stop-Client { $script:owned=''; $script:started=$false }
$importId='test'
$Rounds=2
$Suite='Both'
$seen=@()
Invoke-Rounds
if (($seen -join ',') -ne 'Direct,1-Connect,1-SplitWay,2-SplitWay,2-Connect' -or $owned -or $started) { throw 'order' }
$fault='1-SplitWay'
Expect-Error SIMULATED { Invoke-Rounds }
if ($owned -ne 'test' -or $started) { throw 'lost cleanup ownership' }
Write-Host "PASS $($PSVersionTable.PSVersion)"
