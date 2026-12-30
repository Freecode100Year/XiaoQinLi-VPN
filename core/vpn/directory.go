package vpn

// The server directory: a signed list of the built-in servers, published outside the app
// (DNS TXT records and a few HTTPS mirrors). When a server's addresses are blocked it can
// move to new ones and every installed app follows, without a new release.
//
// A record is "xql1." + base64url(nonce + AES-GCM ciphertext) + "." + base64url(ed25519
// signature of those bytes). The plaintext is {"v":1,"issued":<unix seconds>,"servers":[...]}.
// It is encrypted with directorySecret, which is built into the release apps like the
// servers themselves (servers_real.go, not in git), so the published copies say nothing
// to someone without the app. A list is only taken if it is signed by directoryKey and is
// newer than the one in use, so nobody can hand the app other servers or an old list.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// directoryKey checks the lists. The private half is kept on the server, never in git.
var directoryKey = mustKey("VLB1eN17n25pUnX1Zwj859_ni7MD30HYIYAbJ5kQYus")

// directoryNames are the DNS names whose TXT records hold the same list. The app queries
// all of them; a neutral domain (wanmei.dynv6.net) keeps working where freedom8964.com is
// poisoned. Some resolvers drop answers longer than a UDP packet, so each record is also
// published in pieces of at most 350 characters: TXT "1/3:<piece>" at _p1.<name>,
// "2/3:..." at _p2.<name>, and so on.
var directoryNames = []string{
	"_xql.freedom8964.com",
	"_xql.wanmei.dynv6.net",
}

// DirectoryName is the primary name (used by the publish tool's single-name mode).
const DirectoryName = "_xql.freedom8964.com"

// directoryPieceMax bounds the number of pieces (a record is about 900 characters).
const directoryPieceMax = 8

// directoryURLs are HTTPS copies of the record (the same one line).
var directoryURLs = []string{
	"https://dl.freedom8964.com/xqlvpn/directory.txt",
	"https://cdn.jsdelivr.net/gh/Freecode100Year/XiaoQinLi-VPN@main/directory.txt",
	"https://raw.githubusercontent.com/Freecode100Year/XiaoQinLi-VPN/main/directory.txt",
}

// dohServers answer DNS queries over HTTPS (RFC 8484), for networks whose own DNS lies.
// The first two are run from mainland China and are reachable there.
var dohServers = []string{
	"https://dns.alidns.com/dns-query",
	"https://doh.pub/dns-query",
	"https://cloudflare-dns.com/dns-query",
	"https://dns.google/dns-query",
}

const directoryPrefix = "xql1."

func mustKey(s string) ed25519.PublicKey {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		panic("bad directory key")
	}
	return ed25519.PublicKey(b)
}

// Directory is one signed list.
type Directory struct {
	V       int      `json:"v"`
	Issued  int64    `json:"issued"`
	Servers []Server `json:"servers"`
}

// SignDirectory makes a record (used by the server tool and the tests).
func SignDirectory(d Directory, key ed25519.PrivateKey) (string, error) {
	js, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	aead, err := directoryAEAD()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	box := aead.Seal(nonce, nonce, js, []byte(directoryPrefix))
	sig := ed25519.Sign(key, box)
	return directoryPrefix + base64.RawURLEncoding.EncodeToString(box) + "." +
		base64.RawURLEncoding.EncodeToString(sig), nil
}

// DirectorySecretIsPlaceholder: this build has no real list key (not a release build).
func DirectorySecretIsPlaceholder() bool { return strings.Trim(directorySecret, "A") == "" }

