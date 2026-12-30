package vpn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// withTestDirectory swaps in a fresh key, no sources and an empty state.
func withTestDirectory(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	oldKey, oldURLs, oldDoH, oldSys := directoryKey, directoryURLs, dohServers, lookupSystemTXT
	directoryKey, directoryURLs, dohServers = pub, nil, nil
	lookupSystemTXT = func(context.Context, string) ([]string, error) { return nil, os.ErrNotExist }
	dir.Lock()
	oldPath, oldCur := dir.path, dir.cur
	dir.path, dir.cur = "", nil
	dir.Unlock()
	t.Cleanup(func() {
		directoryKey, directoryURLs, dohServers, lookupSystemTXT = oldKey, oldURLs, oldDoH, oldSys
		dir.Lock()
		dir.path, dir.cur = oldPath, oldCur
		dir.Unlock()
	})
	return priv
}

func testServers(prefix string) []Server {
	return []Server{{Name: "测试", Seed: "seed", Prefix: prefix, Port: 2096, SNI: "www.example.com",
		PublicKey: "IAbft5UIPBV2SOHjOSBcZq4uXEDNJifYG5xBF946r0M", ShortID: "01", Tag: "xql-v1"}}
}

func sign(t *testing.T, key ed25519.PrivateKey, issued int64, prefix string) string {
	t.Helper()
	rec, err := SignDirectory(Directory{V: 1, Issued: issued, Servers: testServers(prefix)}, key)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestDirectorySignature(t *testing.T) {
	key := withTestDirectory(t)
	rec := sign(t, key, 100, "2001:db8:5::/64")
	d, err := ParseDirectory(rec + "\n")
	if err != nil || d.Issued != 100 || d.Servers[0].Prefix != "2001:db8:5::/64" {
		t.Fatalf("parse: %v %+v", err, d)
	}
	// The published record does not show the servers.
	box, _ := base64.RawURLEncoding.DecodeString(strings.Split(strings.TrimPrefix(rec, directoryPrefix), ".")[0])
	if strings.Contains(string(box), "2001:db8") || strings.Contains(rec, "2001") {
		t.Fatal("the record is readable")
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := ParseDirectory(sign(t, other, 100, "2001:db8:5::/64")); err == nil {
		t.Fatal("a list signed by another key was taken")
	}
	// Changing one character of the list breaks the signature.
	i := strings.Index(rec, ".") + 10
	bad := rec[:i] + string(rec[i]^1) + rec[i+1:]
	if _, err := ParseDirectory(bad); err == nil {
		t.Fatal("a changed list was taken")
	}
	if _, err := ParseDirectory("hello"); err == nil {
		t.Fatal("junk was taken")
	}
}

func TestDirectoryNewerOnlyAndSaved(t *testing.T) {
	key := withTestDirectory(t)
	if Servers()[0].Name != builtinServers[0].Name {
		t.Fatal("not the built-in servers at first")
	}
	tmp := t.TempDir()
	SetDataDir(tmp)
	d2, _ := ParseDirectory(sign(t, key, 200, "2001:db8:6::/64"))
	if !adopt(d2, sign(t, key, 200, "2001:db8:6::/64")) || Servers()[0].Prefix != "2001:db8:6::/64" {
		t.Fatal("newer list not adopted")
	}
	d1, _ := ParseDirectory(sign(t, key, 150, "2001:db8:7::/64"))
	if adopt(d1, "") || Servers()[0].Prefix != "2001:db8:6::/64" {
		t.Fatal("an older list replaced a newer one")
	}
	// A new start loads the saved list.
	dir.Lock()
	dir.cur = nil
	dir.Unlock()
	SetDataDir(tmp)
	if DirectoryIssued() != 200 {
		t.Fatalf("saved list not loaded (issued %d)", DirectoryIssued())
	}
	if _, err := os.Stat(filepath.Join(tmp, "directory.txt")); err != nil {
		t.Fatal(err)
	}
	// Candidates use the list's rotation tag and skip the missing fixed address.
	c := Candidates(time.Now())
	if len(c) != 2 || c[0].Kind != "today" || !strings.HasPrefix(c[0].Host, "2001:db8:6:0:") {
		t.Fatalf("candidates %+v", c)
	}
}

func TestRefreshDirectoryHTTPAndDoH(t *testing.T) {
	key := withTestDirectory(t)
	httpRec := sign(t, key, 300, "2001:db8:8::/64")
	dohRec := sign(t, key, 400, "2001:db8:9::/64") // newest: from DNS
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, httpRec+"\n")
	}))
	defer files.Close()
	doh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q dnsmessage.Message
		if err := q.Unpack(b); err != nil || len(q.Questions) != 1 || q.Questions[0].Type != dnsmessage.TypeTXT {
			http.Error(w, "bad query", 400)
			return
		}
		// TXT strings are at most 255 bytes: the record comes in pieces.
		var parts []string
		for s := dohRec; s != ""; {
			n := min(255, len(s))
			parts, s = append(parts, s[:n]), s[n:]
		}
		m := dnsmessage.Message{Header: dnsmessage.Header{ID: q.ID, Response: true}, Questions: q.Questions,
			Answers: []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Questions[0].Name,
				Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET, TTL: 60}, Body: &dnsmessage.TXTResource{TXT: parts}}}}
		out, _ := m.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		w.Write(out)
	}))
	defer doh.Close()
	directoryURLs = []string{files.URL, "http://127.0.0.1:1/nothing"}
	dohServers = []string{doh.URL}
	if !RefreshDirectory(context.Background()) {
		t.Fatal("no list adopted")
	}
	if DirectoryIssued() != 400 {
		t.Fatalf("issued %d, want 400", DirectoryIssued())
	}
	if RefreshDirectory(context.Background()) {
		t.Fatal("the same list counted as a change")
	}
}

func TestDirectoryPieces(t *testing.T) {
	key := withTestDirectory(t)
	rec := sign(t, key, 500, "2001:db8:a::/64")
	pieces := DirectoryPieces(rec)
	if len(pieces) < 2 {
		t.Fatalf("%d pieces", len(pieces))
	}
	zone := map[string][]string{}
	for i, p := range pieces {
		if len(p) > 360 {
			t.Fatalf("piece %d is %d long", i+1, len(p))
		}
		zone[fmt.Sprintf("_p%d.%s", i+1, DirectoryName)] = []string{"v=spf1 -all", p}
	}
	lookup := func(_ context.Context, name string) ([]string, error) { return zone[name], nil }
	recs, err := dnsRecord(context.Background(), DirectoryName, lookup)
	if err != nil || len(recs) != 1 || recs[0] != rec {
		t.Fatalf("pieces joined wrong: %v", err)
	}
	// The whole record wins when it is there.
	zone[DirectoryName] = []string{rec}
	if recs, _ := dnsRecord(context.Background(), DirectoryName, lookup); len(recs) != 1 || recs[0] != rec {
		t.Fatal("whole record not used")
	}
	// A missing piece is an error, not a broken record.
	delete(zone, DirectoryName)
	delete(zone, fmt.Sprintf("_p%d.%s", len(pieces), DirectoryName))
	if _, err := dnsRecord(context.Background(), DirectoryName, lookup); err == nil {
		t.Fatal("missing piece not noticed")
	}
}
