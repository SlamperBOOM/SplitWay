# Windows PowerShell 5.1, elevated, disposable guest. Source proof only (T001).
[CmdletBinding()]
param(
    [switch]$VM,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-fA-F]{64}$')][string]$CoreSha256
)
$ErrorActionPreference = 'Stop'
if (!$VM) { throw 'Run only in a disposable Windows 11 Hyper-V guest with -VM' }
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = [IO.Path]::Combine($PSScriptRoot, 'runs', $id)
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{
    run=$id; mode='VM'; suite='011-source'; revision=3; scope='IPv4 loopback, two direct outbounds'
    excluded=@('IPv6','TUN and interface captures','VPN protocols','service and GUI')
    expectedSha256=$CoreSha256; checks=@(); result='incomplete'
}

function Get-RunCode([int[]]$codes) {
    if ($codes -contains 1) { return 1 }
    if (!$codes.Count -or $codes -contains 2) { return 2 }
    return 0
}

function Record-Step([string]$name, [int]$code, $evidence) {
    $entry = [ordered]@{ name=$name; exitCode=$code; evidence=$evidence }
    $report.checks += $entry
    [IO.File]::WriteAllText([IO.Path]::Combine($out, "$name.log"), ($entry | ConvertTo-Json -Compress))
    Write-Host "$name $code"
}

function New-CoreConfig([int[]]$ports, [int]$target, [int]$sweepPort) {
    $cfg = @{
        log=@{ disabled=$true }
        inbounds=@(); outbounds=@(); route=@{ rules=@() }
        experimental=@{ v2ray_api=@{
            listen='splitway-stdio'; stats=@{ enabled=$true; outbounds=@('vpn','bypass') }
        }}
    }
    # A new source makes direct's UDP cache evict expired entries. Discard
    # only these two control datagrams before tracking or opening an outbound.
    $cfg.route.rules += @{
        network='udp'; source_ip_cidr=@('127.0.0.1/32'); source_port=@($sweepPort)
        action='reject'; method='drop'
    }
    foreach ($tag in 'vpn','bypass') {
        $cfg.inbounds += @{
            type='direct'; tag="$tag-in"; listen='127.0.0.1'; listen_port=$ports[$cfg.inbounds.Count]
            override_address='127.0.0.1'; override_port=$target; udp_timeout='1s'
        }
        $cfg.outbounds += @{ type='direct'; tag=$tag }
        $cfg.route.rules += @{ inbound=@("$tag-in"); action='route'; outbound=$tag; udp_timeout='1s' }
    }
    return ($cfg | ConvertTo-Json -Depth 8 -Compress)
}

# Only reply fields that matched this request may be written to the report.
function Get-CounterCheck([string]$line, [string]$ticket, [string]$expected) {
    if (!$line) { return @{ code=2; expected=$expected } }
    if ($line -cnotmatch "^SWSTATS/1 $ticket ([0-9]+ [0-9]+ [0-9]+ [0-9]+)$") {
        return @{ code=1; error='malformed or mismatched reply' }
    }
    return @{ code=[int]($Matches[1] -cne $expected); expected=$expected; actual=$Matches[1] }
}

function Measure-Counters([string]$name) {
    $script:stage = $name
    $ticket = [guid]::NewGuid().ToString('N')
    $core.StandardInput.WriteLine("SWSTATS/1 $ticket")
    $core.StandardInput.Flush()
    $read = $core.StandardOutput.ReadLineAsync()
    $line = if ($read.Wait(5000)) { $read.Result }
    if ($core.HasExited) { throw 'Core exited' }
    $check = Get-CounterCheck $line $ticket ($totals -join ' ')
    Record-Step $name $check.code $check
    if ($check.code) { throw 'Recorded' }
}

