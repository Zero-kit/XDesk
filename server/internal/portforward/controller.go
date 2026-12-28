package portforward

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"
)

type Rule struct {
	Protocol      string `json:"protocol"`
	ID            string `json:"id"`
	Device        string `json:"device_id"`
	Name          string `json:"name"`
	LocalPort     uint16 `json:"local_port"`
	ListenAllIPv4 bool   `json:"listen_all_ipv4,omitempty"`
	TargetHost    string `json:"target_host"`
	TargetPort    uint16 `json:"target_port"`
}

type RuleStatus struct {
	Rule
	Listening bool   `json:"listening"`
	Enabling  bool   `json:"enabling,omitempty"`
	Active    int    `json:"active_connections"`
	Error     string `json:"error,omitempty"`
}

type Transport interface {
	Done() <-chan struct{}
	Close() error
	Bridge(ctx context.Context, local *net.TCPConn, rule, host string, port uint16, ready func()) error
}

type DialTransport func(ctx context.Context, rule Rule) (Transport, error)

type Controller struct {
	mu          sync.Mutex
	rules       map[string]*ruleState
	order       []string
	dial        DialTransport
	persist     func([]Rule) error
	templateRev int64
}

type ruleState struct {
	rule      Rule
	run       *runningRule
	lastError string
	enabling  *enableAttempt
}

type enableAttempt struct {
	cancel context.CancelFunc
}

type runningRule struct {
	transport Transport
	listener  boundListener
	cancel    context.CancelFunc
	ctx       context.Context
	pending   int
	active    int
	revision  uint64
	auditDone chan struct{}
}

var (
	ErrStopBeforeChangingScope = errors.New("port_forward_stop_before_scope_change")
	ErrInvalidRule             = errors.New("port_forward_invalid_rule")
	ErrPortOccupied            = errors.New("port_forward_port_occupied")
	ErrPortInUse               = errors.New("port_forward_port_in_use")
	ErrBind                    = errors.New("port_forward_bind_failed")
	ErrEnabling                = errors.New("port_forward_enabling")
	ErrOffline                 = errors.New("port_forward_device_offline")
	ErrLocalOptionsChanged     = errors.New("port_forward_local_options_changed")
	ErrTemplateChanged         = errors.New("port_forward_template_changed")
)

func NewController(rules []Rule, dial DialTransport, persist func([]Rule) error) *Controller {
	c := &Controller{rules: make(map[string]*ruleState, len(rules)), dial: dial, persist: persist, templateRev: -1}
	for _, rule := range rules {
		if rule.valid() {
			if c.rules[rule.ID] == nil {
				c.order = append(c.order, rule.ID)
			}
			c.rules[rule.ID] = &ruleState{rule: rule}
		}
	}
	return c
}

func (r Rule) valid() bool {
	return ValidProtocol(r.Protocol) && r.Device != "" && len(r.Device) <= 256 && len(r.Name) <= 256 && r.LocalPort > 0 &&
		(openRequest{Rule: r.ID, Host: r.TargetHost, Port: r.TargetPort}).valid()
}

func (c *Controller) Status() []RuleStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	rules := make([]RuleStatus, 0, len(c.rules))
	for _, id := range c.order {
		state := c.rules[id]
		status := RuleStatus{Rule: state.rule, Error: state.lastError, Enabling: state.enabling != nil}
		if state.run != nil {
			status.Listening = true
			status.Active = state.run.active
		}
		rules = append(rules, status)
	}
	return rules
}

func (r Rule) bindIP() net.IP {
	if r.ListenAllIPv4 {
		return net.IPv4zero
	}
	return net.IPv4(127, 0, 0, 1)
}

type boundListener interface {
	Addr() net.Addr
	Close() error
}

type udpListener struct{ *net.UDPConn }

func (l udpListener) Addr() net.Addr { return l.LocalAddr() }

func (r Rule) bind() (boundListener, error) {
	var listener boundListener
	var err error
	switch r.Protocol {
	case ProtocolUDP:
		var socket *net.UDPConn
		socket, err = net.ListenUDP("udp4", &net.UDPAddr{IP: r.bindIP(), Port: int(r.LocalPort)})
		if err == nil {
			err = configureUDP(socket)
		}
		listener = udpListener{socket}
	case ProtocolTCP:
		listener, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: r.bindIP(), Port: int(r.LocalPort)})
	default:
		return nil, ErrInvalidRule
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil, ErrPortOccupied
	}
	if err != nil {
		return nil, ErrBind
	}
	return listener, nil
}

