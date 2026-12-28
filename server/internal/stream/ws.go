package stream

import (
	"time"

	"github.com/gorilla/websocket"
)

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