# MSFT_NetTCPConnection state 2 is LISTEN. No extra TCP listener may exist.
# Wait out the outgoing UDP sockets before claiming that short flows ended.
function Get-ListenerCheck([int[]]$ports, $tcp, $udp) {
    $listen = @($tcp | Where-Object { $_.State -eq 2 })
    foreach ($socket in $listen) {
        if ($socket.LocalAddress -ne '127.0.0.1' -or $socket.LocalPort -notin $ports) { return 1 }
    }
    foreach ($port in $ports) {
        if ($port -notin $listen.LocalPort -or $port -notin $udp.LocalPort) { return 2 }
    }
    if ($tcp.Count -ne 2 -or $udp.Count -ne 2) { return 2 }
    foreach ($socket in $udp) { if ($socket.LocalAddress -ne '127.0.0.1') { return 1 } }
    return 0
}

function Wait-Listeners([string]$name) {
    $script:stage = $name
    $query = @{ Namespace='root/StandardCimv2'; Filter="OwningProcess = $($core.Id)"; OperationTimeoutSec=5 }
    $deadline = [datetime]::UtcNow.AddSeconds(12)
    do {
        # Closed and TIME_WAIT have no active application flow.
        $tcp = @(Get-CimInstance @query -ClassName MSFT_NetTCPConnection | Where-Object { $_.State -notin 1,11 })
        $udp = @(Get-CimInstance @query -ClassName MSFT_NetUDPEndpoint)
        if ($core.HasExited) { throw 'Core exited' }
        $code = Get-ListenerCheck $ports $tcp $udp
        if ($code -ne 2) { break }
        Start-Sleep -Milliseconds 200
    } while ([datetime]::UtcNow -lt $deadline)
    Record-Step $name $code @{ tcp=$tcp.Count; udp=$udp.Count }
    # Missing closure evidence still yields exit 2. Run the independent
    # account check even if the VM cannot confirm all sockets were closed.
    if ($code -eq 1 -or ($code -eq 2 -and $name -ne 'flows-closed')) { throw 'Recorded' }
}

function Read-Exact($stream, [int]$size) {
    $bytes = [byte[]]::new($size)
    $pos = 0
    while ($pos -lt $size) {
        $n = $stream.Read($bytes, $pos, $size-$pos)
        if (!$n) { throw 'Short read' }
        $pos += $n
    }
    return ,$bytes
}

# One asymmetric exchange. Confirm the full request and reply independently of Stats.
function Send-Flow([string]$name, [int]$index, [int]$up, [int]$down, [switch]$Datagram) {
    $script:stage = $name
    $request = [byte[]]::new($up)
    $reply = [byte[]]::new($down)
    $rng.NextBytes($request)
    $rng.NextBytes($reply)
    $port = $ports[$index]
    if ($Datagram) {
        $client = [Net.Sockets.UdpClient]::new()
        try {
            $client.Client.ReceiveTimeout = 4000
            $client.Connect($ip,$port)
            [void]$client.Send($request,$up)
            $peer = [Net.IPEndPoint]::new($ip,0)
            $received = $echoUdp.Receive([ref]$peer)
            [void]$echoUdp.Send($reply,$down,$peer)
            $returned = $client.Receive([ref]$peer)
        } finally { $client.Close() }
    } else {
        $client = [Net.Sockets.TcpClient]::new()
        $peer = $null
        try {
            $client.ReceiveTimeout = $client.SendTimeout = 4000
            if (!$client.ConnectAsync($ip,$port).Wait(4000)) { throw 'Connect timeout' }
            $client.GetStream().Write($request,0,$up)
            $accept = $echoTcp.AcceptTcpClientAsync()
            if (!$accept.Wait(4000)) { throw 'Accept timeout' }
            $peer = $accept.Result
            $peer.ReceiveTimeout = $peer.SendTimeout = 4000
            $received = Read-Exact $peer.GetStream() $up
            $peer.GetStream().Write($reply,0,$down)
            $returned = Read-Exact $client.GetStream() $down
        } finally {
            if ($peer) { $peer.Close() }
            $client.Close()
        }
    }
    if ([Convert]::ToBase64String($request) -cne [Convert]::ToBase64String($received) -or
        [Convert]::ToBase64String($reply) -cne [Convert]::ToBase64String($returned)) { throw 'Transfer mismatch' }
    $totals[2*$index] += $up
    $totals[2*$index+1] += $down
    Record-Step $name 0 @{ up=$up; down=$down }
}

