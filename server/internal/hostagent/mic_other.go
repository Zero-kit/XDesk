//go:build !darwin && !windows

package hostagent

import (
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

var (
	linuxMicMu    sync.Mutex
	linuxMicCmd   *exec.Cmd
	linuxMicStdin io.WriteCloser
	linuxMicRate  int
	linuxMicTimer *time.Timer
)

func closeLinuxMicLocked() {
	if linuxMicStdin != nil {
		_ = linuxMicStdin.Close()
		linuxMicStdin = nil
	}
	if linuxMicCmd != nil && linuxMicCmd.Process != nil {
		_ = linuxMicCmd.Process.Kill()
		_ = linuxMicCmd.Wait()
	}
	linuxMicCmd = nil
	linuxMicRate = 0
}

func openLinuxMicLocked(sampleRate int) bool {
	if linuxMicStdin != nil && linuxMicRate == sampleRate {
		return true
	}
	closeLinuxMicLocked()
	var cmd *exec.Cmd
	if _, err := exec.LookPath("pacat"); err == nil {
		cmd = exec.Command("pacat", "--playback", "--format=s16le", "--channels=1", fmt.Sprintf("--rate=%d", sampleRate), "--latency-msec=40")
	} else if _, err := exec.LookPath("aplay"); err == nil {
		cmd = exec.Command("aplay", "-q", "-f", "S16_LE", "-c", "1", "-r", fmt.Sprintf("%d", sampleRate))
	} else {
		return false
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return false
	}
	linuxMicCmd = cmd
	linuxMicStdin = stdin
	linuxMicRate = sampleRate
	return true
}

// FeedHostMicPCM plays mono PCM16 microphone audio on Linux via pacat/aplay when available.
func FeedHostMicPCM(pcm []byte, sampleRate int) {
	if len(pcm) < 2 {
		return
	}
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	linuxMicMu.Lock()
	defer linuxMicMu.Unlock()
	if !openLinuxMicLocked(sampleRate) {
		return
	}
	if _, err := linuxMicStdin.Write(pcm); err != nil {
		closeLinuxMicLocked()
		return
	}
	if linuxMicTimer != nil {
		linuxMicTimer.Stop()
	}
	linuxMicTimer = time.AfterFunc(4*time.Second, func() {
		StopHostMic()
	})
}

// StopHostMic stops the Linux pacat/aplay microphone playback process.
func StopHostMic() {
	linuxMicMu.Lock()
	defer linuxMicMu.Unlock()
	if linuxMicTimer != nil {
		linuxMicTimer.Stop()
		linuxMicTimer = nil
	}
	closeLinuxMicLocked()
}
