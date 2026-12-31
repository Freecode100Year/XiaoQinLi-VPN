package vpn

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all"
)

var (
	// ErrKey means the servers answer but refuse the key: wrong, deleted, paused or over quota.
	ErrKey = errors.New("key refused")
	// ErrUnreachable means no server address could be reached at all.
	ErrUnreachable = errors.New("no server reachable")
	// ErrFreeUsedUp: this month's free traffic of this device is used up.
	ErrFreeUsedUp = errors.New("free quota used up")
	// ErrFreePool: the server's free traffic for everybody is used up this month.
	ErrFreePool = errors.New("free pool used up")
)

// NodeError is why none of the user's own nodes worked.
type NodeError struct{ Err error }

func (e *NodeError) Error() string { return "节点连不上：" + e.Err.Error() }
func (e *NodeError) Unwrap() error { return e.Err }

const probeURL = "https://www.gstatic.com/generate_204"

// SignupKey is the public key every copy of the app knows: the servers let it reach only
// their sign-up service, at the made-up host signup.xqlvpn.
const SignupKey = "6f1c2a9e-4b7d-4e35-9a10-2d8c5e7f3b41"

const signupBase = "http://signup.xqlvpn"

// NewKey makes a random key (UUID v4), as each device's free key.
func NewKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Usage is the key's traffic this month, as the server counts it.
type Usage struct {
	OK     bool   `json:"ok"`
	Used   int64  `json:"used"`
	Quota  int64  `json:"quota"` // 0 = unlimited
	Free   bool   `json:"free"`
	Reason string `json:"reason"`
}

// Status is what the app shows.
type Status struct {
	State    string // "connecting", "connected", "reconnecting", "error", "stopped"
	Server   string
	Latency  time.Duration
	Up, Down int64  // bytes this session
	Usage    *Usage // built-in servers; nil for the user's own nodes
	Err      error
}

// target is one thing to connect to: an address of a built-in server, or a node.
type target struct {
	name      string
	addr      string         // for the TCP pre-check; "" = skip (UDP)
	host      string         // the node's host name (looked up before going live)
	out       map[string]any // the outbound when connected
	probeOut  map[string]any // the outbound for the probe, if different
	signupKey string         // sign this key up during the probe
	builtin   bool
}

// Engine runs one Xray instance through the best server and keeps it healthy.
type Engine struct {
	Key       string // built-in servers: the invited key or this device's free key
	Free      bool   // Key is a free key: sign it up first
	Nodes     []Node // the user's own nodes; if set, used instead of the built-in servers
	Mode      Mode
	Route     Route            // global (default) or smart (China direct)
	SocksPort int              // 0 = pick a free one
	Override  []Endpoint       // tests: try only these built-in addresses
	OnStatus  func(Status)     // may be nil
	Now       func() time.Time // tests

	mu       sync.Mutex
	inst     *core.Instance
	cur      target
	lat      time.Duration
	usage    *Usage
	upBase   int64
	downBase int64
	cancel   context.CancelFunc
	done     chan struct{}
}

func (e *Engine) report(s Status) {
	if e.OnStatus != nil {
		e.OnStatus(s)
	}
}

func freePort() int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 10800
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func startInstance(out map[string]any, mode Mode, route Route, port int) (*core.Instance, error) {
	js, err := buildConfig(out, mode, route, port)
	if err != nil {
		return nil, err
	}
	cfg, err := core.LoadConfig("json", bytes.NewReader(js))
	if err != nil {
		return nil, err
	}
	inst, err := core.New(cfg)
	if err != nil {
		return nil, err
	}
	if err := inst.Start(); err != nil {
		inst.Close()
		return nil, err
	}
	return inst, nil
}

func socksClient(port int, timeout time.Duration) (*http.Client, func()) {
	proxy, _ := url.Parse("socks5h://127.0.0.1:" + strconv.Itoa(port))
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	return &http.Client{Transport: tr, Timeout: timeout}, tr.CloseIdleConnections
}

