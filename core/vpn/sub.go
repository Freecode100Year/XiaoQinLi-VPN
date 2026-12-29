package vpn

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ghodss/yaml"
)

const maxSubscription = 8 << 20

// Parsed is what came out of a pasted text, a subscription or a QR code.
type Parsed struct {
	Nodes   []Node   `json:"nodes"`
	Skipped int      `json:"skipped"`           // lines that were links but not usable
	Reasons []string `json:"reasons,omitempty"` // why, one per kind
	SubURL  string   `json:"subUrl,omitempty"`  // the text was a subscription address
}

// IsSubscriptionURL says whether text is the address of a subscription (rather than a
// share link): one http(s) URL with a path or query. An "http://user:pass@host:port"
// HTTP proxy link has neither.
func IsSubscriptionURL(text string) bool {
	text = strings.TrimSpace(text)
	if strings.ContainsAny(text, " \n\t") {
		return false
	}
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	return (u.Path != "" && u.Path != "/") || u.RawQuery != ""
}

// ParseText reads share links (one per line, or the same list in base64) or a Clash YAML
// config. Duplicates are dropped.
func ParseText(body []byte) Parsed {
	text := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if !strings.Contains(text, "://") {
		if dec, err := decodeB64(text); err == nil && strings.Contains(string(dec), "://") {
			text = strings.TrimSpace(string(dec))
		}
	}
	var links []string
	skipped := 0
	if strings.Contains(text, "proxies:") {
		var err error
		links, skipped, err = clashLinks([]byte(text))
		if err != nil {
			return Parsed{Reasons: []string{err.Error()}}
		}
	} else {
		for _, l := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' || r == ' ' || r == '\t' }) {
			if strings.Contains(l, "://") {
				links = append(links, l)
			}
		}
	}
	var res Parsed
	res.Skipped = skipped
	if skipped > 0 {
		res.Reasons = append(res.Reasons, fmt.Sprintf("%d 个是不支持的类型（如 TUIC、AnyTLS、WireGuard）", skipped))
	}
	seen := map[string]bool{}
	why := map[string]bool{}
	for _, l := range links {
		n, err := ParseLink(l)
		if err != nil {
			res.Skipped++
			if !why[err.Error()] && len(res.Reasons) < 6 {
				why[err.Error()] = true
				res.Reasons = append(res.Reasons, err.Error())
			}
			continue
		}
		if seen[n.Link] {
			continue
		}
		seen[n.Link] = true
		res.Nodes = append(res.Nodes, n)
	}
	return res
}

// SubInfo is the provider's "subscription-userinfo" header: traffic and expiry.
type SubInfo struct {
	Upload   int64 `json:"upload,omitempty"`
	Download int64 `json:"download,omitempty"`
	Total    int64 `json:"total,omitempty"`
	Expire   int64 `json:"expire,omitempty"` // unix seconds
}

func parseSubInfo(h string) *SubInfo {
	if h == "" {
		return nil
	}
	var s SubInfo
	for _, part := range strings.Split(h, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		switch strings.ToLower(k) {
		case "upload":
			s.Upload = n
		case "download":
			s.Download = n
		case "total":
			s.Total = n
		case "expire":
			s.Expire = n
		}
	}
	return &s
}

// FetchSubscription downloads a subscription, through the SOCKS5 port viaSocks if > 0.
func FetchSubscription(ctx context.Context, address string, viaSocks int) ([]byte, *SubInfo, error) {
	tr := &http.Transport{}
	if viaSocks > 0 {
		proxy, _ := url.Parse("socks5h://127.0.0.1:" + strconv.Itoa(viaSocks))
		tr.Proxy = http.ProxyURL(proxy)
	}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, errors.New("订阅地址不对")
	}
	// Providers give v2rayN-style clients the plain list of share links.
	req.Header.Set("User-Agent", "v2rayN/7.0")
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("订阅服务器返回 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscription))
	if err != nil {
		return nil, nil, err
	}
	return body, parseSubInfo(resp.Header.Get("Subscription-Userinfo")), nil
}

// ---------------------------------------------------------------- Clash YAML --

// clashLinks turns the "proxies:" of a Clash (Mihomo) config into share links.
func clashLinks(body []byte) ([]string, int, error) {
	js, err := yaml.YAMLToJSON(body)
	if err != nil {
		return nil, 0, errors.New("Clash 配置格式不对")
	}
	var doc struct {
		Proxies []map[string]any `json:"proxies"`
	}
	if err := json.Unmarshal(js, &doc); err != nil {
		return nil, 0, errors.New("Clash 配置格式不对")
	}
	var links []string
	skipped := 0
	for _, p := range doc.Proxies {
		if l := clashLink(p); l != "" {
			links = append(links, l)
		} else {
			skipped++
		}
	}
	return links, skipped, nil
}

type cmap map[string]any

func (m cmap) s(k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	}
	return ""
}

func (m cmap) b(k string) bool { v, _ := m[k].(bool); return v }

func (m cmap) sub(k string) cmap {
	v, _ := m[k].(map[string]any)
	return cmap(v)
}

