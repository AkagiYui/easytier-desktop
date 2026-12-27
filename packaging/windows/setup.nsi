Unicode true
!include "MUI2.nsh"
!include "x64.nsh"
!define APP "EasyTier Desktop"
!define EXE "${APP}.exe"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\EasyTierDesktop"
!define RUNKEY "Software\Microsoft\Windows\CurrentVersion\Run"
!define DEST "$LOCALAPPDATA\Programs\${APP}"

Name "${APP}"
OutFile "${OUTPUT}"
InstallDir "${DEST}"
RequestExecutionLevel user
SetCompressor /SOLID lzma
CRCCheck force
ShowInstDetails show
ShowUninstDetails show
VIProductVersion "${NUMERIC_VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "ProductName" "${APP}"
VIAddVersionKey "FileDescription" "${APP} Setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "EasyTier Desktop contributors"

!define MUI_ICON "${APP_ICON}"
!define MUI_UNICON "${APP_ICON}"
!define MUI_ABORTWARNING
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\${EXE}"
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

LangString Shortcut ${LANG_SIMPCHINESE} "创建桌面快捷方式"
LangString Shortcut ${LANG_ENGLISH} "Create a desktop shortcut"
LangString CloseApp ${LANG_SIMPCHINESE} "请从系统托盘退出 EasyTier Desktop 后重试。"
LangString CloseApp ${LANG_ENGLISH} "Exit EasyTier Desktop from the system tray and retry."

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP|MB_OK "EasyTier Desktop requires 64-bit Windows." /SD IDOK
    Abort
  ${EndIf}
  StrCpy $INSTDIR "${DEST}"
  SetShellVarContext current
  SetRegView 64
FunctionEnd

Section "${APP}"
  SectionIn RO
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "/oname=${EXE}" "${PAYLOAD}"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\${APP}.lnk" "$INSTDIR\${EXE}"
  WriteRegStr HKCU "${UNKEY}" "DisplayName" "${APP}"
  WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\${EXE}"
  WriteRegStr HKCU "${UNKEY}" "UninstallString" '$\"$INSTDIR\Uninstall.exe$\"'
  WriteRegStr HKCU "${UNKEY}" "QuietUninstallString" '$\"$INSTDIR\Uninstall.exe$\" /S'
  WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1
SectionEnd

Section "$(Shortcut)"
  CreateShortcut "$DESKTOP\${APP}.lnk" "$INSTDIR\${EXE}"
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  SetRegView 64
  StrCpy $INSTDIR "${DEST}"
  SetOutPath "$TEMP"
retry:
  ClearErrors
  Delete "$INSTDIR\${EXE}"
  IfErrors 0 cleanup
  MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(CloseApp)" /SD IDCANCEL IDRETRY retry
  Abort
cleanup:
  ; The standalone executable may own the login item instead.
  ReadRegStr $0 HKCU "${RUNKEY}" "${APP}"
  ${If} $0 == '$\"$INSTDIR\${EXE}$\" --mygo-opened-at-login'
    DeleteRegValue HKCU "${RUNKEY}" "${APP}"
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run" "${APP}"
  ${EndIf}
  Delete "$SMPROGRAMS\${APP}.lnk"
  Delete "$DESKTOP\${APP}.lnk"
  DeleteRegKey HKCU "${UNKEY}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
SectionEnd
