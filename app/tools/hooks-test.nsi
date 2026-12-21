; An installer of the spiffa command alone, for hooks-test.sh: it runs the real
; hooks (src-tauri/windows/hooks.nsh) where Tauri's template runs them, on names
; of its own in the registry. hooks-test.sh defines OUT, CLI, BUNDLEID, WSL_TASK,
; SCHTASKS and KEY.
Unicode true
RequestExecutionLevel user
Name "Spiffa hooks test"
OutFile "${OUT}"
InstallDir "placeholder"
SilentInstall silent
SilentUnInstall silent
!include LogicLib.nsh
!define MAINBINARYNAME "spiffa-app"
!define PRODUCTNAME "Spiffa hooks test"
!define RUN_KEY "${KEY}\Run"
!define RUNONCE_KEY "${KEY}\RunOnce"
; not install and uninstall, which change the user's PATH and agent clients
!define CLI_INSTALL "version"
!define CLI_UNINSTALL "whoami"
Var UpdateMode
; Tauri's, which closes the app; there is none here
!macro CheckIfAppIsRunning EXECUTABLE PRODUCT
  !insertmacro SpiffaLog "closes the app"
!macroend
!include "hooks.nsh"

Section
  StrCpy $UpdateMode 0
  SetShellVarContext current
  SetOutPath $INSTDIR
  !insertmacro NSIS_HOOK_PREINSTALL
  CreateDirectory "$INSTDIR\cli"
  File "/oname=cli\spiffa.exe" "${CLI}"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  !insertmacro NSIS_HOOK_POSTINSTALL
SectionEnd

Section Uninstall
  StrCpy $UpdateMode 0
  SetShellVarContext current
  SetOutPath $TEMP
  !insertmacro NSIS_HOOK_PREUNINSTALL
  Delete "$INSTDIR\cli\spiffa.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR\cli"
  RMDir "$INSTDIR"
  !insertmacro NSIS_HOOK_POSTUNINSTALL
SectionEnd
