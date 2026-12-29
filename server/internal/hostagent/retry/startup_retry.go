// Package retry applies bounded, cancellable delays to host startup and device recovery.
package retry

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"time"
)

type HTTPError struct {
	Status int
	Detail string
}

func (e *HTTPError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Detail)
}

func retryable(err error) bool {
	var response *HTTPError
	if errors.As(err, &response) {
		return response.Status >= 500 || response.Status == http.StatusRequestTimeout || response.Status == http.StatusTooManyRequests
	}
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &certificate) {
		return false
	}
	// An HTTP transport can also return an error for a request it never sent.
	var network *net.OpError
	var timeout net.Error
	return errors.As(err, &network) || (errors.As(err, &timeout) && timeout.Timeout()) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func Startup(ctx context.Context, operation string, run func(context.Context) error) error {
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := run(ctx)
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if err == nil || !retryable(err) {
			return err
		}
		log.Printf("[host] %s failed: %v (retrying in %s)", operation, err, delay)
		if !Wait(ctx, delay) {
			return ctx.Err()
		}
	}
}

// Wait returns false if cancellation takes precedence over the timer.
func Wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
