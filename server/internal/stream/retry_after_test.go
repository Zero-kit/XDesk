package stream

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			code    int
			raw     string
			seconds int
		}{
			{429, "7", 7}, {503, "10000000000000000000", 30}, {503, "-1", 0}, {503, "", 0}, {401, "9", 0}, {503, time.Now().Add(8 * time.Second).UTC().Format(http.TimeFormat), 8},
		} {
			if d := RetryAfter(&http.Response{StatusCode: tc.code, Header: http.Header{"Retry-After": {tc.raw}}}); d != time.Duration(tc.seconds)*time.Second {
				t.Errorf("%+v: %v", tc, d)
			}
		}
	})
}
