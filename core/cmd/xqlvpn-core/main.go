// xqlvpn-core: the 肖勤立VPN engine as a separate program, as the Android app runs it.
//
// What to connect to comes from the environment (and is removed from it at once):
//
//	XQL_KEY=<key> [XQL_FREE=1]   the built-in servers; XQL_FREE: the key is this device's
//	                             free key, signed up first
//	XQL_NODES=<JSON array of share links>   the user's own nodes instead (fastest is used)
//	XQL_ROUTE=smart              split routing: mainland-China destinations go direct, the
//	                             rest through the proxy (default: everything proxied)
//	XQL_ASSET=<dir>              directory with geoip.dat/geosite.dat (needed for XQL_ROUTE=smart)
//
// Commands:
//
//	xqlvpn-core -probe            test every built-in server address, print the results
//	xqlvpn-core -socks 1080       run with only a local SOCKS5 port (tests)
//	XQL_SOCK=<name> xqlvpn-core -android
//	    listen on the abstract unix socket <name>, receive the VpnService TUN descriptor
//	    there (SCM_RIGHTS), then run. Ends when stdin closes (the app went away).
//	xqlvpn-core -tun              Windows (as administrator): the whole computer via Wintun
//	xqlvpn-core -parse            read share links / a subscription / Clash YAML on stdin
//	xqlvpn-core -fetch URL        download a subscription (directly; if that fails and
//	                              XQL_KEY is set, through the built-in servers) and read it
//	xqlvpn-core -test             stdin: JSON array of share links; speed-test each
//
// -endpoint host:port (with -server N) tries only that built-in address, for tests.
//
// Output, one line each:
//
//	STATUS <state> <server> <latency ms> <bytes up> <bytes down>
//	USAGE <used bytes> <quota bytes, 0 = unlimited>
//	ERROR key|unreachable|used_up|pool|node|other <message>
//	PROBE <server> <kind> <address> <ms>|fail <reason>
//	PARSED <JSON {nodes:[{name,link,proto,host,port}], skipped, reasons, subUrl}>
//	SUBINFO <JSON {upload,download,total,expire}>
//	TEST <index> <ms>|fail <reason>
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Freecode100Year/XiaoQinLi-VPN/core/vpn"
)

var outMu sync.Mutex

func out(format string, a ...any) {
	outMu.Lock()
	defer outMu.Unlock()
	fmt.Printf(format+"\n", a...)
}

func errKind(err error) string {
	var ne *vpn.NodeError
	switch {
	case errors.Is(err, vpn.ErrFreeUsedUp):
		return "used_up"
	case errors.Is(err, vpn.ErrFreePool):
		return "pool"
	case errors.Is(err, vpn.ErrKey):
		return "key"
	case errors.Is(err, vpn.ErrUnreachable):
		return "unreachable"
	case errors.As(err, &ne):
		return "node"
	}
	return "other"
}

