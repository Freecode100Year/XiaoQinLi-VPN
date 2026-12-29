// xqlvpn-core: the 肖勤立VPN engine as a separate program, as the Android app runs it.
//
//	XQL_KEY=<key> xqlvpn-core -probe            test every server address, print the results
//	XQL_KEY=<key> xqlvpn-core -socks 1080       run with only a local SOCKS5 port (tests)
//	XQL_KEY=<key> XQL_SOCK=<name> xqlvpn-core -android
//	    listen on the abstract unix socket <name>, receive the VpnService TUN descriptor
//	    there (SCM_RIGHTS), then run. Ends when stdin closes (the app went away).
//
//	XQL_KEY=<key> xqlvpn-core -tun
//	    Windows (as administrator): the whole computer through a Wintun adapter;
//	    wintun.dll must be next to the program.
//
// -endpoint host:port (with -server N) tries only that address, for tests.
//
// Output, one line each:
//
//	STATUS <state> <server> <latency ms> <bytes up> <bytes down>
//	ERROR key|unreachable|other <message>
//	PROBE <server> <kind> <address> <ms>|fail <reason>
package main

import (
	"bufio"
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
	switch {
	case errors.Is(err, vpn.ErrKey):
		return "key"
	case errors.Is(err, vpn.ErrUnreachable):
		return "unreachable"
	}
	return "other"
}

func main() {
	probe := flag.Bool("probe", false, "test every server address")
	socks := flag.Int("socks", 0, "run with only a local SOCKS5 port")
	android := flag.Bool("android", false, "run with the TUN descriptor sent over XQL_SOCK")
	winTun := flag.Bool("tun", false, "Windows: take over the whole system through a Wintun adapter")
	endpoint := flag.String("endpoint", "", "try only host:port (tests)")
	server := flag.Int("server", 1, "with -endpoint: which built-in server it belongs to (0 or 1)")
	flag.Parse()

	key := vpn.CleanKey(os.Getenv("XQL_KEY"))
	os.Unsetenv("XQL_KEY")
	if key == "" {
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
		for _, r := range vpn.Probe(key, eps) {
			if r.Err == nil {
				out("PROBE %s %s %s %d", r.Endpoint.Server.Name, r.Endpoint.Kind, r.Endpoint.HostPort(), r.Latency.Milliseconds())
			} else {
				out("PROBE %s %s %s fail %s", r.Endpoint.Server.Name, r.Endpoint.Kind, r.Endpoint.HostPort(), oneLine(r.Err))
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

	e := &vpn.Engine{Key: key, Mode: mode, SocksPort: *socks, Override: override}
	e.OnStatus = func(s vpn.Status) {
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
	_, _ = io.Copy(io.Discard, bufio.NewReader(os.Stdin))
	e.Stop()
}

func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

