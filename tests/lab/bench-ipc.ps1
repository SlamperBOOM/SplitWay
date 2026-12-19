# Installed guest checks and IPC adapted from run-011-client.ps1.
function Assert-Guest {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $PSVersionTable.PSVersion.Major -ne 5 -or
        $PSVersionTable.PSVersion.Minor -ne 1 -or !$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'GUEST'
    }
    $report.osBuild = $os.BuildNumber
    if (Get-Process splitway-ui -ErrorAction SilentlyContinue) { throw 'CLOSE_UI' }
    if (!(Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object InterfaceAlias -NotLike 'Splitway*')) { throw 'NO_ROUTE' }
    $script:stage = 'build'
    $meta = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    if ($meta.version -ne $kitVersion) { throw 'WRONG_KIT' }
    $script:servicePid = [int]$svc.ProcessId
    $exe = (Get-CimInstance Win32_Process -Filter "ProcessId=$servicePid" -OperationTimeoutSec 10).ExecutablePath
    if ([IO.Path]::GetFileName($exe) -ne 'splitway-svc.exe' -or $svc.PathName -ne ('"{0}" run' -f $exe)) { throw 'PATH' }
    if ($exe -ne "$env:ProgramFiles\Splitway\splitway-svc.exe") { throw 'PATH' }
    $folder = [IO.Path]::GetDirectoryName($exe)
    $files = @{serviceSha256=$exe;uiSha256="$folder\splitway-ui.exe";coreSha256="$folder\engines\sing-box\splitway-core.exe"}
    foreach ($key in $files.Keys) {
        $digest = (Get-FileHash -LiteralPath $files[$key] -Algorithm SHA256).Hash
        if (!$digest -or $meta.$key -ne $digest) { throw 'BUILD' }
        $report.build[$key] = $digest
    }
    Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class Splitway011Pipe {
    [DllImport("kernel32.dll", SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(SafePipeHandle pipe, out int pid);
}
'@
}
function Open-Channel {
    $script:pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway',[IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    $pipe.Connect(15000)
    $server = 0
    if (![Splitway011Pipe]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
        $server -ne $servicePid) { $pipe.Dispose(); $script:pipe=$null; throw 'PIPE_OWNER' }
    $utf8 = [Text.UTF8Encoding]::new($false)
    $script:writer = [IO.StreamWriter]::new($pipe,$utf8,1024,$true)
    $writer.AutoFlush = $true
    $script:reader = [IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
    $clientVersion = '1.2.15-lab.bench'
    $hello = Invoke-Rpc 'hello' @{clientVersion=$clientVersion}
    if ($hello.protocol -ne 1 -or $hello.serviceVersion -notmatch '^[a-zA-Z0-9._+-]{1,60}$') { throw 'HELLO' }
    if ($expectedVersion -and $hello.serviceVersion -ne $expectedVersion) { throw 'VERSION' }
    $report.build.version = $hello.serviceVersion
}
function Invoke-Rpc([string]$Method,$Params=@{}) {
    $script:operation = $Method
    $request = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method; params=$Params}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $limit = if ($Method -eq 'session.disconnect') { 35000 } else { 12000 }
    try {
        $send = $writer.WriteLineAsync(($request | ConvertTo-Json -Depth 8 -Compress))
        if (!$send.Wait(5000)) { throw 'WRITE_TIMEOUT' }
        do {
            $ms = [int]($limit - $timer.ElapsedMilliseconds)
            if ($ms -le 0) { throw 'RPC_TIMEOUT' }
            $line = $reader.ReadLineAsync()
            if (!$line.Wait($ms) -or !$line.Result) { throw 'READ_TIMEOUT' }
            $msg = $line.Result | ConvertFrom-Json
            if ($msg.event) { continue }
        } until ($msg.id -eq $request.id)
    } catch { $pipe.Dispose(); $script:pipe=$null; throw 'CHANNEL' }
    if ($msg.error -or $msg.v -ne 1) {
        if ($msg.error.code -cmatch '^[A-Z_]{2,40}$') { $report.rpcCode=$msg.error.code }
        throw 'RPC_REJECTED'
    }
    $script:operation = ''
    return $msg.result
}
function Get-Session {
    $s = Invoke-Rpc 'session.status'
    if ($s.state -cnotin 'Connected','Connecting','Disconnected','Failed','Reconnecting') { throw 'STATE' }
    $script:state = $s.state
    if ($state -ne 'Disconnected' -and (!$owned -or $owned -ne $s.profileId)) { throw 'FOREIGN_SESSION' }
    return $s
}
function Disconnect-Test {
    if (!$owned) { return }
    if ((Get-Session).state -ne 'Disconnected') { $null = Invoke-Rpc 'session.disconnect' }
    $s = Get-Session
    if ($s.state -ne 'Disconnected' -or $s.trafficEpoch -or $s.trafficState -eq 'available') { throw 'DISCONNECT' }
    $script:owned = ''
}
