package portforward

import (
	"context"
	"errors"
	"net/netip"
)

type localUDPFlow struct {
	ctx      context.Context
	cancel   context.CancelFunc
	packets  chan []byte
	activity udpActivity
}

func (c *Controller) serveUDP(state *ruleState, run *runningRule, local udpListener) {
	ctx, cancel := context.WithCancel(run.ctx)
	defer cancel()
	flows := make(map[netip.AddrPort]*localUDPFlow)
	buf := make([]byte, udpReadBuffer)
	for {
		n, src, err := local.ReadFromUDPAddrPort(buf)
		c.mu.Lock()
		if state.run != run || run.listener != local {
			c.mu.Unlock()
			return
		}
		if err != nil {
			finish := c.detachLocked(state, ErrBind.Error())
			c.mu.Unlock()
			finish()
			return
		}
		if n > maxUDPDatagram {
			c.mu.Unlock()
			logOversizeDatagram()
			continue
		}
		flow := flows[src]
		if flow == nil {
			if len(flows) >= maxRuleConnections {
				state.lastError = ErrLimit.Error()
				c.mu.Unlock()
				continue
			}
			flowCtx, stop := context.WithCancel(ctx)
			flow = &localUDPFlow{ctx: flowCtx, cancel: stop, packets: make(chan []byte, udpQueueSize)}
			flows[src] = flow
			rule, revision := state.rule, run.revision
			go c.bridgeUDP(state, run, local, src, flows, flow, rule, revision)
		}
		flow.activity.touch()
		if len(flow.packets) < cap(flow.packets) {
			// This listener is the sole producer.
			flow.packets <- append([]byte(nil), buf[:n]...)
		}
		c.mu.Unlock()
	}
}

func (c *Controller) bridgeUDP(state *ruleState, run *runningRule, local udpListener, src netip.AddrPort,
	flows map[netip.AddrPort]*localUDPFlow, flow *localUDPFlow, rule Rule, revision uint64) {
	active := false
	var failure error
	current := func() bool { return state.run == run && run.listener == local }
	defer func() {
		flow.cancel()
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(flows, src)
		if current() {
			if active {
				run.active--
			}
			if failure != nil && run.revision == revision {
				state.lastError = statusError(failure)
			}
		}
	}()
	transport, ok := run.transport.(udpTransport)
	if !ok {
		failure = ErrProtocol
		return
	}
	go flow.activity.watch(flow.ctx, flow.cancel)
	peer, err := transport.openUDP(flow.ctx, openRequest{Rule: rule.ID, Host: rule.TargetHost, Port: rule.TargetPort})
	if err != nil {
		if flow.ctx.Err() == nil {
			failure = err
			if errors.Is(err, context.DeadlineExceeded) {
				failure = ErrTimeout
			}
		}
		return
	}
	defer peer.closeDatagrams()
	stop := context.AfterFunc(flow.ctx, peer.closeDatagrams)
	defer stop()
	c.mu.Lock()
	if !current() {
		c.mu.Unlock()
		return
	}
	active = true
	run.active++
	c.mu.Unlock()
	go func() {
		defer flow.cancel()
		for flow.ctx.Err() == nil {
			payload, err := peer.receiveDatagram()
			if err != nil {
				if errors.Is(err, ErrConnect) || errors.Is(err, ErrRefused) || errors.Is(err, ErrTimeout) || errors.Is(err, ErrProtocol) {
					c.mu.Lock()
					if current() && run.revision == revision {
						state.lastError = statusError(err)
					}
					c.mu.Unlock()
				}
				return
			}
			if flow.ctx.Err() != nil {
				return
			}
			if _, err := local.WriteToUDPAddrPort(payload, src); err != nil {
				return
			}
			flow.activity.touch()
			c.mu.Lock()
			if current() && run.revision == revision {
				state.lastError = ""
			}
			c.mu.Unlock()
		}
	}()
	for flow.ctx.Err() == nil {
		select {
		case <-flow.ctx.Done():
			return
		case payload := <-flow.packets:
			if flow.ctx.Err() == nil && peer.sendDatagram(payload) != nil {
				return
			}
		}
	}
}
