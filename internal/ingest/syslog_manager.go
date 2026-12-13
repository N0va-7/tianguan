package ingest

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tianguan/internal/alert"
	"tianguan/internal/workflow"
)

type ListenerStatus struct {
	Listen         string     `json:"listen"`
	Actual         string     `json:"actual,omitempty"`
	Protocol       string     `json:"protocol"`
	Running        bool       `json:"running"`
	Error          string     `json:"error,omitempty"`
	Workflows      []string   `json:"workflows"`
	Received       uint64     `json:"received"`
	Dispatched     uint64     `json:"dispatched"`
	Dropped        uint64     `json:"dropped"`
	LastReceivedAt *time.Time `json:"last_received_at,omitempty"`
}

type syslogTarget struct {
	workflow *workflow.Workflow
	inputs   map[string]any
	format   string
}

type SyslogManager struct {
	service *workflow.Service

	mu        sync.Mutex
	listeners map[string]*syslogListener
	closed    bool
}

func NewSyslogManager(service *workflow.Service) *SyslogManager {
	return &SyslogManager{service: service, listeners: map[string]*syslogListener{}}
}

func endpointKey(protocol, listen string) string { return strings.ToLower(protocol) + "|" + listen }

// Reload reconciles listeners with current workflow definitions. Unchanged
// endpoints stay bound; only new/removed endpoint sockets are opened/closed.
func (m *SyslogManager) Reload(defs map[string]*workflow.Workflow) {
	desiredTargets := map[string][]syslogTarget{}
	desiredMeta := map[string][2]string{}
	for _, wf := range defs {
		for _, trig := range wf.Triggers {
			if trig.Type != "syslog" {
				continue
			}
			protocol := strings.ToLower(strings.TrimSpace(trig.Protocol))
			if protocol == "" {
				protocol = "udp"
			}
			format := strings.ToLower(strings.TrimSpace(trig.Format))
			if format == "" {
				format = "auto"
			}
			listen := strings.TrimSpace(trig.Listen)
			key := endpointKey(protocol, listen)
			desiredMeta[key] = [2]string{protocol, listen}
			inputs := copyMap(trig.Inputs)
			desiredTargets[key] = append(desiredTargets[key], syslogTarget{workflow: wf, inputs: inputs, format: format})
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	for key, listener := range m.listeners {
		if _, ok := desiredTargets[key]; !ok {
			listener.close()
			delete(m.listeners, key)
		}
	}
	for key, targets := range desiredTargets {
		meta := desiredMeta[key]
		listener := m.listeners[key]
		if listener == nil {
			listener = newSyslogListener(meta[0], meta[1], m.dispatch)
			m.listeners[key] = listener
			listener.start()
		}
		listener.setTargets(targets)
	}
}

func copyMap(in map[string]any) map[string]any {
	out := map[string]any{}
	if len(in) == 0 {
		return out
	}
	data, err := json.Marshal(in)
	if err != nil {
		for k, v := range in {
			out[k] = v
		}
		return out
	}
	_ = json.Unmarshal(data, &out)
	return out
}

func (m *SyslogManager) dispatch(listener *syslogListener, raw []byte, remote string) {
	targets := listener.targets()
	receivedAt := time.Now().UTC()
	for _, target := range targets {
		parsed := ParseSyslog(raw, target.format)
		inputs := copyMap(target.inputs)
		for k, v := range parsed {
			inputs[k] = v
		}
		// Expose deterministic IOC extraction as first-class trigger inputs. The
		// playbook remains free to ignore them, but simple playbooks do not need a
		// regex-capable script node just to find the first address.
		text, _ := inputs["message"].(string)
		if text == "" {
			text, _ = inputs["raw"].(string)
		}
		iocs := alert.ExtractIOCs(text, nil)
		if len(iocs) > 0 {
			iocValues := make([]any, 0, len(iocs))
			for _, ioc := range iocs {
				iocValues = append(iocValues, map[string]any{"type": ioc.Type, "value": ioc.Value})
			}
			inputs["iocs"] = iocValues
			seenTypes := map[string]bool{}
			for _, ioc := range iocs {
				if !seenTypes[ioc.Type] {
					seenTypes[ioc.Type] = true
					inputs[ioc.Type] = ioc.Value
				}
			}
		}
		inputs["source"] = "syslog"
		inputs["remote_addr"] = remote
		inputs["received_at"] = receivedAt.Format(time.RFC3339)
		if _, err := m.service.RunAsync(target.workflow, inputs, "syslog"); err != nil {
			listener.incDropped()
		} else {
			listener.incDispatched()
		}
	}
}

func (m *SyslogManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	listeners := make([]*syslogListener, 0, len(m.listeners))
	for _, listener := range m.listeners {
		listeners = append(listeners, listener)
	}
	m.listeners = map[string]*syslogListener{}
	m.mu.Unlock()
	for _, listener := range listeners {
		listener.close()
	}
}

func (m *SyslogManager) Status() []ListenerStatus {
	m.mu.Lock()
	listeners := make([]*syslogListener, 0, len(m.listeners))
	for _, listener := range m.listeners {
		listeners = append(listeners, listener)
	}
	m.mu.Unlock()
	out := make([]ListenerStatus, 0, len(listeners))
	for _, listener := range listeners {
		out = append(out, listener.status())
	}
	return out
}

func (m *SyslogManager) StatusForWorkflow(workflowID string) []ListenerStatus {
	all := m.Status()
	out := []ListenerStatus{}
	for _, status := range all {
		for _, id := range status.Workflows {
			if id == workflowID {
				out = append(out, status)
				break
			}
		}
	}
	return out
}

type syslogListener struct {
	protocol  string
	listen    string
	actual    atomic.Value
	onMessage func(*syslogListener, []byte, string)

	targetsValue atomic.Value // []syslogTarget

	mu         sync.Mutex
	packet     net.PacketConn
	listener   net.Listener
	conns      map[net.Conn]struct{}
	running    bool
	err        string
	received   uint64
	dispatched uint64
	dropped    uint64
	last       time.Time

	closeOnce sync.Once
	wg        sync.WaitGroup
}

func newSyslogListener(protocol, listen string, onMessage func(*syslogListener, []byte, string)) *syslogListener {
	l := &syslogListener{protocol: protocol, listen: listen, onMessage: onMessage, conns: map[net.Conn]struct{}{}}
	l.targetsValue.Store([]syslogTarget{})
	return l
}

func (l *syslogListener) setTargets(targets []syslogTarget) { l.targetsValue.Store(targets) }
func (l *syslogListener) targets() []syslogTarget {
	v, _ := l.targetsValue.Load().([]syslogTarget)
	return v
}

func (l *syslogListener) start() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.protocol == "tcp" {
		listener, err := net.Listen("tcp", l.listen)
		if err != nil {
			l.err = err.Error()
			return
		}
		l.listener = listener
		l.actual.Store(listener.Addr().String())
		l.running = true
		l.err = ""
		l.wg.Add(1)
		go l.acceptLoop(listener)
		return
	}
	packet, err := net.ListenPacket("udp", l.listen)
	if err != nil {
		l.err = err.Error()
		return
	}
	l.packet = packet
	l.actual.Store(packet.LocalAddr().String())
	l.running = true
	l.err = ""
	l.wg.Add(1)
	go l.udpLoop(packet)
}

func (l *syslogListener) close() {
	l.closeOnce.Do(func() {
		l.mu.Lock()
		if l.packet != nil {
			_ = l.packet.Close()
		}
		if l.listener != nil {
			_ = l.listener.Close()
		}
		conns := make([]net.Conn, 0, len(l.conns))
		for conn := range l.conns {
			conns = append(conns, conn)
		}
		l.mu.Unlock()
		for _, conn := range conns {
			_ = conn.Close()
		}
		done := make(chan struct{})
		go func() { l.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		l.mu.Lock()
		l.running = false
		l.mu.Unlock()
	})
}

func (l *syslogListener) udpLoop(packet net.PacketConn) {
	defer l.wg.Done()
	buf := make([]byte, 64*1024)
	for {
		n, addr, err := packet.ReadFrom(buf)
		if err != nil {
			return
		}
		data := append([]byte(nil), buf[:n]...)
		l.noteReceived()
		l.onMessage(l, data, addr.String())
	}
}

func (l *syslogListener) acceptLoop(listener net.Listener) {
	defer l.wg.Done()
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		l.mu.Lock()
		l.conns[conn] = struct{}{}
		l.mu.Unlock()
		l.wg.Add(1)
		go l.handleConn(conn)
	}
}

func (l *syslogListener) handleConn(conn net.Conn) {
	defer l.wg.Done()
	defer func() {
		l.mu.Lock()
		delete(l.conns, conn)
		l.mu.Unlock()
		_ = conn.Close()
	}()
	reader := bufio.NewReaderSize(conn, 64*1024)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			l.noteReceived()
			l.onMessage(l, line, conn.RemoteAddr().String())
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "use of closed network connection") {
				l.setError(err.Error())
			}
			return
		}
	}
}

func (l *syslogListener) noteReceived() {
	l.mu.Lock()
	l.received++
	l.last = time.Now().UTC()
	l.mu.Unlock()
}
func (l *syslogListener) incDispatched() { l.mu.Lock(); l.dispatched++; l.mu.Unlock() }
func (l *syslogListener) incDropped()    { l.mu.Lock(); l.dropped++; l.mu.Unlock() }
func (l *syslogListener) setError(err string) {
	l.mu.Lock()
	if l.err == "" {
		l.err = err
	}
	l.mu.Unlock()
}

func (l *syslogListener) status() ListenerStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := []string{}
	seen := map[string]bool{}
	for _, target := range l.targets() {
		id := workflow.EffectiveID(target.workflow)
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	actual, _ := l.actual.Load().(string)
	var last *time.Time
	if !l.last.IsZero() {
		t := l.last
		last = &t
	}
	return ListenerStatus{Listen: l.listen, Actual: actual, Protocol: l.protocol, Running: l.running, Error: l.err, Workflows: ids, Received: l.received, Dispatched: l.dispatched, Dropped: l.dropped, LastReceivedAt: last}
}