// fetch times one HTTPS request through the local SOCKS port.
func fetch(port int, timeout time.Duration) (time.Duration, error) {
	c, done := socksClient(port, timeout)
	defer done()
	t0 := time.Now()
	resp, err := c.Get(probeURL)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return time.Since(t0), nil
}

// signup asks the server's sign-up service (through the SOCKS port) to let key in.
func signup(port int, key string, timeout time.Duration) (*Usage, time.Duration, error) {
	c, done := socksClient(port, timeout)
	defer done()
	body, _ := json.Marshal(map[string]string{"key": key})
	t0 := time.Now()
	resp, err := c.Post(signupBase+"/v1/signup", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	return readUsage(resp, time.Since(t0))
}

// fetchUsage asks how much of the month's traffic the key used (through the SOCKS port).
func fetchUsage(port int, key string) (*Usage, error) {
	c, done := socksClient(port, 15*time.Second)
	defer done()
	resp, err := c.Get(signupBase + "/v1/usage?key=" + url.QueryEscape(key))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	u, _, err := readUsage(resp, 0)
	return u, err
}

func readUsage(resp *http.Response, d time.Duration) (*Usage, time.Duration, error) {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var u Usage
	if resp.StatusCode != http.StatusOK || json.Unmarshal(b, &u) != nil {
		return nil, 0, fmt.Errorf("sign-up service: HTTP %d", resp.StatusCode)
	}
	return &u, d, nil
}

func usageErr(u *Usage) error {
	if u == nil || u.OK {
		return nil
	}
	switch u.Reason {
	case "used_up":
		return ErrFreeUsedUp
	case "pool":
		return ErrFreePool
	}
	return ErrKey
}

// ProbeResult is one target's test.
type ProbeResult struct {
	Name      string
	Addr      string
	Latency   time.Duration
	Reachable bool // the server answered
	Usage     *Usage
	Err       error
	t         target
}

func probeOne(t target) ProbeResult {
	r := ProbeResult{Name: t.name, Addr: t.addr, t: t}
	if t.addr != "" {
		c, err := net.DialTimeout("tcp", t.addr, 6*time.Second)
		if err != nil {
			r.Err = err
			return r
		}
		c.Close()
		r.Reachable = true
	}
	out := t.out
	if t.probeOut != nil {
		out = t.probeOut
	}
	port := freePort()
	inst, err := startInstance(out, ModeSocks, RouteGlobal, port)
	if err != nil {
		r.Err = err
		return r
	}
	defer inst.Close()
	if t.signupKey != "" {
		u, d, err := signup(port, t.signupKey, 12*time.Second)
		if err == nil {
			r.Reachable, r.Usage, r.Latency, r.Err = true, u, d, usageErr(u)
		} else {
			r.Err = err
		}
		return r
	}
	// The first request also sets up the connection; take the better of two.
	best := time.Duration(0)
	for try := 0; try < 2; try++ {
		d, err := fetch(port, 10*time.Second)
		if err != nil {
			if best == 0 {
				r.Err = err
				break
			}
			continue
		}
		if best == 0 || d < best {
			best = d
		}
	}
	if best > 0 {
		r.Latency, r.Err, r.Reachable = best, nil, true
	}
	return r
}

// probeAll tests every target (at most 12 at a time), in the given order.
func probeAll(ts []target) []ProbeResult {
	res := make([]ProbeResult, len(ts))
	sem := make(chan struct{}, 12)
	var wg sync.WaitGroup
	for i, t := range ts {
		wg.Add(1)
		go func(i int, t target) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res[i] = probeOne(t)
		}(i, t)
	}
	wg.Wait()
	return res
}

// sortResults puts the fastest working first, failures last.
func sortResults(res []ProbeResult) {
	sort.SliceStable(res, func(a, b int) bool {
		ra, rb := res[a], res[b]
		if (ra.Err == nil) != (rb.Err == nil) {
			return ra.Err == nil
		}
		return ra.Latency < rb.Latency
	})
}

