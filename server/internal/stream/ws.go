package stream

import (
	"github.com/gorilla/websocket"
	"time"
)

// Both signaling and relay servers ping every 25 seconds. Refresh the deadline
// on ping too, since a healthy idle connection may carry no data messages.
func ReadWS(c *websocket.Conn) (int, []byte, error) {
	refresh := func() error { return c.SetReadDeadline(time.Now().Add(65 * time.Second)) }
	if err := refresh(); err != nil {
		return 0, nil, err
	}
	c.SetPingHandler(func(data string) error {
		if err := refresh(); err != nil {
			return err
		}
		return c.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})
	return c.ReadMessage()
}
