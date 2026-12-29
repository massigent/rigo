Unicode true
!include "MUI2.nsh"
!include "WinVer.nsh"
!include "x64.nsh"

!define REGKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\RigoWebViewPreview"
!define MUI_ICON "${ICON}"
Name "Rigo WebView Preview"
OutFile "${OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\Rigo WebView Preview"
RequestExecutionLevel user
SetCompressor /SOLID lzma
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Rigo WebView Preview"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileDescription" "Rigo WebView Preview Setup (x64)"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "Rigo contributors"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  ${IfNot} ${IsNativeAMD64}
  ${OrIfNot} ${AtLeastWin10}
    MessageBox MB_ICONSTOP "Rigo WebView Preview requires Windows 10 or later on an x64 PC." /SD IDOK
    Abort
  ${EndIf}
  SetShellVarContext current
  SetRegView 64
FunctionEnd

Section "Install"
  SetOutPath "$INSTDIR"
  File /oname=rigo-webview-preview.exe "${PAYLOAD}"
  File /oname=Rigo.ico "${ICON}"
  File /oname=NOTICE.txt "${NOTICE}"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Rigo WebView Preview.lnk" "$INSTDIR\rigo-webview-preview.exe" "" "$INSTDIR\Rigo.ico"

  WriteRegStr HKCU "${REGKEY}" "DisplayName" "Rigo WebView Preview"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REGKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${REGKEY}" "DisplayIcon" "$INSTDIR\Rigo.ico"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${REGKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${REGKEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  SetRegView 64
  IfFileExists "$INSTDIR\rigo-webview-preview.exe" 0 remove_files
  ClearErrors
  Delete "$INSTDIR\rigo-webview-preview.exe"
  IfErrors 0 remove_files
  MessageBox MB_ICONSTOP "Close Rigo WebView Preview before uninstalling it." /SD IDOK
  Abort
  remove_files:
  Delete "$SMPROGRAMS\Rigo WebView Preview.lnk"
  Delete "$INSTDIR\NOTICE.txt"
  Delete "$INSTDIR\Rigo.ico"
  Delete "$INSTDIR\Uninstall.exe"
  DeleteRegKey HKCU "${REGKEY}"
  RMDIR "$INSTDIR"
SectionEnd
