package qstream

import (
	"context"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

type videoReceiveProbe struct {
	quic.ReceiveStream
	id        quic.StreamID
	cancelled bool
}

func (p *videoReceiveProbe) StreamID() quic.StreamID         { return p.id }
func (p *videoReceiveProbe) CancelRead(quic.StreamErrorCode) { p.cancelled = true }

func TestLateOlderGOPDoesNotReplaceActiveStream(t *testing.T) {
	cc := &ClientConn{ctx: context.Background()}
	initial := &videoReceiveProbe{id: 2}
	current := &videoReceiveProbe{id: 10}
	stale := &videoReceiveProbe{id: 6}
	if !cc.activateVideoStream(initial) || !cc.activateVideoStream(current) || !initial.cancelled {
		t.Fatal("newer GOP did not replace the initial GOP")
	}
	if cc.activateVideoStream(stale) || !stale.cancelled || current.cancelled || cc.latestStreamID.Load() != 10 {
		t.Fatal("late GOP displaced the latest stream")
	}
}

func TestHostControlWriteSetsDeadlineAndClosesOnFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := &clientWriteStream{broken: true}
	conn := &clientWriteConn{}
	host := &HostConn{conn: conn, ctrlStream: stream, ctrlCh: make(chan []byte, 1), ctx: ctx, cancel: cancel}
	host.ctrlCh <- []byte("status")
	host.ctrlWriteLoop()
	if stream.deadline.Before(time.Now()) || conn.closes.Load() != 1 || ctx.Err() == nil {
		t.Fatal("failed control write did not set a deadline and close the transport")
	}
}
