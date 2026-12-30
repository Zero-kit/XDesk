package stream

import (
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/gorilla/websocket"
)

// WSFailure describes abnormal closure without logging peer-provided text.
// An empty result means the socket was shut down normally or locally.
func WSFailure(err error) string {
	var closeErr *websocket.CloseError
	var netErr net.Error
	switch {
	case err == nil, errors.Is(err, net.ErrClosed):
		return ""
	case errors.As(err, &closeErr):
		if closeErr.Code == websocket.CloseNormalClosure || closeErr.Code == websocket.CloseGoingAway {
			return ""
		}
		return fmt.Sprintf("close_code=%d", closeErr.Code)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	default:
		return fmt.Sprintf("error_type=%T", err)
	}
}

// NewWSReader installs the ping handler once per connection, not once per
// video frame or mouse report. Only the connection's reader invokes the
// handler, so it can update the same timer even while ReadMessage is idle.
func NewWSReader(c *websocket.Conn) func() (int, []byte, error) {
	var next time.Time
	refresh := func() error {
		now := time.Now()
		if now.Before(next) {
			return nil
		}
		next = now.Add(time.Second)
		return c.SetReadDeadline(now.Add(65 * time.Second))
	}
	c.SetPingHandler(func(data string) error {
		if err := refresh(); err != nil {
			return err
		}
		return c.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})
	return func() (int, []byte, error) {
		if err := refresh(); err != nil {
			return 0, nil, err
		}
		return c.ReadMessage()
	}
}
