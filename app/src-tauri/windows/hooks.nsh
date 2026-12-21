; What Spiffa's Windows installer does beside Tauri's own template.
;
; Spiffa starts at log-on, in the tray: the installer writes the current user's
; Run value, and uninstalling (not updating) removes it.
;
; An installer that carries the spiffa command (tauri.with-cli.conf.json) puts it
; into cli\ and sets Spiffa up with it: spiffa install, without the log-on task,
; as the app starts Spiffa then, and spiffa start. It leaves all of that where
; the task "Spiffa WSL" is, as Spiffa runs in WSL there, and where Windows does
; not say whether it is: the app's own page sets Spiffa up then. What the command
; says is in the installer's log, %LOCALAPPDATA%\<identifier>\logs\installer.log.
; A command that fails does not fail the installer.
;
; An update keeps all that Spiffa has: its reviews, settings, agents, remote
; access and that one's address. The installer of another version than the one
; that is installed replaces that in place, and when it is told to uninstall it
; first, the uninstaller, which Tauri's template runs as for good, learns by
; UPDATES that it is for an update (SpiffaUpdates in English.nsh).
;
; Agents run the command too (spiffa mcp), for as long as their client runs. No
; process of theirs is ended: a spiffa.exe that is in use is renamed, which
; Windows allows, and goes at a later start of the app or install, and after an
; uninstall at the next log on.

; tools/hooks-test.sh gives its own of these
!ifndef RUN_KEY
  !define RUN_KEY "Software\Microsoft\Windows\CurrentVersion\Run"
  !define RUNONCE_KEY "Software\Microsoft\Windows\CurrentVersion\RunOnce"
  !define WSL_TASK "Spiffa WSL"
  !define SCHTASKS "$SYSDIR\schtasks.exe"
  !define CLI_INSTALL "install --no-service"
  !define CLI_UNINSTALL "uninstall"
!endif

; the variable by which the uninstaller learns that an installer runs it
!define UPDATES "SETUP_UPDATES_SPIFFA"
; run as the installer's window opens
!define MUI_CUSTOMFUNCTION_GUIINIT SpiffaUpdates

; Writes a line into the installer's log.
!macro SpiffaLog TEXT
  CreateDirectory "$LOCALAPPDATA\${BUNDLEID}\logs"
  FileOpen $1 "$LOCALAPPDATA\${BUNDLEID}\logs\installer.log" a
  FileSeek $1 0 END
  FileWrite $1 "${TEXT}$\r$\n"
  FileClose $1
!macroend

; Runs the installed spiffa with ARGS, without a window, and logs what it says.
!macro SpiffaRun ARGS
  DetailPrint "spiffa ${ARGS}"
  !insertmacro SpiffaLog "spiffa ${ARGS}:"
  nsExec::Exec '"$SYSDIR\cmd.exe" /d /s /c ""$INSTDIR\cli\spiffa.exe" ${ARGS} >> "$LOCALAPPDATA\${BUNDLEID}\logs\installer.log" 2>&1"'
  Pop $0
  !insertmacro SpiffaLog "spiffa ${ARGS} ended with $0"
!macroend

; Has $2 say whether there is a command that Spiffa is run by here: "yes", "no"
; without one, "wsl" where Spiffa runs in WSL, and "unknown" where Windows does
; not say that: schtasks fails alike for a task that is not there and for any
; other reason, but then it does not list the tasks there are either.
!macro SpiffaHere
  StrCpy $2 "no"
  ${If} ${FileExists} "$INSTDIR\cli\spiffa.exe"
    nsExec::Exec '"${SCHTASKS}" /Query /TN "${WSL_TASK}"'
    Pop $2
    ${If} $2 == "0"
      StrCpy $2 "wsl"
    ${Else}
      nsExec::Exec '"${SCHTASKS}" /Query /FO CSV /NH'
      Pop $2
      ${If} $2 == "0"
        StrCpy $2 "yes"
      ${Else}
        StrCpy $2 "unknown"
      ${EndIf}
    ${EndIf}
  ${EndIf}
!macroend