// Probe tests the built-in server addresses with key (free: sign it up), fastest first.
func Probe(key string, free bool, eps []Endpoint) []ProbeResult {
	res := probeAll(builtinTargets(key, free, eps))
	sortResults(res)
	return res
}

// NodeResult is one node's speed test.
type NodeResult struct {
	Latency time.Duration
	Err     error
}

// TestNodes measures each node with one HTTPS request through it; results in node order.
func TestNodes(nodes []Node) []NodeResult {
	ts := make([]target, len(nodes))
	for i, n := range nodes {
		ts[i] = nodeTarget(n)
	}
	res := probeAll(ts)
	out := make([]NodeResult, len(res))
	for i, r := range res {
		out[i] = NodeResult{Latency: r.Latency, Err: r.Err}
		if r.Err != nil {
			out[i].Err = shortErr(r.Err)
		}
	}
	return out
}

func builtinTargets(key string, free bool, eps []Endpoint) []target {
	ts := make([]target, 0, len(eps))
	for _, ep := range eps {
		t := target{name: ep.Server.Name, addr: ep.HostPort(), out: proxyOutbound(ep, key), builtin: true}
		if free {
			t.probeOut, t.signupKey = proxyOutbound(ep, SignupKey), key
		}
		ts = append(ts, t)
	}
	return ts
}

func nodeTarget(n Node) target {
	t := target{name: n.Name, host: n.Host, out: n.out}
	if !n.UDP() {
		t.addr = n.HostPort()
	}
	return t
}

// pick returns the best working target, or why there is none.
func pick(results []ProbeResult) (ProbeResult, error) {
	sortResults(results)
	if len(results) > 0 && results[0].Err == nil {
		return results[0], nil
	}
	if len(results) == 0 {
		return ProbeResult{}, ErrUnreachable
	}
	if !results[0].t.builtin {
		return ProbeResult{}, &NodeError{shortErr(results[0].Err)}
	}
	for _, want := range []error{ErrFreeUsedUp, ErrFreePool, ErrKey} {
		for _, r := range results {
			if errors.Is(r.Err, want) {
				return r, want
			}
		}
	}
	for _, r := range results {
		if r.Reachable {
			return ProbeResult{}, ErrKey
		}
	}
	return ProbeResult{}, ErrUnreachable
}

// shortErr turns Go's long error chains ("dial tcp ...: connect: ...") into a few words.
func shortErr(err error) error {
	if err == nil {
		return errors.New("不通")
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "timeout") || strings.Contains(s, "deadline"):
		return errors.New("超时")
	case strings.Contains(s, "refused"):
		return errors.New("被拒绝")
	case strings.Contains(s, "no such host"):
		return errors.New("域名解析不到")
	case strings.Contains(s, "EOF") || strings.Contains(s, "reset"):
		return errors.New("连接被断开（节点可能失效）")
	}
	if i := strings.LastIndex(s, ": "); i >= 0 && i+2 < len(s) {
		s = s[i+2:]
	}
	return errors.New(s)
}

func (e *Engine) targets() []target {
	if len(e.Nodes) > 0 {
		ts := make([]target, len(e.Nodes))
		for i, n := range e.Nodes {
			ts[i] = nodeTarget(n)
		}
		return ts
	}
	eps := e.Override
	if len(eps) == 0 {
		now := time.Now()
		if e.Now != nil {
			now = e.Now()
		}
		eps = Candidates(now)
	}
	return builtinTargets(e.Key, e.Free, eps)
}

