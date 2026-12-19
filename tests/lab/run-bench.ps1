param([switch]$VM,[string]$LabRoot,[string]$TunnelIP='10.8.0.1',
    [ValidateRange(1,10)][int]$Rounds=3,[ValidateRange(5,60)][int]$Seconds=20,
    [ValidateRange(0,2147483647)][int]$ServerId=0,
    [ValidateSet('Both','Iperf','Speedtest')][string]$Suite='Both')
$ErrorActionPreference='Stop'
. "$PSScriptRoot\bench-data.ps1"
. "$PSScriptRoot\bench-ipc.ps1"
$id=[datetime]::UtcNow.ToString('yyyyMMddTHHmmssZ')+'-'+[guid]::NewGuid().ToString('N').Substring(0,8)
$out=(New-Item -ItemType Directory -Path "$PSScriptRoot\runs\$id" -Force).FullName
$report=[ordered]@{id=$id;mode='installed, Connect service vs SplitWay default';suite=$Suite
    rounds=$Rounds;seconds=$Seconds;build=@{};serverId=$ServerId;rows=@();commands=@()
    excluded='IPv6, split rules, install, DCO/MTU parity, UDP';status='fail';cleanup=@()}
function Save-Report {
    $report | ConvertTo-Json -Depth 7 | Set-Content -LiteralPath "$out\report.json" -Encoding UTF8
}
function Log([string]$Message) {
    Write-Host "$stage $Message"
    Add-Content -LiteralPath "$out\$stage.log" -Value "$(Get-Date -Format o) $Message"
}
function Invoke-Tool($Exe,[string]$Options,[int]$Timeout=30) {
    $p=[Diagnostics.Process]::new()
    $p.StartInfo.FileName=$Exe
    $p.StartInfo.WorkingDirectory=Split-Path $Exe
    $p.StartInfo.Arguments=$Options
    $p.StartInfo.UseShellExecute=$false
    $p.StartInfo.CreateNoWindow=$true
    $p.StartInfo.RedirectStandardInput=$true
    $p.StartInfo.RedirectStandardOutput=$true
    $p.StartInfo.RedirectStandardError=$true
    $entry=@{stage=$stage;tool=[IO.Path]::GetFileName($Exe);action=($Options -split ' ')[0];exit=$null}
    $report.commands+=$entry
    try {
        $null=$p.Start()
        $p.StandardInput.Close()
        $stdout=$p.StandardOutput.ReadToEndAsync()
        $stderr=$p.StandardError.ReadToEndAsync()
        if (!$p.WaitForExit($Timeout*1000)) {
            $p.Kill()
            $null=$p.WaitForExit(5000)
            throw 'TOOL_TIMEOUT'
        }
        $entry.exit=$p.ExitCode
        if ($entry.exit -ne 0) { throw 'TOOL_EXIT' }
        if (!$stdout.Wait(3000)) { throw 'TOOL_OUTPUT' }
        if ($Exe -ne $connector) { return ($stdout.Result | ConvertFrom-Json) }
    } finally { $p.Dispose() }
}
function Source([string]$Destination) {
    $ip=@(Find-NetRoute -RemoteIPAddress $Destination | Where-Object IPAddress)
    if ($ip.Count -ne 1) { throw 'NO_ROUTE' }
    $ip[0].IPAddress
}
function Wait-Path([bool]$Active) {
    $until=(Get-Date).AddSeconds(65)
    do {
        $src=Source '1.1.1.1'
        $other=Source '200.1.1.1'
        if (!$Active -and $src -eq $direct -and $other -eq $direct -and (Source $TunnelIP) -eq $direct) { return }
        if ($Active -and $src -ne $direct -and $src -eq $other -and $src -eq (Source $TunnelIP)) {
            if (!$owned -or (Get-Session).state -eq 'Connected') { return $src }
        }
        Start-Sleep -Seconds 1
    } while ((Get-Date) -lt $until)
    throw 'ROUTE_TIMEOUT'
}
function Add-Value($Metric,[double]$Value) {
    $report.rows+=[pscustomobject]@{client=$client;round=$round;metric=$Metric;value=$Value}
    Log "$Metric $Value"
    Save-Report
}
function Measure-Client($LocalIP) {
    Start-Sleep -Seconds 4
    if ($Suite -ne 'Speedtest' -and $client -ne 'Direct') {
        foreach ($n in 1,8) {
            foreach ($rev in $false,$true) {
                $direction=if ($rev) {'down'} else {'up'}
                Log "iperf $n $direction"
                $opts="-c $TunnelIP -B $LocalIP -t $Seconds -P $n -J"
                if ($rev) { $opts+=' -R' }
                $data=Invoke-Tool $iperf $opts ($Seconds+35)
                Add-Value "iperf-$n-$direction-Mbps" (Read-Iperf $data $LocalIP $TunnelIP $n $rev $Seconds)
            }
        }
    }
    if ($Suite -ne 'Iperf') {
        Log 'Ookla'
        $opts="--format=json --progress=no --ip=$LocalIP"
        if ($report.serverId) { $opts+=" --server-id=$($report.serverId)" }
        $data=Invoke-Tool $speed $opts 150
        $result=Read-Speed $data $report.serverId
        $report.serverId=[int]$data.server.id
        if ($data.interface.internalIp -ne $LocalIP) { throw 'WRONG_PATH' }
        $external=$data.interface.externalIp
        if ($client -eq 'Direct') { $script:baseline=$external }
        elseif ($external -eq $baseline -or ($vpnExit -and $external -ne $vpnExit)) { throw 'EXIT_MISMATCH' }
        else { $script:vpnExit=$external }
        foreach ($key in 'downMbps','upMbps','pingMs') { Add-Value "ookla-$key" $result.$key }
    }
    if ((Source '1.1.1.1') -ne $LocalIP -or (Source $TunnelIP) -ne $LocalIP) { throw 'PATH_CHANGED' }
    if ($owned -and (Get-Session).state -ne 'Connected') { throw 'SESSION_LOST' }
}

