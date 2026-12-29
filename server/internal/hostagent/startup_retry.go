package hostagent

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

type startupHTTPError struct {
	status int
	detail string
}

func (e *startupHTTPError) Error() string {
	if e.detail == "" {
		return fmt.Sprintf("HTTP %d", e.status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.status, e.detail)
}

func retryableStartupError(err error) bool {
	var response *startupHTTPError
	if errors.As(err, &response) {
		return response.status >= 500 || response.status == http.StatusRequestTimeout || response.status == http.StatusTooManyRequests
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

func retryHostStartup(ctx context.Context, operation string, run func(context.Context) error) error {
	for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := run(ctx)
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if err == nil || !retryableStartupError(err) {
			return err
		}
		log.Printf("[host] %s failed: %v (retrying in %s)", operation, err, delay)
		if !waitHostContext(ctx, delay) {
			return ctx.Err()
		}
	}
}

func waitHostContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil
	}
}