// Start connects (blocking until the first connection works or fails) and then keeps the
// connection healthy in the background until Stop.
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.done != nil {
		e.mu.Unlock()
		return errors.New("already running")
	}
	if e.SocksPort == 0 {
		e.SocksPort = freePort()
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel, e.done = cancel, make(chan struct{})
	e.mu.Unlock()

	e.report(Status{State: "connecting"})
	if err := e.connect(); err != nil {
		e.mu.Lock()
		u := e.usage
		e.mu.Unlock()
		e.report(Status{State: "error", Err: err, Usage: u})
		cancel()
		e.mu.Lock()
		close(e.done)
		e.done = nil
		e.mu.Unlock()
		return err
	}
	go e.watch(ctx)
	return nil
}

// Fatal reports whether trying again cannot help: the key is refused or the free traffic
// is used up.
func Fatal(err error) bool {
	return errors.Is(err, ErrKey) || errors.Is(err, ErrFreeUsedUp) || errors.Is(err, ErrFreePool)
}

// usesDirectory: the built-in servers are in use, so a newer server list can help.
func (e *Engine) usesDirectory() bool { return len(e.Nodes) == 0 && len(e.Override) == 0 }

func (e *Engine) connect() error {
	best, err := pick(probeAll(e.targets()))
	if errors.Is(err, ErrUnreachable) && e.usesDirectory() {
		// Every address failed: perhaps they are blocked and the servers have moved.
		// Look for a newer signed list and, if there is one, try its addresses.
		before := DirectoryIssued()
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		RefreshDirectory(ctx)
		cancel()
		if DirectoryIssued() != before {
			best, err = pick(probeAll(e.targets()))
		}
	}
	if best.Usage != nil {
		e.mu.Lock()
		e.usage = best.Usage
		e.mu.Unlock()
	}
	if err != nil {
		return err
	}
	out := best.t.out
	if best.t.host != "" && net.ParseIP(best.t.host) == nil {
		// Look the node's name up now, outside the tunnel: once the tunnel is up, the
		// system's DNS would go through the node itself.
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		ips, lerr := net.DefaultResolver.LookupIP(ctx, "ip", best.t.host)
		cancel()
		if lerr == nil && len(ips) > 0 {
			out = pinAddress(out, pickIP(ips).String(), best.t.host)
		}
	}
	inst, err := startInstance(out, e.Mode, e.Route, e.SocksPort)
	if err != nil && e.Route != RouteGlobal {
		// Smart routing could not start on this device (the rule files are missing or
		// unreadable): fall back to global so the user still gets a working connection.
		inst, err = startInstance(out, e.Mode, RouteGlobal, e.SocksPort)
	}
	if err != nil {
		return err
	}
	e.mu.Lock()
	old := e.inst
	e.inst, e.cur, e.lat = inst, best.t, best.Latency
	u := e.usage
	e.mu.Unlock()
	if old != nil {
		old.Close()
	}
	e.report(Status{State: "connected", Server: best.t.name, Latency: best.Latency, Usage: u})
	return nil
}

func pickIP(ips []net.IP) net.IP {
	for _, ip := range ips {
		if ip.To4() != nil {
			return ip
		}
	}
	return ips[0]
}

// pinAddress returns a copy of the outbound that dials ip instead of the host name, with
// the name kept where the server sees it (TLS name, HTTP Host).
func pinAddress(out map[string]any, ip, host string) map[string]any {
	js, _ := json.Marshal(out)
	var c map[string]any
	_ = json.Unmarshal(js, &c)
	if s, ok := c["settings"].(map[string]any); ok && s["address"] == host {
		s["address"] = ip
	}
	ss, _ := c["streamSettings"].(map[string]any)
	if ss == nil {
		return c
	}
	for _, k := range []string{"wsSettings", "httpupgradeSettings", "xhttpSettings"} {
		if t, ok := ss[k].(map[string]any); ok {
			if h, _ := t["host"].(string); h == "" {
				t["host"] = host
			}
		}
	}
	if t, ok := ss["tlsSettings"].(map[string]any); ok {
		if n, _ := t["serverName"].(string); n == "" {
			t["serverName"] = host
		}
	}
	return c
}