func RandomPort() (uint16, error) {
	return (Rule{Protocol: ProtocolTCP}).randomPort()
}

func (r Rule) randomPort() (uint16, error) {
	r.LocalPort = 0
	listener, err := r.bind()
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	switch addr := listener.Addr().(type) {
	case *net.TCPAddr:
		return uint16(addr.Port), nil
	case *net.UDPAddr:
		return uint16(addr.Port), nil
	default:
		return 0, ErrBind
	}
}

func (c *Controller) bindRule(rule Rule) (boundListener, error) {
	for id, state := range c.rules {
		if id != rule.ID && state.run != nil && state.rule.LocalPort == rule.LocalPort && state.rule.Protocol == rule.Protocol {
			return nil, ErrPortInUse
		}
	}
	return rule.bind()
}

func (c *Controller) save(rule Rule, remove bool) error {
	rules := make([]Rule, 0, len(c.rules)+1)
	for _, id := range c.order {
		if id != rule.ID {
			rules = append(rules, c.rules[id].rule)
		} else if !remove {
			rules = append(rules, rule)
		}
	}
	if !remove && c.rules[rule.ID] == nil {
		rules = append(rules, rule)
	}
	return c.persist(rules)
}

// Save persists the rule and updates a running listener atomically. Holding
// the old socket until persistence succeeds makes a failed edit reversible.
func (c *Controller) Save(rule Rule) error {
	if !rule.valid() {
		return ErrInvalidRule
	}
	var audit func()
	c.mu.Lock()
	defer func() {
		c.mu.Unlock()
		if audit != nil {
			audit()
		}
	}()
	if c.templateRev >= 0 {
		return ErrInvalidRule
	}
	state := c.rules[rule.ID]
	if state != nil && state.rule.Device != rule.Device {
		return ErrInvalidRule
	}
	if state != nil && (state.run != nil || state.enabling != nil) && state.rule.ListenAllIPv4 != rule.ListenAllIPv4 {
		return ErrStopBeforeChangingScope
	}
	var replace boundListener
	protocolChanged := state != nil && state.rule.Protocol != rule.Protocol
	if state != nil && state.run != nil && state.rule.LocalPort != rule.LocalPort && !protocolChanged {
		var err error
		replace, err = c.bindRule(rule)
		if err != nil {
			return err
		}
	}
	if err := c.save(rule, false); err != nil {
		if replace != nil {
			_ = replace.Close()
		}
		return err
	}
	if state == nil {
		c.order = append(c.order, rule.ID)
		c.rules[rule.ID] = &ruleState{rule: rule}
		return nil
	}
	if state.run != nil && protocolChanged {
		finish := c.detachLocked(state, ErrTemplateChanged.Error())
		state.rule = rule
		restart := c.prepareRestartLocked(rule.ID)
		audit = func() {
			finish()
			go restart()
		}
		return nil
	}
	if state.rule.TargetHost != rule.TargetHost || state.rule.TargetPort != rule.TargetPort {
		state.lastError = ""
		if state.run != nil {
			state.run.revision++
		}
	}
	if state.rule != rule {
		cancelEnable(state)
	}
	targetChanged := state.rule.TargetHost != rule.TargetHost || state.rule.TargetPort != rule.TargetPort
	state.rule = rule
	if targetChanged && state.run != nil {
		run := state.run
		audit = run.afterAudit(func() { auditTransport(run.transport, "port_forward.update", rule, "") })
	}
	if replace != nil {
		run := state.run
		_ = run.listener.Close()
		run.listener = replace
		if _, udp := replace.(udpListener); udp {
			run.active = 0
		}
		go c.serveListener(state, run, replace)
	}
	return nil
}

