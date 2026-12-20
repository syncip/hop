# hop-Client für Windows installieren oder aktualisieren (ohne Admin-Rechte).
#
#   irm https://raw.githubusercontent.com/syncip/hop/main/scripts/install-client.ps1 | iex
#
# Alternativ: hop-setup.exe oder die portable ZIP aus den GitHub Releases.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$repo = 'syncip/hop'
$version = if ($env:HOP_VERSION) { $env:HOP_VERSION } else { 'latest' }
$base = if ($version -eq 'latest') { "https://github.com/$repo/releases/latest/download" } else { "https://github.com/$repo/releases/download/$version" }
$dest = Join-Path $env:LOCALAPPDATA 'Programs\hop'
$old = Join-Path $env:LOCALAPPDATA 'Programs\Wurmloch'
$tmp = Join-Path $env:TEMP ("hop-" + [guid]::NewGuid())

Write-Host '==> Lade hop für Windows …'
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
Invoke-WebRequest -UseBasicParsing "$base/hop_windows_amd64.zip" -OutFile "$tmp\h.zip"

Get-Process hop, wurmloch -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 500
New-Item -ItemType Directory -Force -Path $dest | Out-Null
Expand-Archive -Force "$tmp\h.zip" $dest
Remove-Item -Recurse -Force $tmp
# The ZIP doubles as portable version; an installed copy keeps its config in %APPDATA%.
Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $dest 'portable'), (Join-Path $dest 'portable.txt')

$exe = Join-Path $dest 'hop.exe'
$shell = New-Object -ComObject WScript.Shell
function New-Shortcut($path, $target, $arguments) {
    $s = $shell.CreateShortcut($path)
    $s.TargetPath = $target
    $s.Arguments = $arguments
    $s.IconLocation = "$target,0"
    $s.WorkingDirectory = Split-Path $target
    $s.Save()
}
$programs = [Environment]::GetFolderPath('Programs')
$sendTo = [Environment]::GetFolderPath('SendTo')
New-Shortcut (Join-Path $programs 'hop.lnk') $exe ''
New-Shortcut (Join-Path $sendTo 'hop.lnk') $exe 'send'

# Umstieg vom früheren Namen „Wurmloch“ (die Konfiguration übernimmt hop beim ersten Start selbst)
Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $programs 'Wurmloch.lnk'), (Join-Path $sendTo 'Wurmloch.lnk')
Remove-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name 'Wurmloch' -ErrorAction SilentlyContinue
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$parts = @($userPath -split ';' | Where-Object { $_ -and $_ -ne $old })
if ((Test-Path $old) -and -not (Test-Path (Join-Path $old 'unins000.exe'))) {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $old
}

# CLI on PATH: "hop" in a terminal runs hop.com (console version), the tray app is hop.exe
if ($parts -notcontains $dest) { $parts += $dest }
[Environment]::SetEnvironmentVariable('Path', ($parts -join ';'), 'User')

# Autostart
Set-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name 'hop' -Value "`"$exe`""

Start-Process $exe
Write-Host ''
Write-Host 'hop ist installiert und läuft im Infobereich der Taskleiste.' -ForegroundColor Green
Write-Host '  Beim ersten Start öffnet sich die Einrichtung (Server + Schlüssel oder Kopplungs-Link).'
Write-Host '  Dateien senden: Rechtsklick > Senden an > hop'
Write-Host '  Kommandozeile (neues Terminal): hop send datei.pdf  |  echo text | hop  |  hop paste  |  hop list'
