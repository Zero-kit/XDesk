!macro NSIS_HOOK_PREINSTALL
  nsExec::ExecToLog 'sc stop XDeskHostService'
  nsExec::ExecToLog 'taskkill /F /T /IM xdesk-host.exe'
  nsExec::ExecToLog 'taskkill /F /IM xdesk-viewer.exe'
  nsExec::ExecToLog 'taskkill /F /IM ffmpeg.exe'
  nsExec::ExecToLog 'taskkill /F /IM xdesk-client.exe'
!macroend

!macro NSIS_HOOK_POSTINSTALL
  ; Notify Windows Shell to refresh desktop/taskbar icon cache after in-place upgrade
  System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, i 0, i 0)'
  nsExec::ExecToLog 'ie4uinit.exe -show'
!macroend
