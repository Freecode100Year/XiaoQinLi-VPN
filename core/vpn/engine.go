package vpn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

// ErrKey means the servers answer but refuse the key: wrong, deleted, paused or over quota.
var ErrKey = errors.New("key refused")

// ErrUnreachable means no server address could be reached at all.
var ErrUnreachable = errors.New("no server reachable")

const probeURL = "https://www.gstatic.com/generate_204"

// Status is what the app shows.
type Status struct {
	State    string // "connecting", "connected", "reconnecting", "error", "stopped"
	Server   string
	Latency  time.Duration
	Up, Down int64 // bytes this session
	Err      error
}

// Engine runs one Xray instance through the best server and keeps it healthy.
type Engine struct {
	Key       string
	Mode      Mode
	SocksPort int               // 0 = pick a free one
	Override  []Endpoint        // tests: try only these
	OnStatus  func(Status)      // may be nil
	Now       func() time.Time  // tests

	mu       sync.Mutex
	inst     *core.Instance
	cur      Endpoint
	lat      time.Duration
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

func startInstance(ep Endpoint, key string, mode Mode, port int) (*core.Instance, error) {
	js, err := buildConfig(ep, key, mode, port)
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

// fetch times one HTTPS request through the local SOCKS port.
func fetch(port int, timeout time.Duration) (time.Duration, error) {
	proxy, _ := url.Parse("socks5h://127.0.0.1:" + strconv.Itoa(port))
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: timeout}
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

// ProbeResult is one endpoint's test.
type ProbeResult struct {
	Endpoint  Endpoint
	Latency   time.Duration
	Reachable bool // TCP connect worked
	Err       error
}

// Probe tests every candidate at once (each through its own short-lived instance in SOCKS
// mode) and returns them fastest first; failures last.
func Probe(key string, eps []Endpoint) []ProbeResult {
	res := make([]ProbeResult, len(eps))
	var wg sync.WaitGroup
	for i, ep := range eps {
		wg.Add(1)
		go func(i int, ep Endpoint) {
			defer wg.Done()
			r := ProbeResult{Endpoint: ep}
			if c, err := net.DialTimeout("tcp", ep.HostPort(), 6*time.Second); err == nil {
				c.Close()
				r.Reachable = true
			} else {
				r.Err = err
				res[i] = r
				return
			}
			port := freePort()
			inst, err := startInstance(ep, key, ModeSocks, port)
			if err != nil {
				r.Err = err
				res[i] = r
				return
			}
			defer inst.Close()
			// The first request also sets up REALITY; take the better of two.
			best := time.Duration(0)
			for try := 0; try < 2; try++ {
				d, err := fetch(port, 10*time.Second)
				if err != nil {
					r.Err = err
					continue
				}
				if best == 0 || d < best {
					best = d
				}
			}
			if best > 0 {
				r.Latency, r.Err = best, nil
			}
			res[i] = r
		}(i, ep)
	}
	wg.Wait()
	sort.SliceStable(res, func(a, b int) bool {
		ra, rb := res[a], res[b]
		if (ra.Err == nil) != (rb.Err == nil) {
			return ra.Err == nil
		}
		return ra.Latency < rb.Latency
	})
	return res
}

// pick returns the best working endpoint, or why there is none.
func pick(results []ProbeResult) (ProbeResult, error) {
	if len(results) > 0 && results[0].Err == nil {
		return results[0], nil
	}
	for _, r := range results {
		if r.Reachable {
			return ProbeResult{}, ErrKey
		}
	}
	return ProbeResult{}, ErrUnreachable
}

func (e *Engine) candidates() []Endpoint {
	if len(e.Override) > 0 {
		return e.Override
	}
	now := time.Now()
	if e.Now != nil {
		now = e.Now()
	}
	return Candidates(now)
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
		e.report(Status{State: "error", Err: err})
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

func (e *Engine) connect() error {
	best, err := pick(Probe(e.Key, e.candidates()))
	if err != nil {
		return err
	}
	inst, err := startInstance(best.Endpoint, e.Key, e.Mode, e.SocksPort)
	if err != nil {
		return err
	}
	e.mu.Lock()
	old := e.inst
	e.inst, e.cur, e.lat = inst, best.Endpoint, best.Latency
	e.mu.Unlock()
	if old != nil {
		old.Close()
	}
	e.report(Status{State: "connected", Server: best.Endpoint.Server.Name, Latency: best.Latency})
	return nil
}

// watch checks the connection every 30 s; after three failures in a row it picks a server
// again. Traffic counters are reported every 2 s.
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
				if err := e.connect(); err == nil {
					fails = 0
					break
				} else {
					e.report(Status{State: "reconnecting", Err: err})
				}
				select {
				case <-ctx.Done():
				case <-time.After(10 * time.Second):
				}
			}
			continue
		}
		e.mu.Lock()
		up, down := e.counters()
		name, lat := e.cur.Server.Name, e.lat
		e.mu.Unlock()
		e.report(Status{State: "connected", Server: name, Latency: lat, Up: up, Down: down})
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
