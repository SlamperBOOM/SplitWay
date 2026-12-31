# Windows PowerShell 5.1, clean disposable Windows 11 Hyper-V guest only.
[CmdletBinding()]
param([switch]$VM,[string]$LabRoot,[string]$InstallerPath)
$ErrorActionPreference='Stop'

function Record-Step([string]$Name,[int]$Code,$Evidence=@{}) {
    $report.steps+=@{name=$Name;code=$Code;evidence=$Evidence}
    "$Name $Code" | Add-Content -LiteralPath "$results\steps.log" -Encoding UTF8
}
function Test-RouteEvidence($Before,$After,$Answers) {
    if($After['1.0.0.1'] -gt 0){return 1}
    if(!$Before['1.1.1.1'] -or !$Before['1.0.0.1'] -or !$After['1.1.1.1'] -or !$Answers.direct -or !$Answers.tunnel -or !$Answers.preDirect -or !$Answers.preTunnel){return 2}
    if($Answers.direct -ne $Answers.preDirect -or $Answers.tunnel -eq $Answers.preTunnel){return 1}
    return 0
}
function Trace-Targets([string]$prefix){
    Start-Capture026 $cap $work
    try {
        $answers[$prefix+'Direct']=Ip '1.1.1.1'
        $answers[$prefix+'Tunnel']=Ip '1.0.0.1'
        Start-Sleep -Milliseconds 800
    } finally {
        $etl=$cap.etl
        Stop-Capture026 $cap
    }
    $pcap=$etl+'.pcapng'
    $outcome=Invoke-System026 'pktmon.exe' ('etl2pcap "{0}" -o "{1}"' -f $etl,$pcap) 60000
    if($outcome.exit -ne 0){throw 'CONVERT'}
    return (Destinations $pcap $sources).Destinations
}
function Assert-Build021($kit){
    $svc=Wait-ClientService
    $script:servicePid=[int]$svc.ProcessId
    $exe=(Get-CimInstance Win32_Process -Filter "ProcessId=$servicePid" -OperationTimeoutSec 10).ExecutablePath
    $folder="$env:ProgramFiles\Splitway"
    if($exe -ne "$folder\splitway-svc.exe" -or $svc.PathName -ne ('"{0}" run' -f $exe)){throw 'SERVICE_PATH'}
    $files=@{serviceSha256=$exe;uiSha256="$folder\splitway-ui.exe";coreSha256="$folder\engines\sing-box\splitway-core.exe"}
    foreach($key in $files.Keys){
        $h=(Get-FileHash -LiteralPath $files[$key]).Hash
        if(!$h -or $h -ne $kit.$key){throw 'BUILD'}
        $report.build[$key]=$h
    }
    Open-Channel
    if((Get-Session).state -ne 'Disconnected'){throw 'SESSION'}
}
function Test-ExpectedError($method,$params,$code){
    $report.rpcCode=''
    try { $null=Invoke-Rpc $method $params } catch {
        if($report.rpcCode -eq $code){$report.rpcCode='';return}
        throw
    }
    throw 'UNEXPECTED_SUCCESS'
}
function Wait-Connected021([int]$limit=45000){
    $clock=[Diagnostics.Stopwatch]::StartNew()
    do{
        $s=Get-Session
        if($s.state -eq 'Connected'){return}
        if($s.state -eq 'Failed'){throw 'VPN'}
        Start-Sleep -Milliseconds 300
    }while($clock.ElapsedMilliseconds -lt $limit)
    throw 'CONNECT_TIMEOUT'
}
function Assert-CleanGuest {
    # Never run the MSI's upgrade or taskkill actions on an existing client.
    if ([Diagnostics.Process]::GetProcessesByName('splitway-ui').Count -or
        [Diagnostics.Process]::GetProcessesByName('splitway-svc').Count) { throw 'CLIENT_RUNNING' }
    if ([IO.Directory]::Exists("$env:ProgramFiles\Splitway") -or
        (Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5)) {
        throw 'CLEAN_GUEST_REQUIRED'
    }
    foreach ($subkey in 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall',
        'SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall') {
        $base = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($subkey)
        if (!$base) { continue }
        try {
            foreach ($name in $base.GetSubKeyNames()) {
                $entry = $base.OpenSubKey($name)
                if (!$entry) { continue }
                try {
                    if ($entry.GetValue('DisplayName') -match '^(Splitway|CustomVPNClient)(\s|$)') {
                        throw 'CLEAN_GUEST_REQUIRED'
                    }
                } finally { $entry.Dispose() }
            }
        } finally { $base.Dispose() }
    }
}
function Assert-InstallerPath([string]$Path) {
    if ($Path -notmatch '^\\\\tsclient\\[A-Za-z]\\(?:[^\\/:*?"<>|\r\n]+\\)+SplitwaySetup\.exe$' -or
        [IO.Path]::GetFullPath($Path) -ne $Path) { throw 'INSTALLER_PATH' }
}
function Assert-Installer([string]$Product,[string]$Hash,$Kit) {
    $requiredVersion = "1.3.21"
    if ($Kit.version -ne $requiredVersion -or $Product -notin @($Kit.version, "$($Kit.version).0")) {
        throw 'INSTALLER_VERSION'
    }
    if ($Kit.installerSha256 -notmatch '^[0-9a-fA-F]{64}$' -or $Hash -ne $Kit.installerSha256) {
        throw 'INSTALLER_HASH'
    }
}
function Install-LabClient($Kit) {
    Assert-InstallerPath $InstallerPath
    Assert-CleanGuest
    $dir = [IO.Path]::Combine($env:SystemRoot,'Temp',"SplitwaySetup-$id")
    if ([IO.Directory]::Exists($dir) -or $dir -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    [void][IO.Directory]::CreateDirectory($dir,$acl)
    try {
        $exe = [IO.Path]::Combine($dir,'SplitwaySetup.exe')
        [IO.File]::Copy($InstallerPath,$exe,$false)
        $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe).ProductVersion
        $digest = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
        Assert-Installer $product $digest $Kit
        $report.build.installerSha256 = $digest
        $report.build.installerVersion = $product
        Write-Host "Installing SplitWay $product in the guest..."
        $setup = [Diagnostics.ProcessStartInfo]::new()
        $setup.FileName = $exe
        $setup.WorkingDirectory = $dir
        $setup.UseShellExecute = $false
        $setup.Arguments = '/quiet /norestart /log "' + $dir + '\setup.log"'
        $proc = [Diagnostics.Process]::Start($setup)
        try {
            if (!$proc.WaitForExit(600000)) {
                $proc.Kill()
                [void]$proc.WaitForExit(10000)
                throw 'SETUP_TIMEOUT_RESET_GUEST'
            }
            $report.installCode = $proc.ExitCode
            if ($proc.ExitCode -eq 3010) { throw 'SETUP_RESTART_REQUIRED' }
            if ($proc.ExitCode -ne 0) { throw 'SETUP_FAILED' }
        } finally { $proc.Dispose() }
    } finally { [IO.Directory]::Delete($dir,$true) }
    Record-Step 'install' 0 @{version=$product;installerSha256=$digest;exitCode=$report.installCode}
}
function Wait-ClientService([int]$TimeoutMs=60000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if ($svc.State -eq 'Running' -and $svc.ProcessId) { return $svc }
        Start-Sleep -Milliseconds 500
    } while ($timer.ElapsedMilliseconds -lt $TimeoutMs)
    throw 'SERVICE_TIMEOUT'
}
function Open-Channel {
    $script:pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway',[IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    $pipe.Connect(15000)
    $server = 0
    if (![Lab021.Pipe]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
        $server -ne $servicePid) { $pipe.Dispose(); $script:pipe=$null; throw 'PIPE_OWNER' }
    $utf8 = [Text.UTF8Encoding]::new($false)
    $script:writer = [IO.StreamWriter]::new($pipe,$utf8,1024,$true)
    $writer.AutoFlush = $true
    $script:reader = [IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
    $clientVersion = "1.3.21-lab.021"
    $hello = Invoke-Rpc 'hello' @{clientVersion=$clientVersion}
    if ($hello.protocol -ne 1 -or $hello.serviceVersion -notmatch '^[a-zA-Z0-9._+-]{1,60}$') { throw 'HELLO' }
    if ($expectedVersion -and $hello.serviceVersion -ne $expectedVersion) { throw 'VERSION' }
    $report.build.version = $hello.serviceVersion
}
function Invoke-Rpc([string]$Method,$Params=@{}) {
    $script:operation = $Method
    $request = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method; params=$Params}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $limit = 35000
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
function Ip([string]$target = '1.1.1.1') {
    $urlHost = if ($target.Contains(':')) { "[$target]" } else { $target }
    $out = & curl.exe -q -fs --noproxy '*' --max-time 6 "https://$urlHost/cdn-cgi/trace"
    if ($LASTEXITCODE) { return '' }
    $hit = @($out | Select-String '^ip=')
    $address = $null
    if ($hit.Count -ne 1 -or ![Net.IPAddress]::TryParse($hit[0].Line.Substring(3).Trim(), [ref]$address) -or
        $address.AddressFamily -ne ([Net.IPAddress]::Parse($target)).AddressFamily) { return '' }
    return $address.ToString()
}
function Destinations([string]$pcap, [string[]]$sources) {
    $b = [IO.File]::ReadAllBytes($pcap); $out = @{}; $i = 0
    $packets = 0; $ipPackets = 0
    while ($i + 12 -le $b.Length) {
        $type = [BitConverter]::ToUInt32($b, $i); $len = [BitConverter]::ToUInt32($b, $i + 4)
        if ($len -lt 12 -or $i + $len -gt $b.Length) { throw 'invalid pcapng block length' }
        if ($type -eq 6 -and $len -ge 32) {
            $packets++
            $p = $i + 28; $cap = [BitConverter]::ToUInt32($b, $i + 20)
            if ($cap -ge 14 -and $cap -le ($len - 32)) {
                $etherType = ([int]$b[$p + 12] -shl 8) -bor $b[$p + 13]
                $header = $p + 14
                if ($cap -ge 18 -and $etherType -in 0x8100, 0x88A8) {
                    $etherType = ([int]$b[$p + 16] -shl 8) -bor $b[$p + 17]
                    $header += 4
                }
                $ipLength = $cap - ($header - $p)
                $s = ''; $d = ''
                if ($etherType -eq 0x0800 -and $ipLength -ge 20) {
                    $s = ($b[($header + 12)..($header + 15)]) -join '.'
                    $d = ($b[($header + 16)..($header + 19)]) -join '.'
                } elseif ($etherType -eq 0x86DD -and $ipLength -ge 40) {
                    $s = [Net.IPAddress]::new([byte[]]$b[($header + 8)..($header + 23)]).ToString()
                    $d = [Net.IPAddress]::new([byte[]]$b[($header + 24)..($header + 39)]).ToString()
                }
                if ($s) {
                    $ipPackets++
                    if ($s -in $sources) { $out[$d] = 1 + [int]$out[$d] }
                }
            }
        }
        $i += $len
    }
    @{ Destinations = $out; Packets = $packets; IPPackets = $ipPackets }
}
function Invoke-Process026($Info, [int]$Timeout) {
    $Info.UseShellExecute = $false
    $Info.CreateNoWindow = $true
    $Info.RedirectStandardOutput = $Info.RedirectStandardError = $true
    $p = [Diagnostics.Process]::Start($Info)
    try {
        $stdout = $p.StandardOutput.ReadToEndAsync()
        $stderr = $p.StandardError.ReadToEndAsync()
        if (!$p.WaitForExit($Timeout)) {
            $p.Kill()
            if (!$p.WaitForExit(3000)) { throw 'PROCESS_STILL_RUNNING' }
            throw 'PROCESS_TIMEOUT'
        }
        $code = $p.ExitCode
        if (!$stdout.Wait(3000) -or !$stderr.Wait(3000)) { throw 'PROCESS_IO' }
        return @{exit=$code;text=$stdout.Result}
    } finally { $p.Dispose() }
}
function Invoke-System026([string]$Tool, [string]$Options, [int]$Timeout=20000) {
    $path = [IO.Path]::Combine([Environment]::SystemDirectory,$Tool)
    return Invoke-Process026 ([Diagnostics.ProcessStartInfo]::new($path,$Options)) $Timeout
}
function Assert-Capture026($State) {
    if (!$State.etl) { throw 'CAPTURE_OWNER' }
    $name = [IO.Path]::GetFileName($State.etl)
    $pattern = '(?i)(?:^|[\\/\s":])' + [regex]::Escape($name) + '(?=$|[\s"])'
    foreach ($tool in 'pktmon.exe','logman.exe') {
        $options = if ($tool -eq 'pktmon.exe') { 'status' } else { 'query PktMon -ets' }
        try { $s = Invoke-System026 $tool $options } catch { continue }
        if ($s.exit -eq 0 -and $s.text -match $pattern) { return }
    }
    $State.ownerLost = $true
    throw 'CAPTURE_OWNER'
}
function Assert-Idle026 {
    for ($i=0; $i -lt 3; $i++) {
        $sessions = Invoke-System026 'logman.exe' 'query -ets'
        if ($sessions.exit -ne 0 -or !$sessions.text.Trim()) { throw 'PKTMON_STATE' }
        if ($sessions.text -notmatch '(?im)^[ \t]*PktMon(?:[ \t]|\r?$)') { return }
        Start-Sleep -Milliseconds 750
    }
    throw 'PKTMON_BUSY'
}
function Start-Capture026($State, [string]$Directory) {
    if ($State.etl -or $State.ownerLost) { throw 'CAPTURE_PENDING' }
    Assert-Idle026
    $path = [IO.Path]::Combine($Directory,([guid]::NewGuid().ToString('N')+'.etl'))
    $start = Invoke-System026 'pktmon.exe' ('start --capture --comp nics --log-mode circular --pkt-size 256 --file-size 64 -f "{0}"' -f $path)
    if ($start.exit -ne 0) { throw 'CAPTURE_START' }
    $State.etl = $path
    Start-Sleep -Milliseconds 1200
    Assert-Capture026 $State
}
function Stop-Capture026($State) {
    if (!$State.etl) { return }
    if ($State.ownerLost) { throw 'CAPTURE_OWNER' }
    Assert-Capture026 $State
    $stop = Invoke-System026 'pktmon.exe' 'stop'
    if ($stop.exit -ne 0) { $State.ownerLost=$true; throw 'CAPTURE_STOP' }
    $State.etl = $null
}
function Assert-Guest021($facts) {
    if (!$facts.hyperV) { throw 'HYPERV_REQUIRED' }
    if ($facts.domain) { throw 'DOMAIN_JOINED' }
    if ($facts.product -ne 1 -or $facts.build -lt 22000) { throw 'WINDOWS_CLIENT_REQUIRED' }
    if ($facts.arch -ne 'AMD64') { throw 'X64_REQUIRED' }
    if ($facts.shell -ne '5.1') { throw 'WINDOWS_POWERSHELL_REQUIRED' }
    if (!$facts.elevated) { throw 'ADMIN_REQUIRED' }
}
if($MyInvocation.InvocationName -eq '.'){return}
if(!$VM -or !$LabRoot -or !$InstallerPath){throw 'Require VM, LabRoot and InstallerPath'}
$id=[datetime]::UtcNow.ToString('yyyyMMdd-HHmmss')+'-'+[guid]::NewGuid().ToString('N').Substring(0,8)
$results=[IO.Directory]::CreateDirectory("$PSScriptRoot\runs\$id").FullName
$report=[ordered]@{run=$id;mode='VM';suite='021';build=@{};steps=@();scope='Clean installation, IPC, isolated Go tests, IPv4 HTTPS';skips=@('Interactive UAC and GUI','Previous build','Live WireGuard and OpenVPN routes','IPv6');result='fail';exitCode=1;cleanup=@{}}
$stage='preflight';$owned='';$pipe=$null;$baseline=$null;$work=$null;$cap=@{etl=$null;ownerLost=$false}
try{
    $machine=Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os=Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    $admin=[Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    $report.guest=@{
        hyperV=($machine.Model -eq 'Virtual Machine' -and $machine.Manufacturer -eq 'Microsoft Corporation')
        domain=$machine.PartOfDomain
        product=$os.ProductType
        build=[int]$os.BuildNumber
        arch=$env:PROCESSOR_ARCHITECTURE
        shell=$PSVersionTable.PSVersion.ToString(2)
        elevated=$admin.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    }
    Assert-Guest021 $report.guest
    $kit=[IO.File]::ReadAllText("$PSScriptRoot\build.json")|ConvertFrom-Json
    $expectedVersion=$kit.version
    if($expectedVersion -ne '1.3.21'){throw 'KIT'}
    Assert-InstallerPath $InstallerPath
    Assert-CleanGuest
    Assert-Idle026
    if(!(Test-Path -LiteralPath "$LabRoot\amnezia_config.vpn" -PathType Leaf)){throw 'INPUT'}
    $route=Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Sort-Object RouteMetric | Select-Object -First 1
    if(!$route){throw 'ROUTE'}
    $sources=@(Get-NetIPAddress -InterfaceIndex $route.ifIndex -AddressFamily IPv4 | Select-Object -ExpandProperty IPAddress)
    if(!$sources.Count){throw 'SOURCE'}
    $acl=[Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    $local="$env:SystemRoot\Temp\sw021-$id"
    if(Test-Path -LiteralPath $local){throw 'TEMP'}
    $work=[IO.Directory]::CreateDirectory($local,$acl).FullName
    foreach($file in $kit.inputs.psobject.Properties){
        if($file.Name -notin 'archive-tests.exe','awg-plain-wireguard.conf','ovpn-cert.ovpn'){throw 'INPUT_NAME'}
        $to=Join-Path $work $file.Name
        [IO.File]::Copy((Join-Path $PSScriptRoot $file.Name),$to,$false)
        if((Get-FileHash -LiteralPath $to).Hash -ne $file.Value){throw 'INPUT_HASH'}
    }
    if(!$kit.inputs.'archive-tests.exe'){throw 'TEST_BUILD'}
    Record-Step 'preflight' 0
    $stage='automatic'
    $process=[Diagnostics.ProcessStartInfo]::new("$work\archive-tests.exe",'-test.run "^(TestAutomaticArchive|TestBackupPreservesExisting)$" -test.v -test.timeout 90s')
    $process.WorkingDirectory=$work
    $auto=Invoke-Process026 $process 100000
    if($auto.exit -ne 0 -or $auto.text -notmatch 'PASS: TestAutomaticArchive' -or $auto.text -notmatch 'PASS: TestBackupPreservesExisting'){throw 'ISOLATED_TEST'}
    Record-Step 'automatic' 0 @{scope='DPAPI, clock and IPC fixtures, real file I/O';sha256=$kit.inputs.'archive-tests.exe'}
    $stage='install'
    Install-LabClient $kit
    $stage='build'
    Add-Type -Namespace Lab021 -Name Pipe -MemberDefinition '[System.Runtime.InteropServices.DllImport("kernel32.dll")] public static extern bool GetNamedPipeServerProcessId(Microsoft.Win32.SafeHandles.SafePipeHandle h,out int id);'
    Assert-Build021 $kit
    Record-Step 'build' 0
    $stage='seed'
    $password=[guid]::NewGuid().ToString('N')
    $initial=Invoke-Rpc 'backup.summary'
    if($initial.Profiles -or $initial.Policies -or $initial.Lists){throw 'NOT_EMPTY'}
    $baseline=(Invoke-Rpc 'backup.export' @{password=$password}).content
    if(!$baseline){throw 'BASELINE'}
    foreach($file in "$LabRoot\amnezia_config.vpn","$work\awg-plain-wireguard.conf","$work\ovpn-cert.ovpn"){
        $data=[IO.File]::ReadAllText($file) -replace '^# expect: [^\n]*\n',''
        $profile=(Invoke-Rpc 'profile.import' @{content=$data;sourceName=[IO.Path]::GetFileName($file)}).profile
        if(!$profile.id){throw 'IMPORT'}
        if($file.EndsWith('.vpn')){$awg=$profile.id}
    }
    $policy=Invoke-Rpc 'policy.save' @{name='backup 021';mode='blacklist'}
    $list=Invoke-Rpc 'rules.list.get' @{id=$policy.listId}
    $null=Invoke-Rpc 'rules.list.save' @{id=$list.id;version=[string]$list.version;rules=@(@{kind='ip';value='1.1.1.1'})}
    $null=Invoke-Rpc 'profile.update' @{id=$awg;policyId=$policy.id}
    Record-Step 'seed' 0
    $stage='archive'
    $content=(Invoke-Rpc 'backup.export' @{password=$password}).content
    $archive="$work\test.splitway-backup"
    [IO.File]::WriteAllText($archive,$content,[Text.UTF8Encoding]::new($false))
    $params=@{content=[IO.File]::ReadAllText($archive);password=$password;mode='replace'}
    $null=Invoke-Rpc 'backup.import' @{content=$baseline;password=$password;mode='replace'}
    if((Invoke-Rpc 'backup.summary').Profiles){throw 'RESET'}
    $bad=$params.Clone();$bad.password=[guid]::NewGuid().ToString()
    Test-ExpectedError 'backup.preview' $bad 'BACKUP_PASSWORD'
    Test-ExpectedError 'backup.import' $bad 'BACKUP_PASSWORD'
    Test-ExpectedError 'backup.approve' @{} 'INSUFFICIENT_RIGHTS'
    $preview=Invoke-Rpc 'backup.preview' $params
    if($preview.Profiles.Count -ne 3 -or $preview.Policies.Count -ne 1 -or $preview.Lists.Count -ne 1 -or (Invoke-Rpc 'backup.summary').Profiles){throw 'PREVIEW'}
    Record-Step 'archive' 0 @{size=(Get-Item $archive).Length;wrongPassword=$true;previewOnly=$true}
    $stage='restore'
    $n=Invoke-Rpc 'backup.import' $params
    if($n.profiles -ne 3 -or $n.policies -ne 1 -or $n.lists -ne 1){throw 'REPLACE'}
    $params.mode='merge'
    $m=Invoke-Rpc 'backup.import' $params
    if($m.profiles -ne 0 -or $m.policies -ne 0 -or $m.lists -ne 0){throw 'DUPLICATE'}
    Record-Step 'restore' 0 @{profiles=3;duplicateCount=0}
    $stage='routes'
    $answers=@{}
    $before=Trace-Targets 'pre'
    $owned=$awg
    $null=Invoke-Rpc 'session.connect' @{profileId=$owned}
    Wait-Connected021
    $after=Trace-Targets ''
    if((Get-Session).state -ne 'Connected'){throw 'DROPPED'}
    $code=Test-RouteEvidence $before $after $answers
    Record-Step 'routes' $code @{beforeDirect=[int]$before['1.1.1.1'];beforeTunnel=[int]$before['1.0.0.1'];direct=[int]$after['1.1.1.1'];leaked=[int]$after['1.0.0.1'];directUnchanged=$answers.Direct -eq $answers.preDirect;tunnelChanged=$answers.Tunnel -ne $answers.preTunnel}
    $report.exitCode=$code
}catch{
    $report.failure=@{stage=$stage;method=$operation;line=$_.InvocationInfo.ScriptLineNumber;category=$_.Exception.GetType().Name}
    if($_.Exception.Message -cmatch '^[A-Z][A-Z0-9_]{1,44}$'){$report.failure.reason=$_.Exception.Message}
    Write-Host "Failed: $stage, line $($report.failure.line), $($report.failure.reason) $($report.rpcCode)"
    switch($report.failure.reason){
        'ADMIN_REQUIRED' {Write-Host 'Open Windows PowerShell with Run as administrator inside the VM.'}
        'X64_REQUIRED' {Write-Host 'Use 64-bit Windows PowerShell, not the x86 shortcut.'}
        'HYPERV_REQUIRED' {Write-Host 'Run inside the Hyper-V guest only.'}
        'DOMAIN_JOINED' {Write-Host 'Use a standalone VM outside a domain.'}
        'WINDOWS_CLIENT_REQUIRED' {Write-Host 'Use the Windows 11 client snapshot.'}
        'WINDOWS_POWERSHELL_REQUIRED' {Write-Host 'Use Windows PowerShell 5.1.'}
    }
    Record-Step $stage 1
}finally{
    try{Stop-Capture026 $cap;$report.cleanup.capture=$true}catch{$report.cleanup.capture=$false}
    if($owned){try{Disconnect-Test;$report.cleanup.disconnect=$true}catch{$report.cleanup.disconnect=$false}}
    if($baseline){
        try{
            if(!$pipe -or (Get-Session).state -ne 'Disconnected'){throw 'CHANNEL'}
            $null=Invoke-Rpc 'backup.import' @{content=$baseline;password=$password;mode='replace'}
            $end=Invoke-Rpc 'backup.summary'
            $report.cleanup.restore=!($end.Profiles -or $end.Policies -or $end.Lists)
        }catch{$report.cleanup.restore=$false}
    }
    if($pipe){$pipe.Dispose()}
    if($work){
        try{
            if($cap.etl -or $work -ne "$env:SystemRoot\Temp\sw021-$id"){throw 'WORK'}
            [IO.Directory]::Delete($work,$true)
            $report.cleanup.files=!(Test-Path -LiteralPath $work)
        }catch{$report.cleanup.files=$false}
    }
    if($report.cleanup.Values -contains $false){$report.exitCode=1}
    $report.result=@('pass','fail','incomplete')[$report.exitCode]
    $report | ConvertTo-Json -Depth 8 | Set-Content "$results\report.json" -Encoding UTF8
    Write-Host "$($report.result) $results\report.json"
}
exit $report.exitCode