; Takes cli\spiffa.exe out of the way, under another name while it is in use, and
; removes those of before that are not any more.
!macro SpiffaAside
  Delete "$INSTDIR\cli\spiffa-*.old"
  ${If} ${FileExists} "$INSTDIR\cli\spiffa.exe"
    ClearErrors
    Delete "$INSTDIR\cli\spiffa.exe"
    ${If} ${Errors}
      System::Call 'kernel32::GetTickCount()i.r0'
      Rename "$INSTDIR\cli\spiffa.exe" "$INSTDIR\cli\spiffa-$0.old"
      !insertmacro SpiffaLog "cli\spiffa.exe is in use, as by an agent: it runs on as cli\spiffa-$0.old"
    ${EndIf}
  ${EndIf}
  ClearErrors
!macroend

!macro NSIS_HOOK_PREINSTALL
  System::Call 'kernel32::SetEnvironmentVariable(t "${UPDATES}", p 0)'
  ; the app goes first, or it would start the Spiffa again that is stopped here
  !insertmacro CheckIfAppIsRunning "$INSTDIR\${MAINBINARYNAME}.exe" "${PRODUCTNAME}"
  !insertmacro SpiffaHere
  ${If} $2 == "yes"
  ${OrIf} $2 == "unknown"
    ; not its tunnel, whose address the owner's devices have
    !insertmacro SpiffaRun "stop --keep-tunnel"
  ${EndIf}
  !insertmacro SpiffaAside
!macroend

!macro NSIS_HOOK_POSTINSTALL
  WriteRegStr HKCU "${RUN_KEY}" "Spiffa" '"$INSTDIR\${MAINBINARYNAME}.exe" --autostart'
  !insertmacro SpiffaHere
  ${If} $2 == "wsl"
    !insertmacro SpiffaLog "the ${WSL_TASK} task exists: spiffa install skipped"
  ${ElseIf} $2 == "unknown"
    !insertmacro SpiffaLog "Windows does not say whether it has the ${WSL_TASK} task: spiffa install skipped, for the app to run"
  ${ElseIf} $2 == "yes"
    DetailPrint "Setting Spiffa up. The first time it downloads about 135 MB."
    !insertmacro SpiffaRun "${CLI_INSTALL}"
    !insertmacro SpiffaRun "start"
  ${EndIf}
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  ReadEnvStr $0 "${UPDATES}"
  ${If} $0 == "1"
    StrCpy $UpdateMode 1
  ${EndIf}
  !insertmacro CheckIfAppIsRunning "$INSTDIR\${MAINBINARYNAME}.exe" "${PRODUCTNAME}"
  !insertmacro SpiffaHere
  ${If} $2 == "yes"
  ${OrIf} $2 == "unknown"
    ${If} $UpdateMode = 1
      !insertmacro SpiffaRun "stop --keep-tunnel"
    ${Else}
      !insertmacro SpiffaRun "stop"
      !insertmacro SpiffaRun "${CLI_UNINSTALL}"
    ${EndIf}
  ${EndIf}
  !insertmacro SpiffaAside
  ${If} $UpdateMode <> 1
    DeleteRegValue HKCU "${RUN_KEY}" "Spiffa"
  ${EndIf}
!macroend

; What an agent still runs cannot be removed now, and Windows lets only an
; administrator leave a file for the restart to remove: the user's next log on
; does.
!macro NSIS_HOOK_POSTUNINSTALL
  SetRebootFlag false
  ${If} $UpdateMode <> 1
  ${AndIf} ${FileExists} "$INSTDIR\cli\spiffa-*.old"
    WriteRegStr HKCU "${RUNONCE_KEY}" "Spiffa uninstall" 'cmd.exe /d /c del /q "$INSTDIR\cli\spiffa-*.old" & rd "$INSTDIR\cli" & rd "$INSTDIR"'
    !insertmacro SpiffaLog "$INSTDIR\cli stays until the next log on, as an agent still runs the spiffa in it"
    MessageBox MB_OK|MB_ICONINFORMATION "Spiffa is uninstalled. An agent still runs the spiffa command in $INSTDIR\cli, which is removed when you next log on to Windows." /SD IDOK
  ${EndIf}
!macroend
