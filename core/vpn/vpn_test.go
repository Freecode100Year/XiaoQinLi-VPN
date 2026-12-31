package vpn

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
)

const testKey = "2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab"

func TestConfigsLoad(t *testing.T) {
	ep := Candidates(time.Now())[0]
	for _, m := range []Mode{ModeSocks, ModeAndroid, ModeWindows} {
		js, err := buildConfig(proxyOutbound(ep, testKey), m, RouteGlobal, 10808)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := core.LoadConfig("json", bytes.NewReader(js)); err != nil {
			t.Fatalf("mode %d: %v\n%s", m, err, js)
		}
	}
	if _, err := buildConfig(nil, ModeSocks, RouteGlobal, 1); err == nil {
		t.Fatal("empty outbound accepted")
	}
}

func TestSmartRouting(t *testing.T) {
	ep := Candidates(time.Now())[0]
	out := proxyOutbound(ep, testKey)

	// Without the geo assets, smart falls back to global: no "direct" outbound, no geo rules.
	geoAssetsReady = false
	js, err := buildConfig(out, ModeAndroid, RouteSmart, 10808)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(js, []byte("geosite:cn")) || bytes.Contains(js, []byte(`"direct"`)) {
		t.Fatalf("smart routing without assets should fall back to global:\n%s", js)
	}

	// With the assets present, smart adds the direct outbound and the China rules.
	geoAssetsReady = true
	defer func() { geoAssetsReady = false }()
	js, err = buildConfig(out, ModeAndroid, RouteSmart, 10808)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"direct"`, "geosite:cn", "geoip:cn", "IPIfNonMatch"} {
		if !bytes.Contains(js, []byte(want)) {
			t.Fatalf("smart config missing %q:\n%s", want, js)
		}
	}
}

func TestCandidates(t *testing.T) {
	// 2026-12-28 15:59 New York is still the period of 12-27; 16:00 starts 12-28.
	ny, _ := time.LoadLocation("America/New_York")
	before := Candidates(time.Date(2026, 12, 28, 15, 59, 0, 0, ny))
	after := Candidates(time.Date(2026, 12, 28, 16, 0, 0, 0, ny))
	if len(after) != 3*len(Servers()) {
		t.Fatalf("%d candidates", len(after))
	}
	if before[0].Host == after[0].Host || before[0].Host != after[1].Host {
		t.Fatalf("rotation at 16:00 wrong: before %s, after today %s yesterday %s", before[0].Host, after[0].Host, after[1].Host)
	}
	for _, c := range after {
		if c.Kind == "fixed" && c.Host != c.Server.Fixed {
			t.Fatal("fixed address wrong")
		}
	}
}

func TestKeys(t *testing.T) {
	if k := CleanKey(" 2B7E3A1C-9D4F-4E5A-8B6C-\n0123456789AB "); k != testKey || !ValidKey(k) {
		t.Fatalf("clean %q", k)
	}
	for _, bad := range []string{"", "hello", testKey[:35], testKey + "0", "2b7e3a1c_9d4f-4e5a-8b6c-0123456789ab", "zb7e3a1c-9d4f-4e5a-8b6c-0123456789ab"} {
		if ValidKey(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestPick(t *testing.T) {
	b := target{builtin: true}
	if _, err := pick([]ProbeResult{{t: b, Reachable: true, Err: errors.New("x")}}); err != ErrKey {
		t.Fatalf("reachable but refused: %v", err)
	}
	if _, err := pick([]ProbeResult{{t: b, Err: errors.New("x")}}); err != ErrUnreachable {
		t.Fatalf("unreachable: %v", err)
	}
	if _, err := pick([]ProbeResult{{t: b, Err: errors.New("x")}, {t: b, Reachable: true, Err: ErrFreeUsedUp}}); err != ErrFreeUsedUp {
		t.Fatalf("used up: %v", err)
	}
	if _, err := pick([]ProbeResult{{t: b, Reachable: true, Err: ErrFreePool}}); err != ErrFreePool {
		t.Fatalf("pool: %v", err)
	}
	if r, err := pick([]ProbeResult{{t: b, Err: errors.New("x")}, {t: b, Latency: 5}}); err != nil || r.Latency != 5 {
		t.Fatal("working endpoint not picked")
	}
	var ne *NodeError
	if _, err := pick([]ProbeResult{{t: target{}, Err: errors.New("dial tcp 1.2.3.4:5: i/o timeout")}}); !errors.As(err, &ne) || ne.Err.Error() != "超时" {
		t.Fatalf("node error: %v", err)
	}
	if !Fatal(ErrKey) || !Fatal(ErrFreePool) || Fatal(ErrUnreachable) {
		t.Fatal("Fatal")
	}
}

func TestNewKey(t *testing.T) {
	a, b := NewKey(), NewKey()
	if !ValidKey(a) || a == b || a[14] != '4' {
		t.Fatalf("%s %s", a, b)
	}
}
