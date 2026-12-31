package hostagent

import (
	"context"
	"errors"

	"xdesk/server/internal/hostagent/retry"
	"xdesk/server/internal/hostcredential"
)

// EnrollHost obtains a scoped grant after standalone command-line login.
func EnrollHost(ctx context.Context, server, device, login string) (string, error) {
	var token string
	err := retry.Startup(ctx, "enroll host", func(ctx context.Context) error {
		var err error
		token, err = hostcredential.Exchange(ctx, server, device, login)
		var response *hostcredential.HTTPError
		if errors.As(err, &response) {
			return &retry.HTTPError{Status: response.Status, RetryAfter: response.RetryAfter}
		}
		return err
	})
	return token, err
}
