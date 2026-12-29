package vpn

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // America/New_York on Windows and Android too
)

// The servers move their entry address every day at 16:00 New York time (DST included),
// to an address derived from the seed: the same formula as UltraLightBrowser's
// warp/rotate.go ("ulb-line-v3") and the servers' ulb-line-ipv6 script. Yesterday's
// address keeps answering, so clocks that are a little off still work.

const rotateHour = 16

var eastern = func() *time.Location {
	if l, err := time.LoadLocation("America/New_York"); err == nil {
		return l
	}
	return time.FixedZone("EST", -5*3600)
}()

func rotatePeriod(t time.Time) int64 {
	lt := t.In(eastern)
	y, m, d := lt.Date()
	if lt.Hour() < rotateHour {
		d--
	}
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
}

func addrFor(prefix netip.Prefix, tag, seed string, period int64) netip.Addr {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", tag, strings.ToLower(seed), period)))
	b := prefix.Masked().Addr().As16()
	copy(b[8:], sum[:8])
	if binary.BigEndian.Uint64(b[8:]) == 0 {
		b[15] = 1
	}
	return netip.AddrFrom16(b)
}

// Endpoint is one address of one server.
type Endpoint struct {
	Server Server
	Host   string // IP literal
	Port   int
	Kind   string // "today", "yesterday", "fixed", "override"
}

func (e Endpoint) HostPort() string { return net.JoinHostPort(e.Host, strconv.Itoa(e.Port)) }

// Candidates lists every address worth trying, today's first.
func Candidates(now time.Time) []Endpoint {
	var out []Endpoint
	n := rotatePeriod(now)
	for _, s := range Servers() {
		p, err := netip.ParsePrefix(s.Prefix)
		if err != nil {
			continue
		}
		tag := s.Tag
		if tag == "" {
			tag = "ulb-line-v3"
		}
		out = append(out,
			Endpoint{s, addrFor(p, tag, s.Seed, n).String(), s.Port, "today"},
			Endpoint{s, addrFor(p, tag, s.Seed, n-1).String(), s.Port, "yesterday"},
		)
		if s.Fixed != "" {
			out = append(out, Endpoint{s, s.Fixed, s.Port, "fixed"})
		}
	}
	return out
}
