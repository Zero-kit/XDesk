Var XDeskRestartHostService
!define XDeskPrepareUpdateScript "${__FILEDIR__}\src\prepare_windows_update.ps1"

!macro NSIS_HOOK_PREINSTALL
  InitPluginsDir
  File "/oname=$PLUGINSDIR\xdesk-prepare-update.ps1" "${XDeskPrepareUpdateScript}"
  System::Call 'kernel32::SetEnvironmentVariable(t "XDESK_INSTDIR", t "$INSTDIR")'
  nsExec::ExecToLog 'powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\xdesk-prepare-update.ps1"'
  Pop $XDeskRestartHostService
  ${If} $XDeskRestartHostService != "0"
  ${AndIf} $XDeskRestartHostService != "10"
  ${AndIf} $XDeskRestartHostService != "11"
    SetErrorLevel 1
    ${If} $LANGUAGE == 2052
      MessageBox MB_ICONSTOP|MB_OK "无法准备更新。请检查系统服务，并以管理员身份重新运行安装程序。" /SD IDOK
    ${Else}
      MessageBox MB_ICONSTOP|MB_OK "Could not prepare the update. Check the host service and run setup as administrator." /SD IDOK
    ${EndIf}
    Abort
  ${EndIf}
!macroend

Function XDeskRestoreHostService
  ${If} $XDeskRestartHostService == "10"
  ${OrIf} $XDeskRestartHostService == "11"
    ${If} $XDeskRestartHostService == "11"
      nsExec::ExecToLog 'powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\xdesk-prepare-update.ps1" -Restore -Paused'
    ${Else}
      nsExec::ExecToLog 'powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$PLUGINSDIR\xdesk-prepare-update.ps1" -Restore'
    ${EndIf}
    Pop $XDeskRestartHostService
    ${If} $XDeskRestartHostService != "0"
      SetErrorLevel 1
      ${If} $LANGUAGE == 2052
        MessageBox MB_ICONSTOP|MB_OK "未能恢复 XDesk 系统服务。请在本机被控页面检查服务状态。" /SD IDOK
      ${Else}
        MessageBox MB_ICONSTOP|MB_OK "Could not restart the XDesk host service. Check the service status in the host settings." /SD IDOK
      ${EndIf}
    ${EndIf}
  ${EndIf}
FunctionEnd

; An interrupted overwrite can skip NSIS_HOOK_POSTINSTALL.
Function .onInstFailed
  Call XDeskRestoreHostService
FunctionEnd

!macro NSIS_HOOK_POSTINSTALL
  Call XDeskRestoreHostService
  ; Notify Windows Shell to refresh desktop/taskbar icon cache after in-place upgrade
  System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, i 0, i 0)'
  nsExec::ExecToLog 'ie4uinit.exe -show'
  Pop $0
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