func (m cmap) list(k string) []string {
	var out []string
	if v, ok := m[k].([]any); ok {
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func hostPortStr(m cmap) string {
	h := m.s("server")
	if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") {
		h = "[" + h + "]"
	}
	return h + ":" + m.s("port")
}

// clashTransport writes the transport and TLS options as share-link parameters.
func clashTransport(m cmap, q url.Values) {
	network := m.s("network")
	switch network {
	case "ws":
		q.Set("type", "ws")
		o := m.sub("ws-opts")
		q.Set("path", o.s("path"))
		if h := o.sub("headers").s("Host"); h != "" {
			q.Set("host", h)
		}
	case "grpc":
		q.Set("type", "grpc")
		q.Set("serviceName", m.sub("grpc-opts").s("grpc-service-name"))
	case "h2", "http":
		q.Set("type", "h2") // not supported any more; ParseLink says so
	case "xhttp":
		q.Set("type", "xhttp")
		o := m.sub("xhttp-opts")
		q.Set("path", o.s("path"))
		if h := o.s("host"); h != "" {
			q.Set("host", h)
		}
		if md := o.s("mode"); md != "" {
			q.Set("mode", md)
		}
	case "", "tcp":
		q.Set("type", "tcp")
	default:
		q.Set("type", network)
	}
	sni := m.s("servername")
	if sni == "" {
		sni = m.s("sni")
	}
	if sni != "" {
		q.Set("sni", sni)
	}
	if fp := m.s("client-fingerprint"); fp != "" {
		q.Set("fp", fp)
	}
	if a := m.list("alpn"); len(a) > 0 {
		q.Set("alpn", strings.Join(a, ","))
	}
	if m.b("skip-cert-verify") {
		q.Set("allowInsecure", "1")
	}
	if r := m.sub("reality-opts"); len(r) > 0 {
		q.Set("security", "reality")
		q.Set("pbk", r.s("public-key"))
		q.Set("sid", r.s("short-id"))
	} else if m.b("tls") {
		q.Set("security", "tls")
	}
}

func clashLink(p map[string]any) string {
	m := cmap(p)
	name := url.PathEscape(m.s("name"))
	switch m.s("type") {
	case "ss":
		if m.s("plugin") != "" {
			return ""
		}
		ui := base64.RawURLEncoding.EncodeToString([]byte(m.s("cipher") + ":" + m.s("password")))
		return "ss://" + ui + "@" + hostPortStr(m) + "#" + name
	case "vmess":
		v := map[string]any{"v": "2", "ps": m.s("name"), "add": m.s("server"), "port": m.s("port"),
			"id": m.s("uuid"), "aid": m.s("alterId"), "scy": m.s("cipher"), "net": m.s("network")}
		if v["net"] == "" {
			v["net"] = "tcp"
		}
		if m.b("tls") {
			v["tls"] = "tls"
		}
		if s := m.s("servername"); s != "" {
			v["sni"] = s
		}
		if fp := m.s("client-fingerprint"); fp != "" {
			v["fp"] = fp
		}
		if m.b("skip-cert-verify") {
			v["allowInsecure"] = "1"
		}
		switch m.s("network") {
		case "ws":
			o := m.sub("ws-opts")
			v["path"], v["host"] = o.s("path"), o.sub("headers").s("Host")
		case "grpc":
			v["path"] = m.sub("grpc-opts").s("grpc-service-name")
		}
		js, _ := json.Marshal(v)
		return "vmess://" + base64.StdEncoding.EncodeToString(js)
	case "vless":
		q := url.Values{}
		q.Set("encryption", "none")
		if f := m.s("flow"); f != "" {
			q.Set("flow", f)
		}
		clashTransport(m, q)
		return "vless://" + m.s("uuid") + "@" + hostPortStr(m) + "?" + q.Encode() + "#" + name
	case "trojan":
		q := url.Values{}
		m["tls"] = true
		clashTransport(m, q)
		return "trojan://" + url.PathEscape(m.s("password")) + "@" + hostPortStr(m) + "?" + q.Encode() + "#" + name
	case "hysteria2":
		q := url.Values{}
		if s := m.s("sni"); s != "" {
			q.Set("sni", s)
		}
		if o := m.s("obfs"); o != "" {
			q.Set("obfs", o)
			q.Set("obfs-password", m.s("obfs-password"))
		}
		if m.b("skip-cert-verify") {
			q.Set("insecure", "1")
		}
		if fp := m.s("fingerprint"); fp != "" {
			q.Set("pinSHA256", fp)
		}
		if m.s("ports") != "" {
			return ""
		}
		return "hysteria2://" + url.PathEscape(m.s("password")) + "@" + hostPortStr(m) + "?" + q.Encode() + "#" + name
	case "socks5", "http":
		scheme := "socks"
		if m.s("type") == "http" {
			scheme = "http"
			if m.b("tls") {
				scheme = "https"
			}
		}
		auth := ""
		if u := m.s("username"); u != "" {
			auth = url.UserPassword(u, m.s("password")).String() + "@"
		}
		return scheme + "://" + auth + hostPortStr(m) + "#" + name
	}
	return ""
}
