!macro NSIS_HOOK_PREINSTALL
  nsExec::ExecToLog 'sc stop XDeskHostService'
  nsExec::ExecToLog 'taskkill /F /T /IM xdesk-host.exe'
  nsExec::ExecToLog 'taskkill /F /IM xdesk-viewer.exe'
  nsExec::ExecToLog 'taskkill /F /IM ffmpeg.exe'
  nsExec::ExecToLog 'taskkill /F /IM xdesk-client.exe'
!macroend