func main() {
	probe := flag.Bool("probe", false, "test every built-in server address")
	socks := flag.Int("socks", 0, "run with only a local SOCKS5 port")
	android := flag.Bool("android", false, "run with the TUN descriptor sent over XQL_SOCK")
	winTun := flag.Bool("tun", false, "Windows: take over the whole system through a Wintun adapter")
	parse := flag.Bool("parse", false, "read links / a subscription on stdin")
	fetchURL := flag.String("fetch", "", "download and read a subscription")
	test := flag.Bool("test", false, "speed-test the share links (JSON array) on stdin")
	endpoint := flag.String("endpoint", "", "try only host:port (tests)")
	server := flag.Int("server", 1, "with -endpoint: which built-in server it belongs to")
	flag.Parse()

	key := vpn.CleanKey(os.Getenv("XQL_KEY"))
	free := os.Getenv("XQL_FREE") == "1"
	nodesJSON := os.Getenv("XQL_NODES")
	// XQL_ROUTE=smart: China direct, the rest proxied (default: everything proxied).
	route := vpn.RouteGlobal
	if os.Getenv("XQL_ROUTE") == "smart" {
		route = vpn.RouteSmart
	}
	// XQL_ASSET: the directory with geoip.dat/geosite.dat for smart routing.
	vpn.SetGeoAssets(os.Getenv("XQL_ASSET"))
	// XQL_DIR: where the newest signed server list is kept between runs.
	vpn.SetDataDir(os.Getenv("XQL_DIR"))
	for _, k := range []string{"XQL_KEY", "XQL_FREE", "XQL_NODES", "XQL_ROUTE", "XQL_ASSET", "XQL_DIR"} {
		os.Unsetenv(k)
	}

	switch {
	case *parse:
		body, _ := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
		printParsed(vpn.ParseText(body))
		return
	case *fetchURL != "":
		os.Exit(fetchSub(*fetchURL, key, free))
	case *test:
		var links []string
		if err := json.NewDecoder(os.Stdin).Decode(&links); err != nil {
			out("ERROR other bad input")
			os.Exit(2)
		}
		testLinks(links)
		return
	}

	var nodes []vpn.Node
	if nodesJSON != "" {
		var err error
		if nodes, err = readNodes(nodesJSON); err != nil {
			out("ERROR node %s", oneLine(err))
			os.Exit(2)
		}
	} else if key == "" {
		out("ERROR key no key")
		os.Exit(2)
	}
	var override []vpn.Endpoint
	if *endpoint != "" {
		h, p, err := net.SplitHostPort(*endpoint)
		port, _ := strconv.Atoi(p)
		if err != nil || port == 0 || *server < 0 || *server >= len(vpn.Servers()) {
			out("ERROR other bad -endpoint")
			os.Exit(2)
		}
		override = []vpn.Endpoint{{Server: vpn.Servers()[*server], Host: h, Port: port, Kind: "override"}}
	}

	if *probe {
		eps := override
		if eps == nil {
			eps = vpn.Candidates(time.Now())
		}
		for _, r := range vpn.Probe(key, free, eps) {
			if r.Err == nil {
				out("PROBE %s %s %d", r.Name, r.Addr, r.Latency.Milliseconds())
			} else {
				out("PROBE %s %s fail %s", r.Name, r.Addr, oneLine(r.Err))
			}
		}
		return
	}

	mode := vpn.ModeSocks
	if *android {
		fd, err := receiveTun(os.Getenv("XQL_SOCK"))
		if err != nil {
			out("ERROR other tun: %s", oneLine(err))
			os.Exit(1)
		}
		vpn.SetTunFD(fd)
		mode = vpn.ModeAndroid
	} else if *winTun {
		mode = vpn.ModeWindows
	} else if *socks == 0 {
		flag.Usage()
		os.Exit(2)
	}

	e := &vpn.Engine{Key: key, Free: free, Nodes: nodes, Mode: mode, Route: route, SocksPort: *socks, Override: override}
	var lastUsage vpn.Usage
	e.OnStatus = func(s vpn.Status) {
		if s.Usage != nil && *s.Usage != lastUsage {
			lastUsage = *s.Usage
			out("USAGE %d %d", s.Usage.Used, s.Usage.Quota)
		}
		if s.Err != nil && s.State == "error" {
			out("ERROR %s %s", errKind(s.Err), oneLine(s.Err))
			return
		}
		name := s.Server
		if name == "" {
			name = "-"
		}
		out("STATUS %s %s %d %d %d", s.State, strings.ReplaceAll(name, " ", "_"), s.Latency.Milliseconds(), s.Up, s.Down)
	}
	if err := e.Start(); err != nil {
		os.Exit(1)
	}
	// The app closes our stdin to stop us (and the pipe breaks if the app is killed).
	stdin := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, bufio.NewReader(os.Stdin))
		close(stdin)
	}()
	select {
	case <-stdin:
		e.Stop()
	case <-e.Done():
		// Stopped on its own (free traffic used up, key refused): the ERROR line is out.
		os.Exit(1)
	}
}

func readNodes(js string) ([]vpn.Node, error) {
	var links []string
	if err := json.Unmarshal([]byte(js), &links); err != nil {
		return nil, errors.New("节点数据不对")
	}
	var nodes []vpn.Node
	var firstErr error
	for _, l := range links {
		n, err := vpn.ParseLink(l)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 {
		if firstErr == nil {
			firstErr = errors.New("没有节点")
		}
		return nil, firstErr
	}
	return nodes, nil
}

func printParsed(p vpn.Parsed) {
	if p.Nodes == nil {
		p.Nodes = []vpn.Node{}
	}
	js, _ := json.Marshal(p)
	out("PARSED %s", js)
}

// fetchSub downloads a subscription: directly first, then (if a key for the built-in
// servers is known) through them, as subscription sites are often blocked.
func fetchSub(address, key string, free bool) int {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	body, info, err := vpn.FetchSubscription(ctx, address, 0)
	if err != nil && key != "" {
		e := &vpn.Engine{Key: key, Free: free, Mode: vpn.ModeSocks}
		if e.Start() == nil {
			body, info, err = vpn.FetchSubscription(ctx, address, e.ViaSocks())
			e.Stop()
		}
	}
	if err != nil {
		out("ERROR other 下载订阅失败：%s", oneLine(err))
		return 1
	}
	p := vpn.ParseText(body)
	p.SubURL = address
	printParsed(p)
	if info != nil {
		js, _ := json.Marshal(info)
		out("SUBINFO %s", js)
	}
	return 0
}

func testLinks(links []string) {
	idx := make([]int, 0, len(links))
	nodes := make([]vpn.Node, 0, len(links))
	for i, l := range links {
		n, err := vpn.ParseLink(l)
		if err != nil {
			out("TEST %d fail %s", i, oneLine(err))
			continue
		}
		idx = append(idx, i)
		nodes = append(nodes, n)
	}
	for j, r := range vpn.TestNodes(nodes) {
		if r.Err == nil {
			out("TEST %d %d", idx[j], r.Latency.Milliseconds())
		} else {
			out("TEST %d fail %s", idx[j], oneLine(r.Err))
		}
	}
}

func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}