# Compile in the original account. The temporary account needs no PowerShell
# session, profile or compiler. Only ERROR_ACCESS_DENIED on both PIDs passes.
function New-AccessProbe([string]$path) {
    $source = @'
using System;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Security.Principal;

public static class AccessProbe {
    [DllImport("kernel32.dll", SetLastError=true)]
    private static extern IntPtr OpenProcess(int access, bool inherit, int id);
    [DllImport("kernel32.dll")]
    private static extern bool CloseHandle(IntPtr handle);

    private static int Check(int id) {
        const int PROCESS_DUP_HANDLE = 0x0040;
        IntPtr handle = OpenProcess(PROCESS_DUP_HANDLE, false, id);
        if (handle == IntPtr.Zero) return Marshal.GetLastWin32Error();
        CloseHandle(handle);
        return 0;
    }

    public static int Main(string[] args) {
        try {
            int parent, engine;
            if (args.Length != 3 || !int.TryParse(args[1], out parent) ||
                !int.TryParse(args[2], out engine) || parent <= 0 || engine <= 0) return 20;
            using (WindowsIdentity identity = WindowsIdentity.GetCurrent()) {
                if (identity.User.Value != args[0]) return 21;
                if (new WindowsPrincipal(identity).IsInRole(WindowsBuiltInRole.Administrator)) return 22;
            }
            if (Check(Process.GetCurrentProcess().Id) != 0) return 28;
            int first = Check(parent);
            int second = Check(engine);
            if (first == 0) return 23;
            if (second == 0) return 24;
            if (first != 5) return 26;
            if (second != 5) return 27;
            return 25;
        } catch (Exception) { return 29; }
    }
}
'@
    Add-Type -TypeDefinition $source -Language CSharp -OutputAssembly $path -OutputType ConsoleApplication
}

function Get-ProbeResult([int]$code) {
    switch ($code) {
        20 { 'invalid-arguments' }
        21 { 'wrong-identity' }
        22 { 'unexpected-administrator' }
        23 { 'parent-access-granted' }
        24 { 'engine-access-granted' }
        25 { 'denied-both' }
        26 { 'parent-query-error' }
        27 { 'engine-query-error' }
        28 { 'self-check-failed' }
        29 { 'probe-exception' }
        default { 'unexpected-exit' }
    }
}