// ReconcileTemplates applies a complete cloud snapshot after local listener
// options have been overlaid. Adding rows never opens a socket, and a material
// edit retires the old listener and its transport before accepting new input.
func (c *Controller) ReconcileTemplates(revision int64, rules []Rule) error {
	if revision < 0 || len(rules) > 200 {
		return ErrInvalidRule
	}
	next := make(map[string]Rule, len(rules))
	for _, rule := range rules {
		if _, duplicate := next[rule.ID]; duplicate || !rule.valid() {
			return ErrInvalidRule
		}
		next[rule.ID] = rule
	}
	c.mu.Lock()
	if revision < c.templateRev {
		c.mu.Unlock()
		return nil
	}
	previousRevision := c.templateRev
	c.templateRev = revision
	var finishes, restarts []func()
	for id, state := range c.rules {
		if _, exists := next[id]; !exists {
			finishes = append(finishes, c.detachLocked(state, "deleted"))
			delete(c.rules, id)
		}
	}
	c.order = c.order[:0]
	for _, rule := range rules {
		c.order = append(c.order, rule.ID)
		state := c.rules[rule.ID]
		if state == nil {
			c.rules[rule.ID] = &ruleState{rule: rule}
			continue
		}
		old := state.rule
		restart := state.run != nil && old.Protocol != rule.Protocol &&
			old.Device == rule.Device && old.ListenAllIPv4 == rule.ListenAllIPv4 &&
			old.LocalPort == rule.LocalPort && old.TargetHost == rule.TargetHost && old.TargetPort == rule.TargetPort
		old.Name = rule.Name
		if old != rule && (state.run != nil || state.enabling != nil) {
			reason := ErrTemplateChanged
			if revision == previousRevision {
				reason = ErrLocalOptionsChanged
			}
			finishes = append(finishes, c.detachLocked(state, reason.Error()))
		}
		state.rule = rule
		if restart {
			restarts = append(restarts, c.prepareRestartLocked(rule.ID))
		}
	}
	c.mu.Unlock()
	var pending sync.WaitGroup
	for _, finish := range finishes {
		pending.Add(1)
		go func() {
			defer pending.Done()
			finish()
		}()
	}
	pending.Wait()
	for _, restart := range restarts {
		go restart()
	}
	return nil
}

func (c *Controller) prepareRestartLocked(id string) func() {
	ctx, cancel := context.WithTimeout(context.Background(), 28*time.Second)
	finish, _ := c.prepareEnableLocked(ctx, id)
	return func() {
		defer cancel()
		_ = finish()
	}
}

func (c *Controller) Enable(ctx context.Context, id string) error {
	finish, err := c.prepareEnable(ctx, id)
	if finish != nil {
		return finish()
	}
	return err
}

// Reserve the attempt before dispatching it so a subsequent disable, edit,
// delete or stop can cancel it even if its worker hasn't started yet.
func (c *Controller) prepareEnable(ctx context.Context, id string) (func() error, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.prepareEnableLocked(ctx, id)
}

func (c *Controller) prepareEnableLocked(ctx context.Context, id string) (func() error, error) {
	state := c.rules[id]
	if state == nil {
		return nil, ErrInvalidRule
	}
	if state.run != nil {
		return nil, nil
	}
	if state.enabling != nil {
		return nil, ErrEnabling
	}
	ctx, cancel := context.WithCancel(ctx)
	attempt := &enableAttempt{cancel: cancel}
	state.enabling = attempt
	state.lastError = ""
	rule := state.rule
	return func() error {
		defer cancel()
		var transport Transport
		err := ctx.Err()
		if err == nil {
			transport, err = c.dial(ctx, rule)
		}
		c.mu.Lock()
		var audit func()
		defer func() {
			c.mu.Unlock()
			if audit != nil {
				audit()
			} else if transport != nil {
				_ = transport.Close()
			}
		}()
		if state.enabling != attempt {
			return context.Canceled
		}
		state.enabling = nil
		if err == nil {
			select {
			case <-transport.Done():
				err = ErrRevoked
			default:
				err = ctx.Err()
			}
		}
		if err == nil {
			var listener boundListener
			listener, err = c.bindRule(rule)
			if err == nil {
				runCtx, cancelRun := context.WithCancel(context.Background())
				run := &runningRule{listener: listener, transport: transport, cancel: cancelRun, ctx: runCtx}
				state.run = run
				state.lastError = ""
				audit = run.afterAudit(func() { auditTransport(transport, "port_forward.enable", rule, "") })
				go c.watch(runCtx, state, run)
				go c.serveListener(state, run, listener)
				return nil
			}
		}
		state.lastError = statusError(err)
		return err
	}, nil
}

func cancelEnable(state *ruleState) {
	if attempt := state.enabling; attempt != nil {
		state.enabling = nil
		attempt.cancel()
	}
}

func statusError(err error) string {
	for _, known := range []error{ErrOffline, ErrSessionExpired, ErrRevoked, ErrDisabled, ErrDenied, ErrResolve, ErrRefused, ErrTimeout, ErrLimit, ErrPortOccupied, ErrPortInUse, ErrBind, ErrProtocol, ErrInvalidRule} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return ErrConnect.Error()
}

