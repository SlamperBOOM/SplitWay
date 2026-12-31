$ErrorActionPreference='Stop'
foreach($name in 'run-021','prepare-021','stage-021','test-021'){
    $issues=$tokens=$null
    [void][Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\$name.ps1",[ref]$tokens,[ref]$issues)
    if($issues){throw $issues[0]}
}
. "$PSScriptRoot\run-021.ps1"
function Expect-Failure([scriptblock]$action,[string]$reason){
    try{& $action}catch{if($_.Exception.Message -eq $reason){return};throw}
    throw "Expected $reason"
}
$guest=@{hyperV=$true;domain=$false;product=1;build=26100;arch='AMD64';shell='5.1';elevated=$true}
Assert-Guest021 $guest
foreach($case in @(
    @('hyperV',$false,'HYPERV_REQUIRED'),
    @('domain',$true,'DOMAIN_JOINED'),
    @('product',3,'WINDOWS_CLIENT_REQUIRED'),
    @('build',19045,'WINDOWS_CLIENT_REQUIRED'),
    @('arch','x86','X64_REQUIRED'),
    @('shell','7.4','WINDOWS_POWERSHELL_REQUIRED'),
    @('elevated',$false,'ADMIN_REQUIRED')
)){
    $bad=$guest.Clone()
    $bad[$case[0]]=$case[1]
    Expect-Failure {Assert-Guest021 $bad} $case[2]
}
$kit=@{version='1.3.21';installerSha256='a'*64}
Assert-Installer '1.3.21' ('a'*64) $kit
Expect-Failure {Assert-Installer '1.3.20' ('a'*64) $kit} 'INSTALLER_VERSION'
Expect-Failure {Assert-Installer '1.3.21' ('b'*64) $kit} 'INSTALLER_HASH'
Expect-Failure {Assert-InstallerPath 'C:\SplitwaySetup.exe'} 'INSTALLER_PATH'
Assert-InstallerPath '\\tsclient\D\lab\SplitwaySetup.exe'
$base=@{'1.1.1.1'=2;'1.0.0.1'=2}
$split=@{'1.1.1.1'=2}
$answers=@{preDirect='a';preTunnel='a';direct='a';tunnel='b'}
if((Test-RouteEvidence $base $split $answers) -ne 0){throw 'control'}
if((Test-RouteEvidence $base $base $answers) -ne 1){throw 'leak'}
if((Test-RouteEvidence @{} $split $answers) -ne 2){throw 'no control'}
function Get-CimInstance {param($ClassName,$Filter,$OperationTimeoutSec) return $null}
Expect-Failure {Wait-ClientService 1} 'SERVICE_TIMEOUT'
$script:stopped=$false
function Invoke-System026($tool,$options){
    if($options -eq 'stop'){$script:stopped=$true}
    return @{exit=0;text='unrelated.etl'}
}
$sample=@{etl='sample.etl';ownerLost=$false}
Expect-Failure {Stop-Capture026 $sample} 'CAPTURE_OWNER'
if($stopped -or !$sample.ownerLost){throw 'ownership'}
Write-Host "021 fixtures OK $($PSVersionTable.PSVersion)"
