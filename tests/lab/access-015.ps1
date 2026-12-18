# Local read-only probe. No credentials, names, URLs or reply bodies leave the child.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$ExpectedSid,
    [Parameter(Mandatory)][int]$ServicePid,
    [Parameter(Mandatory)][guid]$SubscriptionId,
    [Parameter(Mandatory)][guid]$ProfileId,
    [switch]$Administrator
)
$ErrorActionPreference = 'Stop'

function Check-Denial($Reply) {
    if ($Reply.v -ne 1 -or $null -ne $Reply.result) { throw 'UNEXPECTED_DATA' }
    if ($null -ne $Reply.error.data -or
        (ConvertTo-Json -InputObject $Reply -Depth 10 -Compress) -match '(?:https?|vless|vmess|trojan|ss|hy2|hysteria2)://') {
        throw 'UNEXPECTED_DATA'
    }
    if ($Reply.error.code -cne 'INSUFFICIENT_RIGHTS') { throw 'UNEXPECTED_REPLY' }
}

function Read-ProbeReply([string]$Method,$Data) {
    $request = @{v=1;id=[guid]::NewGuid().ToString('N');method=$Method;params=$Data}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $send = $writer.WriteLineAsync(($request | ConvertTo-Json -Depth 4 -Compress))
    if (!$send.Wait(3000)) { throw 'WRITE_TIMEOUT' }
    do {
        $remaining = 6000 - [int]$timer.ElapsedMilliseconds
        if ($remaining -le 0) { throw 'TIMEOUT' }
        $read = $reader.ReadLineAsync()
        if (!$read.Wait($remaining) -or !$read.Result) { throw 'READ_TIMEOUT' }
        $reply = $read.Result | ConvertFrom-Json
    } until ($reply.id -ceq $request.id)
    return $reply
}

$exitCode = 10
$pipe = $null
$probeTemp = $null
try {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = [Security.Principal.WindowsPrincipal]::new($identity)
    if ($identity.User.Value -ne $ExpectedSid -or
        $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -ne [bool]$Administrator) {
        throw 'IDENTITY'
    }
    $exitCode = 11
    if (!$Administrator) {
        # CreateProcessWithLogonW may inherit the administrator's inaccessible TEMP.
        $tempPath = [IO.Path]::Combine($env:SystemRoot,'Temp','SW015-'+[guid]::NewGuid().ToString('N'))
        $probeTemp = [IO.Directory]::CreateDirectory($tempPath).FullName
        $env:TEMP = $env:TMP = $probeTemp
    }
    Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class Splitway015Pipe {
    [DllImport("kernel32.dll", SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(SafePipeHandle pipe, out int pid);
}
'@
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    $pipe.Connect(5000)
    $server = 0
    if (![Splitway015Pipe]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
        $server -ne $ServicePid) { throw 'PIPE_OWNER' }
    $utf8 = [Text.UTF8Encoding]::new($false)
    $writer = [IO.StreamWriter]::new($pipe,$utf8,1024,$true)
    $writer.AutoFlush = $true
    $reader = [IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
    $exitCode = 12
    $hello = Read-ProbeReply 'hello' @{clientVersion='1.2.16-lab.015'}
    if ($hello.error -or $hello.result.serviceVersion -cne '1.2.16' -or $hello.result.protocol -ne 1) { throw 'VERSION' }
    $exitCode = 13
    $list = Read-ProbeReply 'subscription.list' @{}
    $selected = @($list.result | Where-Object { $_.id -eq $SubscriptionId.ToString() })
    if ($list.error -or $selected.Count -ne 1 -or $ProfileId.ToString() -notin $selected[0].profileIds -or
        $selected[0].url -or $selected[0].urlRef) { throw 'INVALID_TARGET' }

    # Wrong permissions must win over the deliberately stale, well-formed revision.
    $exitCode = 20
    foreach ($member in $false,$true) {
        $params = @{subscriptionId=$SubscriptionId.ToString()}
        if ($member) { $params.profileId = $ProfileId.ToString() }
        Check-Denial (Read-ProbeReply 'share.describe' $params)
        $exitCode++
        Check-Denial (Read-ProbeReply 'share.preview' $params)
        $exitCode++
        $params.revision = 'a' * 64
        Check-Denial (Read-ProbeReply 'share.export' $params)
        $exitCode++
    }
    $exitCode = 0
} catch {
    # Never print a caught exception. Even a failed JSON conversion may quote a secret.
} finally {
    if ($pipe) { $pipe.Dispose() }
    if ($probeTemp) {
        try { [IO.Directory]::Delete($probeTemp,$true) } catch { $exitCode = 30 }
    }
}
exit $exitCode
