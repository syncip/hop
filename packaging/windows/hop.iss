; Inno Setup script for the hop Windows client (per-user install, no admin rights).
; Build: iscc /DAppVersion=1.2.3 /DSrcDir=..\..\dist\windows packaging\windows\hop.iss
; The AppId is the one of the former "Wurmloch" installer, so it upgrades in place.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef SrcDir
  #define SrcDir "..\..\dist\windows"
#endif

[Setup]
AppId={{6F1E6A3C-7C5B-4B8E-9D1A-57A1B0C3E4F2}
AppName=hop
AppVersion={#AppVersion}
AppPublisher=hop
AppPublisherURL=https://github.com/syncip/hop
DefaultDirName={localappdata}\Programs\hop
DefaultGroupName=hop
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputBaseFilename=hop-setup
OutputDir={#SrcDir}\..
SetupIconFile=..\icons\hop.ico
UninstallDisplayIcon={app}\hop.exe
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
ChangesEnvironment=yes
CloseApplications=force
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible

[Languages]
Name: "de"; MessagesFile: "compiler:Languages\German.isl"
Name: "en"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "autostart"; Description: "hop beim Anmelden starten"; GroupDescription: "Optionen:"
Name: "sendto"; Description: "„Senden an > hop“ im Explorer-Kontextmenü"; GroupDescription: "Optionen:"
Name: "path"; Description: "Kommandozeile (hop) zum PATH hinzufügen"; GroupDescription: "Optionen:"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#SrcDir}\hop.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SrcDir}\hop-cli.exe"; DestDir: "{app}"; Flags: ignoreversion
; console version again as hop.com: typing "hop" in a terminal prefers .com over .exe
Source: "{#SrcDir}\hop.com"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SrcDir}\LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist

[Icons]
Name: "{autoprograms}\hop"; Filename: "{app}\hop.exe"
Name: "{autodesktop}\hop"; Filename: "{app}\hop.exe"; Tasks: desktopicon
Name: "{usersendto}\hop"; Filename: "{app}\hop.exe"; Parameters: "send"; Tasks: sendto

[InstallDelete]
; leftovers of the former "Wurmloch" client
Type: files; Name: "{app}\wurmloch.exe"
Type: files; Name: "{app}\wurmloch-cli.exe"
Type: files; Name: "{autoprograms}\Wurmloch.lnk"
Type: files; Name: "{autodesktop}\Wurmloch.lnk"
Type: files; Name: "{usersendto}\Wurmloch.lnk"

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: none; ValueName: "Wurmloch"; Flags: deletevalue
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "hop"; ValueData: """{app}\hop.exe"""; Flags: uninsdeletevalue; Tasks: autostart
Root: HKCU; Subkey: "Environment"; ValueType: expandsz; ValueName: "Path"; ValueData: "{olddata};{app}"; Tasks: path; Check: NeedsAddPath(ExpandConstant('{app}'))

[Run]
Filename: "{app}\hop.exe"; Description: "hop starten"; Flags: nowait postinstall skipifsilent
; silent updates started from the app: start it again afterwards
Filename: "{app}\hop.exe"; Parameters: "tray --after-update"; Flags: nowait; Check: WizardSilent

[UninstallRun]
Filename: "taskkill"; Parameters: "/F /IM hop.exe"; Flags: runhidden; RunOnceId: "KillHop"

[UninstallDelete]
Type: filesandordirs; Name: "{app}"

[Code]
function NeedsAddPath(Dir: string): Boolean;
var
  Paths: string;
begin
  if not RegQueryStringValue(HKEY_CURRENT_USER, 'Environment', 'Path', Paths) then
  begin
    Result := True;
    exit;
  end;
  Result := Pos(';' + Uppercase(Dir) + ';', ';' + Uppercase(Paths) + ';') = 0;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Paths, Dir: string;
  P: Integer;
begin
  if CurUninstallStep = usPostUninstall then
  begin
    Dir := ExpandConstant('{app}');
    if RegQueryStringValue(HKEY_CURRENT_USER, 'Environment', 'Path', Paths) then
    begin
      P := Pos(';' + Uppercase(Dir), Uppercase(Paths));
      if P > 0 then
      begin
        Delete(Paths, P, Length(Dir) + 1);
        RegWriteExpandStringValue(HKEY_CURRENT_USER, 'Environment', 'Path', Paths);
      end;
    end;
  end;
end;