function Test-ForeignAccess {
    $script:stage = 'foreign-user'
    $dir = [IO.Path]::Combine($env:ProgramData, "SplitWay-$id")
    $file = [IO.Path]::Combine($dir, 'access.exe')
    $name = 'SW011_' + [guid]::NewGuid().ToString('N').Substring(0,10)
    $key = ConvertTo-SecureString ('Sw5!' + [guid]::NewGuid().ToString('N')) -AsPlainText -Force
    $user = $child = $null
    $created = $false
    $report.probeCleanup = @()
    try {
        $report.probeStage = 'create-user'
        $user = New-LocalUser -Name $name -Password $key -AccountExpires (Get-Date).AddHours(1)
        $users = [Security.Principal.SecurityIdentifier]::new('S-1-5-32-545')
        if (!(Get-LocalGroupMember -SID $users | Where-Object { $_.SID -eq $user.SID })) {
            Add-LocalGroupMember -SID $users -Member $user
        }
        $report.probeStage = 'prepare-directory'
        if ([IO.Directory]::Exists($dir)) { throw 'Probe directory in use' }
        $acl = [Security.AccessControl.DirectorySecurity]::new()
        $acl.SetSecurityDescriptorSddlForm(
            "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;$($user.SID.Value))")
        [void][IO.Directory]::CreateDirectory($dir, $acl)
        $created = $true
        $report.probeStage = 'compile'
        New-AccessProbe $file
        $report.probeStage = 'start'
        $start = [Diagnostics.ProcessStartInfo]::new($file, "$($user.SID.Value) $PID $($core.Id)")
        $start.WorkingDirectory = $dir
        $start.UseShellExecute = $false
        $start.UserName = $name
        $start.Domain = $env:COMPUTERNAME
        $start.Password = $key
        $child = [Diagnostics.Process]::Start($start)
        $report.probeStage = 'wait'
        if (!$child.WaitForExit(30000)) { throw 'Probe timeout' }
        $report.probeExit = $child.ExitCode
        $report.probeStage = Get-ProbeResult $child.ExitCode
        if ($report.probeStage -ne 'denied-both' -or $core.HasExited) { throw 'Missing access denial' }
    } finally {
        if ($child) {
            try { Stop-OwnedProcess $child } catch { $report.probeCleanup += 'process' }
        }
        if ($created) {
            try {
                [IO.File]::Delete($file)
                [IO.Directory]::Delete($dir)
            } catch { $report.probeCleanup += 'directory' }
        }
        $key.Dispose()
        if ($user) {
            try { Remove-LocalUser -SID $user.SID -Confirm:$false } catch { $report.probeCleanup += 'user' }
        }
    }
    Record-Step $stage 0 @{ parentDenied=$true; coreDenied=$true; selfCheck=$true }
}

function Stop-OwnedProcess($process) {
    try {
        if (!$process.HasExited) {
            $process.Kill()
            if (!$process.WaitForExit(5000)) { throw 'Stop timeout' }
        }
    } finally { $process.Dispose() }
}