func (c *Controller) watch(ctx context.Context, state *ruleState, run *runningRule) {
	select {
	case <-ctx.Done():
		return
	case <-run.transport.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if state.run == run {
		failure := ErrOffline
		if transport, ok := run.transport.(*signaledTransport); ok && transport.signal.revoked.Load() {
			failure = ErrRevoked
			if transport.signal.expired.Load() {
				failure = ErrSessionExpired
			}
		}
		finish := c.detachLocked(state, failure.Error())
		go finish()
	}
}

func (c *Controller) serveListener(state *ruleState, run *runningRule, listener boundListener) {
	switch socket := listener.(type) {
	case *net.TCPListener:
		c.accept(state, run, socket)
	case udpListener:
		c.serveUDP(state, run, socket)
	}
}

func (c *Controller) accept(state *ruleState, run *runningRule, listener *net.TCPListener) {
	for {
		socket, err := listener.AcceptTCP()
		c.mu.Lock()
		if state.run != run || run.listener != listener {
			c.mu.Unlock()
			if socket != nil {
				_ = socket.Close()
			}
			return
		}
		if err != nil {
			finish := c.detachLocked(state, ErrBind.Error())
			c.mu.Unlock()
			finish()
			return
		}
		if run.pending+run.active >= maxRuleConnections {
			state.lastError = ErrLimit.Error()
			c.mu.Unlock()
			_ = socket.Close()
			continue
		}
		run.pending++
		rule, revision := state.rule, run.revision
		c.mu.Unlock()
		go c.bridge(state, run, socket, rule, revision)
	}
}

func (c *Controller) bridge(state *ruleState, run *runningRule, socket *net.TCPConn, rule Rule, revision uint64) {
	defer socket.Close()
	connected := false
	err := run.transport.Bridge(run.ctx, socket, rule.ID, rule.TargetHost, rule.TargetPort, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		connected = true
		run.pending--
		run.active++
		if state.run == run && run.revision == revision {
			state.lastError = ""
		}
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	if connected {
		run.active--
	} else {
		run.pending--
	}
	if err != nil && state.run == run && run.revision == revision {
		state.lastError = statusError(err)
	}
}

// Reserve audit order under the controller lock and perform the write after releasing it.
func (r *runningRule) afterAudit(write func()) func() {
	previous := r.auditDone
	done := make(chan struct{})
	r.auditDone = done
	return func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		write()
	}
}

func (c *Controller) detachLocked(state *ruleState, reason string) func() {
	cancelEnable(state)
	state.lastError = reason
	if run := state.run; run != nil {
		state.run = nil
		run.cancel()
		_ = run.listener.Close()
		rule := state.rule
		return run.afterAudit(func() { stopTransport(run.transport, rule, reason) })
	}
	return func() {}
}

func (c *Controller) Disable(id string) error {
	c.mu.Lock()
	state := c.rules[id]
	if state == nil {
		c.mu.Unlock()
		return ErrInvalidRule
	}
	finish := c.detachLocked(state, "manual")
	state.lastError = ""
	c.mu.Unlock()
	finish()
	return nil
}

func (c *Controller) Delete(id string) error {
	c.mu.Lock()
	if c.templateRev >= 0 {
		c.mu.Unlock()
		return ErrInvalidRule
	}
	state := c.rules[id]
	if state == nil {
		c.mu.Unlock()
		return ErrInvalidRule
	}
	if err := c.save(state.rule, true); err != nil {
		c.mu.Unlock()
		return err
	}
	finish := c.detachLocked(state, "deleted")
	delete(c.rules, id)
	for index, ruleID := range c.order {
		if ruleID == id {
			c.order = append(c.order[:index], c.order[index+1:]...)
			break
		}
	}
	c.mu.Unlock()
	finish()
	return nil
}

func (c *Controller) Close(reason string) {
	c.mu.Lock()
	finishes := make([]func(), 0, len(c.rules))
	for _, state := range c.rules {
		finishes = append(finishes, c.detachLocked(state, reason))
	}
	c.mu.Unlock()
	var pending sync.WaitGroup
	for _, finish := range finishes {
		pending.Add(1)
		go func() {
			defer pending.Done()
			finish()
		}()
	}
	pending.Wait()
}

func (r Rule) LocalAddress() string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(int(r.LocalPort)))
}
