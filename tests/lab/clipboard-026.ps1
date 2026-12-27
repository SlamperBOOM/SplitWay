# Windows clipboard history, read only for the current synthetic test.
function Wait-ClipboardOperation026($Operation, [type]$ResultType) {
    $method = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.IsGenericMethodDefinition -and
        $_.GetGenericArguments().Count -eq 1 -and $_.GetParameters().Count -eq 1 -and
        $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation' + [char]96 + '1'
    } | Select-Object -First 1
    $task = $method.MakeGenericMethod($ResultType).Invoke($null, @($Operation))
    if (!$task.Wait(3000)) { throw 'CLIPBOARD_TIMEOUT' }
    return $task.Result
}

function Read-History026($Trace, $Expected, [datetimeoffset]$Since) {
    try {
        Add-Type -AssemblyName System.Runtime.WindowsRuntime
        $clip = [Windows.ApplicationModel.DataTransfer.Clipboard,Windows.ApplicationModel.DataTransfer,ContentType=WindowsRuntime]
        $resultType = [Windows.ApplicationModel.DataTransfer.ClipboardHistoryItemsResult,Windows.ApplicationModel.DataTransfer,ContentType=WindowsRuntime]
        $Trace.historyEnabled = $clip::IsHistoryEnabled()
        if (!$Trace.historyEnabled) { return }
        $items = Wait-ClipboardOperation026 ($clip::GetHistoryItemsAsync()) $resultType
        if ($items.Status -ne 'Success') { $Trace.readError = $true; return }
        $limit = [Diagnostics.Stopwatch]::StartNew()
        foreach ($item in $items.Items) {
            if ($limit.ElapsedMilliseconds -gt 10000) { throw 'HISTORY_TIMEOUT' }
            if ($item.Timestamp -lt $Since -or !$item.Content.Contains('Text')) { continue }
            $value = Wait-ClipboardOperation026 ($item.Content.GetTextAsync()) ([string])
            foreach ($key in $Expected.Keys) {
                if ([string]::Equals($value,$Expected[$key],[StringComparison]::Ordinal)) {
                    $Trace[$key] = $true
                    # Remove only this run's known test items, never clear history.
                    try {
                        if (!$clip::DeleteItemFromHistory($item)) { $Trace.cleanup = $false }
                    } catch { $Trace.cleanup = $false }
                }
            }
        }
        $Trace.historyRead = $true
    } catch { $Trace.readError = $true }
}

function Get-ClipboardCode026($Trace) {
    if ($Trace.subscription -or $Trace.profile -or $Trace.wrongText -or $Trace.probeFailed -or
        $Trace.cleanup -eq $false) { return 1 }
    if (!$Trace.subscriptionExact -or !$Trace.profileExact -or !$Trace.historyRead -or
        $Trace.readError -or !$Trace.start -or !$Trace.finish) { return 2 }
    return 0
}

function Test-LaunchText026([string]$Text,[string]$Root) {
    $expected = "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$Root\run\026\run-026.ps1' -VM -UseInstalled -LabRoot '$Root'"
    return $Text.Trim() -cin @($expected,"$expected -Suite All","$expected -Suite Clipboard")
}

function Invoke-Clipboard026($Trace, [string]$Probe, [string]$Token) {
    Add-Type -AssemblyName System.Windows.Forms
    $clip = [Windows.Forms.Clipboard]
    $initial = $clip::GetDataObject()
    $launch = ''
    if ($initial -and $initial.GetFormats($false).Count) {
        # The tester may have pasted our exact one-line command. Never
        # save or replay arbitrary clipboard data into cloud history.
        $launch = $clip::GetText()
        if (!(Test-LaunchText026 $launch $LabRoot)) { throw 'EMPTY_GUEST_CLIPBOARD_REQUIRED' }
    }
    $expected = [ordered]@{
        start = "SW026-START-$Token"
        subscription = "https://example.invalid/splitway/$Token" + '?a=1&b=%2B'
        profile = "vless://00000000-0000-4000-8000-000000000026@node.example.invalid:443?security=tls#SW026-$Token"
        finish = "SW026-END-$Token"
    }
    $since = [datetimeoffset]::UtcNow.AddSeconds(-1)
    $changed = $false
    try {
        $clip::SetText($expected.start)
        $changed = $true
        if ($clip::GetText() -cne $expected.start) { throw 'CONTROL_WRITE' }
        Write-Host '[026] Checking local clipboard history. Leave the clipboard unchanged.'
        Start-Sleep -Seconds 6
        if ($clip::GetText() -cne $expected.start) { throw 'CONTROL_CHANGED' }
        foreach ($kind in 'subscription','profile') {
            $info = [Diagnostics.ProcessStartInfo]::new($Probe,'-test.run=^TestLab026Clipboard$ -test.v -test.timeout=15s')
            $info.WorkingDirectory = [IO.Path]::GetDirectoryName($Probe)
            $info.EnvironmentVariables['SW026_GUEST'] = 'Hyper-V'
            $info.EnvironmentVariables['SW026_SCOPE'] = $kind
            $info.EnvironmentVariables['SW026_TOKEN'] = $Token
            $result = Invoke-Process026 $info 20000
            $Trace[$kind+'Exit'] = $result.exit
            if ($result.exit -ne 0 -or $result.text -cnotmatch "(?m)^SW026-COPY-OK $kind\r?$") {
                $Trace.probeFailed = $true
                throw 'CLIPBOARD_PROBE'
            }
            $exact = [string]::Equals($clip::GetText(), $expected[$kind], [StringComparison]::Ordinal)
            $Trace[$kind+'Exact'] = $exact
            if (!$exact) { $Trace.wrongText = $true; throw 'PASTE_MISMATCH' }
            Start-Sleep -Seconds 5
            if ($clip::GetText() -cne $expected[$kind]) { throw 'CLIPBOARD_CHANGED' }
        }
        $clip::SetText($expected.finish)
        # Allow Windows to index the final history control before reading the journal.
        Start-Sleep -Seconds 20
    } finally {
        if ($changed) {
            Read-History026 $Trace $expected $since
            try {
                $current = $clip::GetText()
                if ($current -cin $expected.Values) {
                    $clip::Clear()
                } elseif ($current -or ($clip::GetDataObject() -and $clip::GetDataObject().GetFormats($false).Count)) {
                    $Trace.cleanup = $false
                }
                if ($Trace.cleanup -and $launch) { $clip::SetText($launch) }
                if ($clip::GetText() -cne $launch) { $Trace.cleanup = $false }
            } catch { $Trace.cleanup = $false }
        }
    }
}
