# Build the isolated UI probe on the host. No installation, service calls or live tests.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$OutputDirectory,
    [switch]$UseExistingDist
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..','..'))
$source = "$root\cmd\vpnui\notify.go"
$run = [IO.Path]::GetFullPath($OutputDirectory)
if ([IO.Directory]::Exists($run)) { throw 'Use an unused output directory.' }
[void][IO.Directory]::CreateDirectory($run)
$exe = "$run\splitway-ui.exe"
$version = '1.0.0-lab.012-focus'

function Run([string]$Tool, [string]$Arguments) {
    $psi = New-Object Diagnostics.ProcessStartInfo
    $psi.FileName = $Tool
    $psi.Arguments = $Arguments
    $psi.WorkingDirectory = $root
    $psi.UseShellExecute = $false
    $p = [Diagnostics.Process]::Start($psi)
    try {
        if (!$p.WaitForExit(600000)) { $p.Kill(); throw 'Build timeout' }
        if ($p.ExitCode -ne 0) { throw "$Tool failed with code $($p.ExitCode)" }
    } finally { $p.Dispose() }
}

function Sha([string]$Path) {
    $hash = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($Path)
    try { [BitConverter]::ToString($hash.ComputeHash($stream)).Replace('-','') }
    finally { $hash.Dispose(); $stream.Dispose() }
}

if (!$UseExistingDist) { Run 'cmd.exe' '/d /c npm.cmd --prefix frontend run build' }
if (![IO.File]::Exists("$root\frontend\dist\index.html")) { throw 'Build frontend first' }
try {
    # Record allowlisted labels, never bodies, profiles or addresses.
    $src = [IO.File]::ReadAllText($source)
    $hooks = [ordered]@{
        '"log"' = @'
"log"
    "fmt"
    "os"
    "path/filepath"
'@
        'func (v *VPN) notifyChange(prev, next Snapshot) {' = @'
func (v *VPN) notifyChange(prev, next Snapshot) {
    if next.synced && next.Link.Up {
        kind := "SNAP"
        if !prev.synced { kind = "BASE" }
        switch next.Status.State {
        case session.Connected, session.Connecting, session.Disconnected, session.Reconnecting, session.Failed:
            defer record012(fmt.Sprintf("%s %s %s %t", kind, next.Status.State, uiLang(next.Settings.Language), next.Settings.MuteNotifications))
        }
    }
'@
        'active := v.windowActive()' = @'
active := v.windowActive()
        record012(fmt.Sprintf("VIEW %s %t", next.Status.State, active))
'@
        'if notificationsDisabled() {' = @'
if notificationsDisabled() {
        delivery012("BLOCKED", options)

'@
        'if err := v.submitNotice(options); err != nil {' = @'
delivery012("CALL", options)
    if err := v.submitNotice(options); err != nil {
        delivery012("ERROR", options)
'@
        'return ipc.Errorf("NOTIFICATION_FAILED", "Could not send the Windows notification.")' = @'
return ipc.Errorf("NOTIFICATION_FAILED", "Could not send the Windows notification.")
    } else {
        delivery012("OK", options)
'@
    }
    foreach ($key in $hooks.Keys) {
        if ([regex]::Matches($src, [regex]::Escape($key)).Count -ne 1) {
            throw 'Unexpected notify.go. Refusing to build an incomplete probe.'
        }
        $src = $src.Replace($key, $hooks[$key])
    }
    $src += @'

func record012(line string) {
    exe, err := os.Executable()
    if err != nil { return }
    f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "events.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
    if err == nil {
        fmt.Fprintln(f, line)
        f.Close()
    }
}

func delivery012(kind string, n notifications.NotificationOptions) {
    if n.ID != "cvpn-state" { return }
    for _, lang := range []string{"ru","en"} {
        for _, name := range []string{"connected","disconnected"} {
            if n.Title == tr(lang, "note."+name) && n.Body == tr(lang, "note."+name+"Body") {
                record012(kind+" "+name+" "+lang)
                return
            }
        }
    }
    record012(kind+" other")
}
'@
    $copy = "$run\notify.go.txt"
    $overlay = "$run\overlay.json"
    [IO.File]::WriteAllText($copy, $src)
    $mapping = @{ Replace = @{ $source = $copy } } | ConvertTo-Json -Compress
    [IO.File]::WriteAllText($overlay, $mapping)
    Run 'go.exe' ('build -trimpath -overlay="{0}" "-ldflags=-H=windowsgui -s -w -X main.clientVersion={1}" -o "{2}" ./cmd/vpnui' -f $overlay,$version,$exe)
    $info = [ordered]@{feature='012'; version=$version; uiSha256=(Sha $exe); sourceSha256=(Sha $source); existingDist=[bool]$UseExistingDist}
    [IO.File]::WriteAllText("$run\build.json",($info | ConvertTo-Json))
    foreach ($file in 'run-012.ps1','test-012.ps1') {
        $p = [IO.Path]::Combine($PSScriptRoot,$file)
        if ([IO.File]::Exists($p)) {
            [IO.File]::Copy($p,"$run\$file")
            if ((Sha $p) -ne (Sha "$run\$file")) { throw 'Stage hash mismatch' }
        }
    }
    Write-Host "012 lab UI $($info.uiSha256)"
} finally {
    foreach ($file in 'notify.go.txt','overlay.json') { [IO.File]::Delete("$run\$file") }
}
