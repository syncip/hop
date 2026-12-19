# Wurmloch-Client für Windows installieren oder aktualisieren (ohne Admin-Rechte).
#
#   irm https://raw.githubusercontent.com/syncip/wurmloch/main/scripts/install-client.ps1 | iex
#
# Alternativ: Wurmloch-Setup.exe oder die portable ZIP aus den GitHub Releases.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$repo = 'syncip/wurmloch'
$version = if ($env:WURMLOCH_VERSION) { $env:WURMLOCH_VERSION } else { 'latest' }
$base = if ($version -eq 'latest') { "https://github.com/$repo/releases/latest/download" } else { "https://github.com/$repo/releases/download/$version" }
$dest = Join-Path $env:LOCALAPPDATA 'Programs\Wurmloch'
$tmp = Join-Path $env:TEMP ("wurmloch-" + [guid]::NewGuid())

Write-Host '==> Lade Wurmloch für Windows …'
New-Item -ItemType Directory -Force -Path $tmp | Out-Null
Invoke-WebRequest -UseBasicParsing "$base/wurmloch_windows_amd64.zip" -OutFile "$tmp\w.zip"

Get-Process wurmloch -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 500
New-Item -ItemType Directory -Force -Path $dest | Out-Null
Expand-Archive -Force "$tmp\w.zip" $dest
Remove-Item -Recurse -Force $tmp
# The ZIP doubles as portable version; an installed copy keeps its config in %APPDATA%.
Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $dest 'portable'), (Join-Path $dest 'portable.txt')

$exe = Join-Path $dest 'wurmloch.exe'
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
New-Shortcut (Join-Path $programs 'Wurmloch.lnk') $exe ''
New-Shortcut (Join-Path ([Environment]::GetFolderPath('SendTo')) 'Wurmloch.lnk') $exe 'send'

# CLI on PATH (wurmloch-cli.exe)
$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($userPath -split ';') -notcontains $dest) {
    [Environment]::SetEnvironmentVariable('Path', ($userPath.TrimEnd(';') + ';' + $dest), 'User')
}

# Autostart
Set-ItemProperty -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name 'Wurmloch' -Value "`"$exe`""

Start-Process $exe
Write-Host ''
Write-Host 'Wurmloch ist installiert und läuft im Infobereich der Taskleiste.' -ForegroundColor Green
Write-Host '  Beim ersten Start öffnet sich die Einrichtung (Server + Schlüssel oder Kopplungs-Link).'
Write-Host '  Dateien senden: Rechtsklick > Senden an > Wurmloch'
Write-Host '  Kommandozeile (neues Terminal): wurmloch-cli send datei.pdf  |  wurmloch-cli list  |  wurmloch-cli get'
