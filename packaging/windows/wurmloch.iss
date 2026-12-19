; Inno Setup script for the Wurmloch Windows client (per-user install, no admin rights).
; Build: iscc /DAppVersion=1.2.3 /DSrcDir=..\..\dist\windows packaging\windows\wurmloch.iss

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef SrcDir
  #define SrcDir "..\..\dist\windows"
#endif

[Setup]
AppId={{6F1E6A3C-7C5B-4B8E-9D1A-57A1B0C3E4F2}
AppName=Wurmloch
AppVersion={#AppVersion}
AppPublisher=Wurmloch
AppPublisherURL=https://github.com/syncip/wurmloch
DefaultDirName={localappdata}\Programs\Wurmloch
DefaultGroupName=Wurmloch
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputBaseFilename=Wurmloch-Setup
OutputDir={#SrcDir}\..
SetupIconFile=..\icons\wurmloch.ico
UninstallDisplayIcon={app}\wurmloch.exe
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
Name: "autostart"; Description: "Wurmloch beim Anmelden starten"; GroupDescription: "Optionen:"
Name: "sendto"; Description: "„Senden an > Wurmloch“ im Explorer-Kontextmenü"; GroupDescription: "Optionen:"
Name: "path"; Description: "Kommandozeile (wurmloch-cli) zum PATH hinzufügen"; GroupDescription: "Optionen:"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#SrcDir}\wurmloch.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SrcDir}\wurmloch-cli.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SrcDir}\LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist

[Icons]
Name: "{autoprograms}\Wurmloch"; Filename: "{app}\wurmloch.exe"
Name: "{autodesktop}\Wurmloch"; Filename: "{app}\wurmloch.exe"; Tasks: desktopicon
Name: "{usersendto}\Wurmloch"; Filename: "{app}\wurmloch.exe"; Parameters: "send"; Tasks: sendto

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "Wurmloch"; ValueData: """{app}\wurmloch.exe"""; Flags: uninsdeletevalue; Tasks: autostart
Root: HKCU; Subkey: "Environment"; ValueType: expandsz; ValueName: "Path"; ValueData: "{olddata};{app}"; Tasks: path; Check: NeedsAddPath(ExpandConstant('{app}'))

[Run]
Filename: "{app}\wurmloch.exe"; Description: "Wurmloch starten"; Flags: nowait postinstall skipifsilent
; silent updates started from the app: start it again afterwards
Filename: "{app}\wurmloch.exe"; Parameters: "tray --after-update"; Flags: nowait; Check: WizardSilent

[UninstallRun]
Filename: "taskkill"; Parameters: "/F /IM wurmloch.exe"; Flags: runhidden; RunOnceId: "KillWurmloch"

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