function Stop-Client {
    if ($started) {
        Invoke-Tool $connector 'stop'
        $script:started=$false
    }
    if ($owned) {
        if (!$pipe) { Open-Channel }
        Disconnect-Test
    }
    Wait-Path $false
    Log 'direct route restored'
}
function Cleanup([string]$Name,[scriptblock]$Action) {
    try { & $Action; $report.cleanup+="$Name OK" }
    catch { $report.cleanup+="$Name FAILED"; $report.status='fail' }
}
$stage='preflight'
$kitVersion=$expectedVersion='1.2.15'
$connector="$env:ProgramFiles\OpenVPN Connect\ovpnconnector.exe"
$iperf='C:\Bench\iperf3.exe'
$speed='C:\Bench\speedtest.exe'
$work="$env:ProgramFiles\SplitwayBench-$id"
try {
    Save-Report
    Log 'checking VM'
    if (!$VM -or $TunnelIP -notmatch '^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)' -or
        ([ipaddress]$TunnelIP).IPAddressToString -ne $TunnelIP) { throw 'VM_OR_PRIVATE_IPV4' }
    $svc=Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 10
    if (!$svc.ProcessId) { throw 'SERVICE' }
    Assert-Guest
    if ((Get-Process OpenVPNConnect,ovpnconnector -ErrorAction SilentlyContinue) -or
        (Get-CimInstance Win32_Service -OperationTimeoutSec 10 | Where-Object PathName -Match 'ovpnconnector\.exe')) { throw 'CONNECT_BUSY' }
    $tools=@($connector,"$env:ProgramFiles\Splitway\engines\openvpn\openvpn.exe",$PSCommandPath)
    if ($Suite -ne 'Speedtest') { $tools+=$iperf }
    if ($Suite -ne 'Iperf') { $tools+=$speed }
    foreach ($tool in $tools) {
        $file=Get-Item -LiteralPath $tool
        $report.build[$file.Name]=@{sha256=(Get-FileHash $tool).Hash;version=$file.VersionInfo.ProductVersion}
    }
    $profiles=@(Get-ChildItem -LiteralPath $LabRoot -Filter '*.ovpn' -File)
    if ($profiles.Count -ne 1) { throw 'ONE_OVPN_REQUIRED' }
    $direct=Source '1.1.1.1'
    Wait-Path $false
    Open-Channel
    if ((Get-Session).state -ne 'Disconnected') { throw 'BUSY' }
    $original=@(Invoke-Rpc 'profile.list' | ForEach-Object { $_.id } | Sort-Object)
    $stage='prepare'
    $null=New-Item -ItemType Directory -Path $work
    $made=$true
    $acl=Get-Acl $work
    $acl.SetAccessRuleProtection($true,$false)
    foreach ($sid in 'S-1-5-18','S-1-5-32-544') {
        $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
            [Security.Principal.SecurityIdentifier]::new($sid),'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
    }
    Set-Acl $work $acl
    Copy-Item -LiteralPath $profiles[0].FullName -Destination "$work\test.ovpn"
    $content=[IO.File]::ReadAllText("$work\test.ovpn")
    if ([regex]::Matches($content,'(?m)^\s*remote\s+').Count -ne 1) { throw 'ONE_REMOTE_REQUIRED' }
    $importAttempt=$true
    $imported=(Invoke-Rpc 'profile.import' @{content=$content;sourceName="bench-$id.ovpn"}).profile
    if (!$imported.id -or $imported.id -in $original) { throw 'IMPORT' }
    $importId=$imported.id
    Invoke-Tool $connector 'install'
    $installed=$true
    Invoke-Tool $connector ('set-config profile "'+$work+'\test.ovpn"')
    Invoke-Tool $connector ('set-config log "'+$work+'\connect.log"')
    Log 'prepared'
    Invoke-Rounds
    $report.status='pass'
} catch {
    $reason=$_.Exception.Message
    if ($reason -cnotmatch '^[A-Z_]+$') { $reason='EXECUTION' }
    $report.failure=@{stage=$stage;reason=$reason;line=$_.InvocationInfo.ScriptLineNumber;operation=$operation}
    if ($reason -like 'MISSING_*') { $report.status='incomplete' }
    Write-Warning "$stage $reason"
} finally {
    $stage='cleanup'
    if ($started -or $owned) { Cleanup 'disconnect' { Stop-Client } }
    if ($installed) { Cleanup 'connector' {
        Invoke-Tool $connector 'remove'
        if (Get-CimInstance Win32_Service -OperationTimeoutSec 10 | Where-Object PathName -Match 'ovpnconnector\.exe') { throw 'SERVICE_LEFT' }
    } }
    if ($importAttempt) { Cleanup 'profiles' {
        if (!$pipe) { Open-Channel }
        if ($importId) { $null=Invoke-Rpc 'profile.delete' @{id=$importId} }
        $after=@(Invoke-Rpc 'profile.list' | ForEach-Object { $_.id } | Sort-Object)
        if (($after -join ',') -ne ($original -join ',') -or (Get-Session).state -ne 'Disconnected') { throw 'RESTORE' }
        Wait-Path $false
    } }
    if ($pipe) { $pipe.Dispose() }
    if ($made) { Cleanup 'files' {
        foreach ($name in 'test.ovpn','connect.log') {
            if (Test-Path -LiteralPath "$work\$name") { Remove-Item -LiteralPath "$work\$name" -Force }
        }
        [IO.Directory]::Delete($work)
    } }
    $report.summary=@(Get-Summary $report.rows)
    Save-Report
    Log "$($report.status) $($report.cleanup)"
    $report.summary | Format-Table
    Write-Host "$out\report.json"
}
if ($report.status -eq 'pass') { exit 0 }
if ($report.status -eq 'incomplete') { exit 2 }
exit 1