$stage = 'prerequisites'
$work = [IO.Path]::Combine($env:TEMP, "SW011-$id")
$core = $echoTcp = $echoUdp = $sweep = $null
$madeWork = $false
try {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 5
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 5
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or
        !$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'Requires an elevated standalone Windows 11 x64 Hyper-V guest'
    }
    $report.osBuild = $os.BuildNumber
    $source = [IO.Path]::Combine($LabRoot, 'run', '011', 'splitway-core.exe')
    [void](New-Item -ItemType Directory -Path $work)
    $madeWork = $true
    $exe = [IO.Path]::Combine($work, 'splitway-core.exe')
    [IO.File]::Copy($source, $exe)
    $report.sha256 = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
    if ($report.sha256 -ne $CoreSha256) { throw 'Wrong build' }
    Record-Step $stage 0 @{ hashMatched=$true }

    $stage = 'startup'
    $ip = [Net.IPAddress]::Loopback
    $rng = [Random]::new()
    $echoTcp = [Net.Sockets.TcpListener]::new($ip,0)
    $echoTcp.Start()
    $target = $echoTcp.LocalEndpoint.Port
    $echoUdp = [Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new($ip,$target))
    $echoUdp.Client.ReceiveTimeout = 4000
    $ports = @()
    $reservations = @()
    $reservedUdp = @()
    try {
        foreach ($index in 0,1) {
            $socket = [Net.Sockets.TcpListener]::new($ip,0)
            $reservations += $socket
            $socket.Start()
            $ports += $socket.LocalEndpoint.Port
            $reservedUdp += [Net.Sockets.UdpClient]::new($socket.LocalEndpoint)
        }
        # Keep this port bound so no measured flow can use the control rule.
        $sweep = [Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new($ip,0))
        $config = New-CoreConfig $ports $target $sweep.Client.LocalEndPoint.Port
        [IO.File]::WriteAllText([IO.Path]::Combine($work,'lab.json'), $config)
    } finally {
        foreach ($socket in $reservations) { $socket.Stop() }
        foreach ($socket in $reservedUdp) { $socket.Close() }
    }
    $start = [Diagnostics.ProcessStartInfo]::new($exe,'run -c lab.json --disable-color')
    $start.WorkingDirectory = $work
    $start.UseShellExecute = $false
    $start.RedirectStandardInput = $start.RedirectStandardOutput = $start.RedirectStandardError = $true
    $core = [Diagnostics.Process]::Start($start)
    $core.BeginErrorReadLine()
    $totals = @(0,0,0,0)
    Measure-Counters 'baseline'
    Wait-Listeners 'isolated'

    Send-Flow 'vpn-tcp' 0 701 907
    Measure-Counters 'vpn-tcp-total'
    Send-Flow 'bypass-tcp' 1 503 311
    Measure-Counters 'bypass-tcp-total'
    Send-Flow 'vpn-udp' 0 131 223 -Datagram
    Measure-Counters 'vpn-udp-total'
    Send-Flow 'bypass-udp' 1 101 73 -Datagram
    Measure-Counters 'bypass-udp-total'

    $gap = [Diagnostics.Stopwatch]::StartNew()
    Send-Flow 'gap-vpn-tcp' 0 4096 512
    Send-Flow 'gap-vpn-udp' 0 281 171 -Datagram
    Send-Flow 'gap-bypass-tcp' 1 881 1823
    Send-Flow 'gap-bypass-udp' 1 113 311 -Datagram
    Start-Sleep -Milliseconds 3200
    $report.gapMs = $gap.ElapsedMilliseconds
    Measure-Counters 'recovered'

    $stage = 'expire-udp'
    foreach ($port in $ports) {
        $endpoint = [Net.IPEndPoint]::new($ip,$port)
        if ($sweep.Send([byte[]]@(1),1,$endpoint) -ne 1) { throw 'Control datagram failed' }
    }
    Record-Step $stage 0 @{ sent=$ports.Count }
    Wait-Listeners 'flows-closed'
    Measure-Counters 'after-close'
    Start-Sleep -Seconds 1
    Measure-Counters 'idle'

    Test-ForeignAccess
    Measure-Counters 'after-denial'
} catch {
    if ($_.Exception.Message -ne 'Recorded') {
        $details = @{ category=$_.Exception.GetType().Name; line=$_.InvocationInfo.ScriptLineNumber }
        if ($stage -eq 'foreign-user') {
            $details.operation = $report.probeStage
            $details.probeExit = $report.probeExit
            $details.hresult = $_.Exception.GetBaseException().HResult
        }
        Record-Step $stage 1 $details
    }
} finally {
    $errors = @()
    if ($report.probeCleanup) { $errors += $report.probeCleanup }
    if ($core) { try { Stop-OwnedProcess $core } catch { $errors += 'core' } }
    if ($sweep) { try { $sweep.Close() } catch { $errors += 'sweep' } }
    if ($echoTcp) { try { $echoTcp.Stop() } catch { $errors += 'tcp' } }
    if ($echoUdp) { try { $echoUdp.Close() } catch { $errors += 'udp' } }
    if ($madeWork) {
        try {
            [IO.File]::Delete([IO.Path]::Combine($work,'lab.json'))
            [IO.File]::Delete([IO.Path]::Combine($work,'splitway-core.exe'))
            [IO.Directory]::Delete($work)
        } catch { $errors += 'work' }
    }
    if (!$report.checks.Count) { Record-Step 'evidence' 2 @{} }
    Record-Step 'cleanup' ([int]($errors.Count -gt 0)) @{ failed=$errors }
    $report.exitCode = Get-RunCode $report.checks.exitCode
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    $file = [IO.Path]::Combine($out,'report.json')
    [IO.File]::WriteAllText($file, ($report | ConvertTo-Json -Depth 6))
    Write-Host "$($report.result) $file"
}
exit $report.exitCode
