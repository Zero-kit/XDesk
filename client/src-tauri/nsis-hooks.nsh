Var XDeskRestartHostService
!define XDeskPrepareUpdateScript "${__FILEDIR__}\src\prepare_windows_update.ps1"

!macro NSIS_HOOK_PREINSTALL
  InitPluginsDir
  File "/oname=$PLUGINSDIR\xdesk-prepare-update.ps1" "${XDeskPrepareUpdateScript}"
  System::Call 'kernel32::SetEnvironmentVariable(t "XDESK_INSTDIR", t "$INSTDIR")'
  nsExec::ExecToLog 'powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\xdesk-prepare-update.ps1"'
  Pop $XDeskRestartHostService
!macroend

!macro NSIS_HOOK_POSTINSTALL
  ${If} $XDeskRestartHostService == "10"
    nsExec::ExecToLog 'sc start XDeskHostService'
  ${EndIf}
  ; Notify Windows Shell to refresh desktop/taskbar icon cache after in-place upgrade
  System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, i 0, i 0)'
  nsExec::ExecToLog 'ie4uinit.exe -show'
!macroend

!macro NSIS_HOOK_PREUNINSTALL
  ${If} $UpdateMode <> 1
    System::Call 'kernel32::SetEnvironmentVariable(t "XDESK_INSTDIR", t "$INSTDIR")'
    nsExec::ExecToStack "powershell -NoProfile -NonInteractive -Command $\"$$ErrorActionPreference = 'Stop'; $$p = Start-Process -FilePath (Join-Path $$env:XDESK_INSTDIR 'xdesk-client.exe') -Verb RunAs -Wait -PassThru -ArgumentList '--uninstall-windows-components'; exit $$p.ExitCode$\""
    Pop $0
    Pop $1
    ${If} $0 != 0
      SetErrorLevel 1
      Abort "XDesk component cleanup failed. Run the uninstaller again and approve the administrator prompt."
    ${EndIf}
  ${EndIf}
!macroend

!macro NSIS_HOOK_POSTUNINSTALL
  ${If} $UpdateMode <> 1
  ${AndIf} $DeleteAppDataCheckboxState = 1
    RmDir /r "$APPDATA\.xdesk"
  ${EndIf}
!macroend
