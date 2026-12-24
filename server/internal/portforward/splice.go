package portforward

import (
	"context"
	"io"
	"sync/atomic"
	"time"
)

const halfCloseTimeout = 30 * time.Second

type halfDuplex interface {
	io.Reader
	io.Writer
	CloseWrite() error
}

func splice(ctx context.Context, first, second halfDuplex, closeBoth func()) {
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	done := make(chan error, 2)
	var progress atomic.Int64
	copyHalf := func(dst, src halfDuplex) {
		_, err := io.Copy(activityWriter{Writer: dst, progress: &progress}, src)
		if err == nil {
			err = dst.CloseWrite()
		}
		done <- err
	}
	go copyHalf(first, second)
	go copyHalf(second, first)
	if err := <-done; err == nil {
		timeout := time.NewTimer(halfCloseTimeout)
		defer timeout.Stop()
		for waiting := true; waiting; {
			select {
			case <-timeout.C:
				remaining := halfCloseTimeout - time.Since(time.Unix(0, progress.Load()))
				if remaining > 0 {
					timeout.Reset(remaining)
				} else {
					waiting = false
				}
			case <-ctx.Done():
				waiting = false
			case <-done:
				return
			}
		}
	}
	closeBoth()
	<-done
}

type activityWriter struct {
	io.Writer
	progress *atomic.Int64
}

func (w activityWriter) Write(data []byte) (int, error) {
	n, err := w.Writer.Write(data)
	if n > 0 {
		w.progress.Store(time.Now().UnixNano())
	}
	return n, err
}
