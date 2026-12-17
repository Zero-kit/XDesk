!macro NSIS_HOOK_PREINSTALL
  nsExec::ExecToLog 'taskkill /F /T /IM xdesk-host.exe'
  nsExec::ExecToLog 'taskkill /F /IM ffmpeg.exe'
  nsExec::ExecToLog 'taskkill /F /IM xdesk-client.exe'
!macroend
