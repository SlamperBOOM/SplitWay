# Spike S-6 (T002): build and run the toast spike, then read the toast back from the Action Center
# history for its AppUserModelID, and remove the HKCU keys the Wails service registered.
#   powershell -ExecutionPolicy Bypass -File spikes\s6-notify\run-s6.ps1
$ErrorActionPreference = 'Stop'
$root = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$exe = Join-Path $env:TEMP 's6-notify.exe'
Push-Location $root
try { go build -o $exe ./spikes/s6-notify; if ($LASTEXITCODE) { throw 'build failed' } } finally { Pop-Location }
& $exe
$app = 'CVPN-S6-Spike'
[void][Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
$history = @([Windows.UI.Notifications.ToastNotificationManager]::History.GetHistory($app))
Write-Host "toasts in the Action Center for ${app}: $($history.Count)"
$guid = (Get-ItemProperty "HKCU:\Software\Classes\AppUserModelId\$app" -ErrorAction SilentlyContinue).CustomActivator
[Windows.UI.Notifications.ToastNotificationManager]::History.Clear($app)
Remove-Item "HKCU:\Software\Classes\AppUserModelId\$app" -Recurse -ErrorAction SilentlyContinue
if ($guid) { Remove-Item "HKCU:\Software\Classes\CLSID\$guid" -Recurse -ErrorAction SilentlyContinue }
Remove-Item $exe -ErrorAction SilentlyContinue
if ($history.Count -lt 1) { exit 1 }
