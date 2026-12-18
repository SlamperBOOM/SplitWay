# Optional desktop checks in the signed-in guest session. No clipboard writes or report files.
[CmdletBinding()]
param(
    [switch]$VM,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory)][ValidateSet('Busy','Watch','Subscription','Member')][string]$Mode,
    [ValidateRange(10,120)][int]$Seconds = 30
)
$ErrorActionPreference = 'Stop'

function Assert-CopiedText([string]$Kind,[string]$Value,[string]$ExpectedUrl) {
    if (!$Value -or !$ExpectedUrl) { throw 'NO_TEXT' }
    if ($Kind -eq 'Subscription') {
        if (![string]::Equals($Value,$ExpectedUrl,[StringComparison]::Ordinal)) { throw 'URL_MISMATCH' }
    } elseif ($Kind -eq 'Member') {
        if ($Value -cnotmatch '\A(?:vless|vmess|trojan|ss|hy2|hysteria2)://\S+\z' -or
            $Value.Contains($ExpectedUrl) -or $Value -match '(?i)https?://') { throw 'UNEXPECTED_MEMBER_TEXT' }
    } else { throw 'UNKNOWN_KIND' }
}

if (!$VM -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or
    [IO.Path]::GetFullPath("$LabRoot\run\015-r3") -ne $PSScriptRoot) { throw 'Use -VM from the staged UNC kit.' }
$machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
    $machine.PartOfDomain -or ![Environment]::UserInteractive) { throw 'Use a standalone Hyper-V guest desktop.' }
$observeCopy = $Mode -in 'Subscription','Member'
if ($observeCopy) {
    $file = [IO.FileInfo]::new("$LabRoot\subscription-url.txt")
    if (!$file.Exists -or $file.Length -gt 1MB) { throw 'SUBSCRIPTION_INPUT' }
    $urls = @([IO.File]::ReadAllLines($file.FullName) | ForEach-Object { $_.Trim() } |
        Where-Object { $_ -and !$_.StartsWith('#') })
    if ($urls.Count -ne 1 -or $urls[0] -notmatch '^https://') { throw 'SUBSCRIPTION_INPUT' }
}

. "$PSScriptRoot\checks-015.ps1"
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Desk015 {
    [DllImport("user32.dll")] public static extern bool OpenClipboard(IntPtr owner);
    [DllImport("user32.dll")] public static extern bool CloseClipboard();
    [DllImport("user32.dll")] public static extern uint GetClipboardSequenceNumber();
    [DllImport("user32.dll")] public static extern bool IsClipboardFormatAvailable(uint format);
    [DllImport("user32.dll")] public static extern int CountClipboardFormats();
}
'@
if ($observeCopy) { $before = [Desk015]::GetClipboardSequenceNumber() }
else { $before = Get-ClipboardSample }
if ($Mode -eq 'Busy') {
    if (![Desk015]::OpenClipboard([IntPtr]::Zero)) { throw 'ALREADY_BUSY' }
    try {
        Write-Host "Clipboard locked for $Seconds seconds. Confirm a copy now. Expect an error."
        Start-Sleep -Seconds $Seconds
    } finally {
        if (![Desk015]::CloseClipboard()) { throw 'UNLOCK_FAILED' }
    }
} elseif ($Mode -eq 'Watch') {
    Write-Host "Watching for $Seconds seconds. Cancel a copy or display a QR code now."
    Start-Sleep -Seconds $Seconds
} else {
    Write-Host "Copy from Splitway now ($Mode). Waiting up to $Seconds seconds for a change."
    $timer = [Diagnostics.Stopwatch]::StartNew()
    while ([Desk015]::GetClipboardSequenceNumber() -eq $before) {
        if ($timer.Elapsed.TotalSeconds -ge $Seconds) { throw 'NO_CLIPBOARD_CHANGE' }
        Start-Sleep -Milliseconds 100
    }
}
if (!$observeCopy) {
    $result = Compare-ClipboardSample $before (Get-ClipboardSample)
    if ($result -eq 'changed') { throw 'CLIPBOARD_CHANGED' }
    if ($result -ne 'same') { Write-Host 'INCOMPLETE clipboard comparison unavailable.'; exit 2 }
    Write-Host 'PASS current clipboard item unchanged. Confirm the UI result separately.'
} else {
    $after = [Desk015]::GetClipboardSequenceNumber()
    if (!$after -or $before -eq $after) { throw 'NO_CLIPBOARD_CHANGE' }
    try { $value = Get-Clipboard -Format Text -Raw -ErrorAction Stop } catch { throw 'READ_FAILED' }
    if ($after -ne [Desk015]::GetClipboardSequenceNumber()) { throw 'CLIPBOARD_CHANGED_AGAIN' }
    Assert-CopiedText $Mode $value $urls[0]
    if ($Mode -eq 'Member') { Write-Host 'PASS single URI format. Verify the selected profile by importing separately.' }
    else { Write-Host 'PASS exact subscription URL.' }
}
