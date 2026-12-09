#ifndef AppVersion
#define AppVersion "0.0.0"
#endif

[Setup]
AppId={{6F1E2C3A-8B4D-4F7A-9C21-5D3B7E8A1F40}
AppName=BlockHost
AppVersion={#AppVersion}
AppVerName=BlockHost {#AppVersion}
AppPublisher=BlockHost
AppPublisherURL=https://github.com/innovateprogram/blockhost
VersionInfoVersion={#AppVersion}
VersionInfoProductName=BlockHost
VersionInfoDescription=BlockHost Setup
DefaultDirName={localappdata}\Programs\BlockHost
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\..\dist
OutputBaseFilename=BlockHost-Setup
SetupIconFile=..\..\app\assets\blockhost.ico
UninstallDisplayIcon={app}\BlockHost.exe
UninstallDisplayName=BlockHost
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
CloseApplications=force
RestartApplications=no

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; Flags: unchecked
Name: "startup"; Description: "Start BlockHost in the tray when I sign in"; Flags: unchecked

[Files]
Source: "..\..\dist\BlockHost.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{userprograms}\BlockHost"; Filename: "{app}\BlockHost.exe"
Name: "{userdesktop}\BlockHost"; Filename: "{app}\BlockHost.exe"; Tasks: desktopicon
Name: "{userstartup}\BlockHost"; Filename: "{app}\BlockHost.exe"; Parameters: "--tray"; Tasks: startup

[Run]
Filename: "{app}\BlockHost.exe"; Description: "Open BlockHost"; Flags: nowait postinstall skipifsilent
Filename: "{app}\BlockHost.exe"; Flags: nowait; Check: WizardSilent
