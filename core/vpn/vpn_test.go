package vpn

import (
	"bytes"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
)

const testKey = "2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab"

func TestConfigsLoad(t *testing.T) {
	ep := Candidates(time.Now())[0]
	for _, m := range []Mode{ModeSocks, ModeAndroid, ModeWindows} {
		js, err := buildConfig(ep, testKey, m, 10808)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := core.LoadConfig("json", bytes.NewReader(js)); err != nil {
			t.Fatalf("mode %d: %v\n%s", m, err, js)
		}
	}
	if _, err := buildConfig(ep, "", ModeSocks, 1); err == nil {
		t.Fatal("empty key accepted")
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
	ep := Endpoint{}
	if _, err := pick([]ProbeResult{{Endpoint: ep, Reachable: true, Err: ErrKey}}); err != ErrKey {
		t.Fatalf("reachable but refused: %v", err)
	}
	if _, err := pick([]ProbeResult{{Endpoint: ep, Err: ErrUnreachable}}); err != ErrUnreachable {
		t.Fatalf("unreachable: %v", err)
	}
	if r, err := pick([]ProbeResult{{Endpoint: ep, Latency: 5}}); err != nil || r.Latency != 5 {
		t.Fatal("working endpoint not picked")
	}
}