// watch checks the connection every 30 s; after three failures in a row it picks a server
// again. Traffic counters are reported every 2 s, the month's usage every 5 minutes.
func (e *Engine) watch(ctx context.Context) {
	defer close(e.done)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	fails, n := 0, 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		n++
		if n%15 == 0 {
			if d, err := fetch(e.SocksPort, 10*time.Second); err == nil {
				fails = 0
				e.mu.Lock()
				e.lat = d
				e.mu.Unlock()
			} else {
				fails++
			}
		}
		// A minute after connecting (through the tunnel, past any blocking) and every 6
		// hours, fetch the newest server list, so a later move is already known.
		if n%10800 == 30 && e.usesDirectory() {
			go RefreshDirectoryVia(ctx, e.SocksPort)
		}
		if n%150 == 3 && len(e.Nodes) == 0 {
			if u, err := fetchUsage(e.SocksPort, e.Key); err == nil {
				e.mu.Lock()
				e.usage = u
				e.mu.Unlock()
			}
		}
		if fails >= 3 {
			e.report(Status{State: "reconnecting"})
			e.mu.Lock()
			if e.inst != nil {
				e.upBase, e.downBase = e.counters()
				e.inst.Close()
				e.inst = nil
			}
			e.mu.Unlock()
			for ctx.Err() == nil {
				err := e.connect()
				if err == nil {
					fails = 0
					break
				}
				if Fatal(err) {
					e.mu.Lock()
					u := e.usage
					e.mu.Unlock()
					e.report(Status{State: "error", Err: err, Usage: u})
					return
				}
				e.report(Status{State: "reconnecting", Err: err})
				select {
				case <-ctx.Done():
				case <-time.After(10 * time.Second):
				}
			}
			continue
		}
		e.mu.Lock()
		up, down := e.counters()
		name, lat, u := e.cur.name, e.lat, e.usage
		e.mu.Unlock()
		e.report(Status{State: "connected", Server: name, Latency: lat, Up: up, Down: down, Usage: u})
	}
}

// counters reads the session totals; e.mu must be held.
func (e *Engine) counters() (int64, int64) {
	up, down := e.upBase, e.downBase
	if e.inst == nil {
		return up, down
	}
	if m := e.inst.Stats; m != nil {
		if c := m.GetCounter("outbound>>>proxy>>>traffic>>>uplink"); c != nil {
			up += c.Value()
		}
		if c := m.GetCounter("outbound>>>proxy>>>traffic>>>downlink"); c != nil {
			down += c.Value()
		}
	}
	return up, down
}

// Done is closed when the engine has stopped, by Stop or on its own (a fatal error while
// reconnecting).
func (e *Engine) Done() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.done == nil {
		c := make(chan struct{})
		close(c)
		return c
	}
	return e.done
}

// Stop disconnects.
func (e *Engine) Stop() {
	e.mu.Lock()
	cancel, done := e.cancel, e.done
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	e.mu.Lock()
	if e.inst != nil {
		e.inst.Close()
		e.inst = nil
	}
	e.done, e.cancel = nil, nil
	e.mu.Unlock()
	e.report(Status{State: "stopped"})
}

// ViaSocks is the engine's local SOCKS5 port while it runs (0 otherwise), for fetching
// subscriptions through the VPN.
func (e *Engine) ViaSocks() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inst == nil {
		return 0
	}
	return e.SocksPort
}

// SetTunFD hands Xray the Android TUN descriptor (Xray reads it from the environment and
// works on a duplicate, so the same descriptor can serve every reconnect).
func SetTunFD(fd int) { os.Setenv("XRAY_TUN_FD", strconv.Itoa(fd)) }

// CleanKey accepts a key with spaces, line breaks or upper case, as people paste it.
func CleanKey(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

// ValidKey reports whether k (after CleanKey) looks like a key: a UUID.
func ValidKey(k string) bool {
	if len(k) != 36 {
		return false
	}
	for i, c := range k {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}