func directoryAEAD() (cipher.AEAD, error) {
	k, err := base64.RawURLEncoding.DecodeString(directorySecret)
	if err != nil || len(k) != 32 {
		return nil, errors.New("bad directory secret")
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// ParseDirectory checks a record and returns its list.
func ParseDirectory(rec string) (*Directory, error) {
	rec = strings.TrimSpace(rec)
	if !strings.HasPrefix(rec, directoryPrefix) {
		return nil, errors.New("not a directory record")
	}
	parts := strings.Split(rec[len(directoryPrefix):], ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed directory record")
	}
	box, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	sig, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err1 != nil || err2 != nil {
		return nil, errors.New("malformed directory record")
	}
	if !ed25519.Verify(directoryKey, box, sig) {
		return nil, errors.New("directory signature does not match")
	}
	aead, err := directoryAEAD()
	if err != nil {
		return nil, err
	}
	if len(box) < aead.NonceSize() {
		return nil, errors.New("malformed directory record")
	}
	js, err := aead.Open(nil, box[:aead.NonceSize()], box[aead.NonceSize():], []byte(directoryPrefix))
	if err != nil {
		return nil, errors.New("directory record is for another build")
	}
	var d Directory
	if err := json.Unmarshal(js, &d); err != nil {
		return nil, err
	}
	if d.V != 1 || len(d.Servers) == 0 {
		return nil, fmt.Errorf("unsupported directory (v%d, %d servers)", d.V, len(d.Servers))
	}
	for _, s := range d.Servers {
		if _, err := netip.ParsePrefix(s.Prefix); err != nil || s.Port <= 0 || s.PublicKey == "" {
			return nil, fmt.Errorf("bad server %q in directory", s.Name)
		}
	}
	return &d, nil
}

var dir struct {
	sync.Mutex
	path    string     // the saved copy; "" until SetDataDir
	cur     *Directory // nil: the built-in list
	running chan struct{}
}

// SetDataDir says where the app keeps its files, and loads the list saved there last time.
func SetDataDir(path string) {
	if path == "" {
		return
	}
	_ = os.MkdirAll(path, 0o700)
	p := filepath.Join(path, "directory.txt")
	dir.Lock()
	dir.path = p
	dir.Unlock()
	if b, err := os.ReadFile(p); err == nil {
		if d, err := ParseDirectory(string(b)); err == nil {
			adopt(d, "")
		}
	}
}

// Servers lists the built-in servers: the newest signed list, else the ones built in.
func Servers() []Server {
	dir.Lock()
	defer dir.Unlock()
	if dir.cur != nil {
		return dir.cur.Servers
	}
	return builtinServers
}

// DirectoryIssued is the time of the list in use (0: the built-in one).
func DirectoryIssued() int64 {
	dir.Lock()
	defer dir.Unlock()
	if dir.cur == nil {
		return 0
	}
	return dir.cur.Issued
}

// adopt switches to d if it is newer, saving rec; it reports whether it switched.
func adopt(d *Directory, rec string) bool {
	dir.Lock()
	defer dir.Unlock()
	if dir.cur != nil && d.Issued <= dir.cur.Issued {
		return false
	}
	dir.cur = d
	if rec != "" && dir.path != "" {
		tmp := dir.path + ".tmp"
		if os.WriteFile(tmp, []byte(rec+"\n"), 0o600) == nil {
			_ = os.Rename(tmp, dir.path)
		}
	}
	return true
}

// RefreshDirectory asks every source at once and adopts the newest valid list. It reports
// whether the list changed. Calls while one is running wait for it.
func RefreshDirectory(ctx context.Context) bool { return refreshDirectory(ctx, 0) }

// RefreshDirectoryVia does the same through the SOCKS proxy of a running connection (the
// sources may be blocked outside it). The system's DNS is not asked then.
func RefreshDirectoryVia(ctx context.Context, socksPort int) bool {
	return refreshDirectory(ctx, socksPort)
}

func refreshDirectory(ctx context.Context, socksPort int) bool {
	dir.Lock()
	if ch := dir.running; ch != nil {
		dir.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		return false
	}
	ch := make(chan struct{})
	dir.running = ch
	before := dir.cur
	dir.Unlock()
	defer func() {
		dir.Lock()
		dir.running = nil
		dir.Unlock()
		close(ch)
	}()

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	recs := make(chan string, 16)
	var wg sync.WaitGroup
	src := func(f func(context.Context) ([]string, error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rs, err := f(ctx); err == nil {
				for _, r := range rs {
					recs <- r
				}
			}
		}()
	}
	client := dirClient
	if socksPort > 0 {
		proxy, _ := neturl.Parse(fmt.Sprintf("socks5h://127.0.0.1:%d", socksPort))
		client = &http.Client{Timeout: 15 * time.Second,
			Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	} else {
		for _, name := range directoryNames {
			name := name
			src(func(ctx context.Context) ([]string, error) { return dnsRecord(ctx, name, lookupSystemTXT) })
		}
	}
	for _, u := range dohServers {
		u := u
		for _, name := range directoryNames {
			name := name
			src(func(ctx context.Context) ([]string, error) {
				return dnsRecord(ctx, name, func(ctx context.Context, n string) ([]string, error) {
					return lookupDoH(ctx, client, u, n)
				})
			})
		}
	}
	for _, u := range directoryURLs {
		u := u
		src(func(ctx context.Context) ([]string, error) { return fetchRecord(ctx, client, u) })
	}
	go func() { wg.Wait(); close(recs) }()

	var best *Directory
	var bestRec string
	var grace *time.Timer
	for r := range recs {
		d, err := ParseDirectory(r)
		if err != nil {
			continue
		}
		if best == nil || d.Issued > best.Issued {
			best, bestRec = d, strings.TrimSpace(r)
		}
		// A newer list is here: give the other sources two more seconds (a mirror may be
		// stale), then stop waiting for slow ones.
		if (before == nil || best.Issued > before.Issued) && grace == nil {
			grace = time.AfterFunc(2*time.Second, cancel)
		}
	}
	if grace != nil {
		grace.Stop()
	}
	return best != nil && adopt(best, bestRec)
}

var lookupSystemTXT = func(ctx context.Context, name string) ([]string, error) {
	return net.DefaultResolver.LookupTXT(ctx, name)
}

// dnsRecord gets the record for one name from one resolver: whole if it can, else pieces.
func dnsRecord(ctx context.Context, name string, lookup func(context.Context, string) ([]string, error)) ([]string, error) {
	type answer struct {
		recs []string
		err  error
	}
	whole, first := make(chan answer, 1), make(chan answer, 1)
	go func() { r, err := lookup(ctx, name); whole <- answer{r, err} }()
	go func() { r, err := lookup(ctx, "_p1."+name); first <- answer{r, err} }()
	w := <-whole
	for _, r := range w.recs {
		if strings.HasPrefix(strings.TrimSpace(r), directoryPrefix) {
			return w.recs, nil
		}
	}
	f := <-first
	if f.err != nil {
		if w.err != nil {
			return nil, w.err
		}
		return nil, f.err
	}
	n, p1, ok := parsePiece(f.recs, 1)
	if !ok {
		return nil, errors.New("no directory record")
	}
	pieces := make([]string, n)
	pieces[0] = p1
	errs := make(chan error, n)
	for i := 2; i <= n; i++ {
		i := i
		go func() {
			r, err := lookup(ctx, fmt.Sprintf("_p%d.%s", i, name))
			if err == nil {
				if m, p, ok := parsePiece(r, i); ok && m == n {
					pieces[i-1] = p
				} else {
					err = fmt.Errorf("directory piece %d missing", i)
				}
			}
			errs <- err
		}()
	}
	for i := 2; i <= n; i++ {
		if err := <-errs; err != nil {
			return nil, err
		}
	}
	return []string{strings.Join(pieces, "")}, nil
}

// parsePiece finds piece i ("i/n:text") among TXT answers.
func parsePiece(recs []string, i int) (n int, text string, ok bool) {
	for _, r := range recs {
		var k int
		head, body, found := strings.Cut(strings.TrimSpace(r), ":")
		if !found {
			continue
		}
		if _, err := fmt.Sscanf(head, "%d/%d", &k, &n); err == nil && k == i && n >= 1 && n <= directoryPieceMax {
			return n, body, true
		}
	}
	return 0, "", false
}

// DirectoryPieces splits a record for publishing (see DirectoryName).
func DirectoryPieces(rec string) []string {
	const size = 350
	var out []string
	for s := rec; s != ""; {
		k := min(size, len(s))
		out, s = append(out, s[:k]), s[k:]
	}
	for i := range out {
		out[i] = fmt.Sprintf("%d/%d:%s", i+1, len(out), out[i])
	}
	return out
}

var dirClient = &http.Client{Timeout: 15 * time.Second}

func fetchRecord(ctx context.Context, client *http.Client, url string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	return []string{string(b)}, nil
}

// lookupDoH asks one DNS-over-HTTPS server for the TXT records of name.
func lookupDoH(ctx context.Context, client *http.Client, url, name string) ([]string, error) {
	n, err := dnsmessage.NewName(name + ".")
	if err != nil {
		return nil, err
	}
	q := dnsmessage.Message{
		Header:    dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: n, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}},
	}
	wire, err := q.Pack()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(wire))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	// Read only the answers: some servers add records after them that the parser
	// does not know.
	var p dnsmessage.Parser
	if _, err := p.Start(b); err != nil {
		return nil, err
	}
	if err := p.SkipAllQuestions(); err != nil {
		return nil, err
	}
	var out []string
	for {
		h, err := p.AnswerHeader()
		if err == dnsmessage.ErrSectionDone {
			break
		}
		if err != nil {
			return out, err
		}
		if h.Type != dnsmessage.TypeTXT {
			if err := p.SkipAnswer(); err != nil {
				return out, err
			}
			continue
		}
		t, err := p.TXTResource()
		if err != nil {
			return out, err
		}
		out = append(out, strings.Join(t.TXT, ""))
	}
	return out, nil
}
