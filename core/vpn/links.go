package vpn

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/xtls/xray-core/core"
)

// Node is one server the user added: a share link and what it says.
type Node struct {
	Name  string `json:"name"`
	Link  string `json:"link"`
	Proto string `json:"proto"` // vless, vmess, trojan, ss, hysteria2, socks, http
	Host  string `json:"host"`
	Port  int    `json:"port"`

	out map[string]any // Xray outbound, without "tag"
}

// UDP reports whether the node is reached over UDP (no TCP pre-check possible).
func (n Node) UDP() bool { return n.Proto == "hysteria2" }

func (n Node) HostPort() string { return net.JoinHostPort(n.Host, strconv.Itoa(n.Port)) }

// ErrInsecure is for links that ask to skip the server's certificate check, which Xray no
// longer does (and which would let anyone on the way read the traffic).
var ErrInsecure = errors.New("这个节点要求跳过证书验证（insecure），不安全，不支持")

// ParseLink reads one share link.
func ParseLink(link string) (Node, error) {
	link = strings.TrimSpace(link)
	scheme, _, ok := strings.Cut(link, "://")
	if !ok {
		return Node{}, errors.New("不是分享链接")
	}
	var n Node
	var err error
	switch strings.ToLower(scheme) {
	case "vless":
		n, err = parseVless(link)
	case "vmess":
		n, err = parseVmess(link)
	case "trojan":
		n, err = parseTrojan(link)
	case "ss":
		n, err = parseSS(link)
	case "hysteria2", "hy2":
		n, err = parseHysteria2(link)
	case "socks", "socks5", "socks5h":
		n, err = parseProxy(link, "socks")
	case "http", "https":
		n, err = parseProxy(link, "http")
	default:
		return Node{}, fmt.Errorf("不支持 %s:// 链接", scheme)
	}
	if err != nil {
		return Node{}, err
	}
	n.Link = link
	if err := xrayAccepts(n.out); err != nil {
		return Node{}, err
	}
	if n.Name == "" {
		n.Name = n.HostPort()
	}
	n.Name = cleanName(n.Name)
	return n, nil
}

// xrayAccepts lets Xray's own config reader check the outbound.
func xrayAccepts(out map[string]any) error {
	js, err := buildConfig(out, ModeSocks, RouteGlobal, 1)
	if err == nil {
		_, err = core.LoadConfig("json", bytes.NewReader(js))
	}
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "without TLS or other encryption is prohibited") {
		return errors.New("这个 VLESS 节点没有加密（没有 TLS / REALITY），不安全，不支持")
	}
	if i := strings.LastIndex(msg, " > "); i >= 0 {
		msg = msg[i+3:]
	}
	return errors.New("内核不接受这个节点：" + msg)
}

func cleanName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

type params map[string]string

func (p params) get(k string) string { return strings.TrimSpace(p[k]) }

func (p params) flag(k string) bool {
	v := strings.ToLower(p.get(k))
	return v == "1" || v == "true" || v == "yes"
}

func queryParams(raw string) params {
	p := params{}
	v, _ := url.ParseQuery(raw)
	for k, vs := range v {
		if len(vs) > 0 {
			p[k] = vs[0]
		}
	}
	return p
}

func hostPort(u *url.URL) (string, int, error) {
	host := u.Hostname()
	port, err := strconv.Atoi(u.Port())
	if host == "" || err != nil || port <= 0 || port > 65535 {
		return "", 0, errors.New("链接里的地址或端口不对")
	}
	return host, port, nil
}

func fragment(u *url.URL) string {
	if u.Fragment != "" {
		return u.Fragment
	}
	return ""
}

func parseVless(link string) (Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return Node{}, errors.New("链接格式不对")
	}
	host, port, err := hostPort(u)
	if err != nil {
		return Node{}, err
	}
	id := u.User.Username()
	if id == "" {
		return Node{}, errors.New("链接里没有用户 ID")
	}
	p := queryParams(u.RawQuery)
	if e := p.get("encryption"); e != "" && e != "none" {
		return Node{}, fmt.Errorf("不支持 VLESS 加密方式 %q", e)
	}
	stream, err := streamSettings(p, host, "none")
	if err != nil {
		return Node{}, err
	}
	settings := map[string]any{"address": host, "port": port, "id": id, "encryption": "none"}
	if f := p.get("flow"); f != "" {
		settings["flow"] = f
	}
	return Node{Name: fragment(u), Proto: "vless", Host: host, Port: port,
		out: map[string]any{"protocol": "vless", "settings": settings, "streamSettings": stream}}, nil
}

func parseTrojan(link string) (Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return Node{}, errors.New("链接格式不对")
	}
	host, port, err := hostPort(u)
	if err != nil {
		return Node{}, err
	}
	pass := u.User.Username()
	if pass == "" {
		return Node{}, errors.New("链接里没有密码")
	}
	p := queryParams(u.RawQuery)
	stream, err := streamSettings(p, host, "tls")
	if err != nil {
		return Node{}, err
	}
	return Node{Name: fragment(u), Proto: "trojan", Host: host, Port: port,
		out: map[string]any{"protocol": "trojan",
			"settings":       map[string]any{"address": host, "port": port, "password": pass},
			"streamSettings": stream}}, nil
}

// vmess://base64(JSON), the v2rayN form.
func parseVmess(link string) (Node, error) {
	body := strings.TrimPrefix(strings.TrimPrefix(link, "vmess://"), "VMESS://")
	if i := strings.IndexByte(body, '#'); i >= 0 {
		body = body[:i]
	}
	raw, err := decodeB64(body)
	if err != nil {
		return Node{}, errors.New("VMess 链接不是 v2rayN 格式")
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return Node{}, errors.New("VMess 链接不是 v2rayN 格式")
	}
	str := func(k string) string {
		switch x := v[k].(type) {
		case string:
			return strings.TrimSpace(x)
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64)
		}
		return ""
	}
	host := str("add")
	port, _ := strconv.Atoi(str("port"))
	if host == "" || port <= 0 || port > 65535 {
		return Node{}, errors.New("链接里的地址或端口不对")
	}
	if aid, _ := strconv.Atoi(str("aid")); aid > 0 {
		return Node{}, errors.New("不支持旧式 VMess（alterId 大于 0）")
	}
	p := params{"type": str("net"), "host": str("host"), "path": str("path"), "sni": str("sni"),
		"alpn": str("alpn"), "fp": str("fp"), "headerType": str("type"), "serviceName": str("path")}
	if str("net") == "grpc" {
		p["path"] = ""
	}
	if t := str("tls"); t == "tls" || t == "reality" {
		p["security"] = t
		p["pbk"], p["sid"] = str("pbk"), str("sid")
	}
	if str("allowInsecure") == "1" || str("allowInsecure") == "true" {
		p["allowInsecure"] = "1"
	}
	stream, err := streamSettings(p, host, "none")
	if err != nil {
		return Node{}, err
	}
	sec := str("scy")
	if sec == "" {
		sec = "auto"
	}
	return Node{Name: str("ps"), Proto: "vmess", Host: host, Port: port,
		out: map[string]any{"protocol": "vmess",
			"settings":       map[string]any{"address": host, "port": port, "id": str("id"), "security": sec},
			"streamSettings": stream}}, nil
}

var ssMethods = map[string]bool{
	"aes-128-gcm": true, "aes-256-gcm": true, "chacha20-poly1305": true, "chacha20-ietf-poly1305": true,
	"xchacha20-poly1305": true, "xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true, "2022-blake3-chacha20-poly1305": true,
	"none": true, "plain": true,
}

// ss://base64(method:password)@host:port#name (SIP002) or ss://base64(method:password@host:port)#name.
func parseSS(link string) (Node, error) {
	rest := link[len("ss://"):]
	name := ""
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		name, _ = url.PathUnescape(rest[i+1:])
		rest = rest[:i]
	}
	if !strings.Contains(rest, "@") {
		dec, err := decodeB64(strings.SplitN(rest, "?", 2)[0])
		if err != nil {
			return Node{}, errors.New("Shadowsocks 链接格式不对")
		}
		rest = string(dec)
	}
	u, err := url.Parse("ss://" + rest)
	if err != nil {
		return Node{}, errors.New("Shadowsocks 链接格式不对")
	}
	host, port, err := hostPort(u)
	if err != nil {
		return Node{}, err
	}
	method, pass := u.User.Username(), ""
	if pw, ok := u.User.Password(); ok {
		pass = pw
	} else if dec, err := decodeB64(method); err == nil {
		method, pass, _ = strings.Cut(string(dec), ":")
	}
	method = strings.ToLower(method)
	if !ssMethods[method] {
		return Node{}, fmt.Errorf("不支持 Shadowsocks 加密方式 %q", method)
	}
	if pl := queryParams(u.RawQuery).get("plugin"); pl != "" {
		return Node{}, errors.New("不支持带插件（plugin）的 Shadowsocks 节点")
	}
	return Node{Name: name, Proto: "ss", Host: host, Port: port,
		out: map[string]any{"protocol": "shadowsocks",
			"settings": map[string]any{"address": host, "port": port, "method": method, "password": pass}}}, nil
}

func parseHysteria2(link string) (Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return Node{}, errors.New("链接格式不对")
	}
	host, port, err := hostPort(u)
	if err != nil {
		// Port hopping ("443,5000-6000") is not supported; nor is a missing port.
		return Node{}, errors.New("链接里的地址或端口不对（不支持多端口）")
	}
	auth := u.User.Username()
	if pw, ok := u.User.Password(); ok {
		auth += ":" + pw
	}
	p := queryParams(u.RawQuery)
	sni := p.get("sni")
	if sni == "" {
		sni = p.get("peer")
	}
	if sni == "" && net.ParseIP(host) == nil {
		sni = host
	}
	tls := map[string]any{"serverName": sni, "alpn": []string{"h3"}}
	if pin := p.get("pinSHA256"); pin != "" {
		tls["pinnedPeerCertSha256"] = strings.ReplaceAll(strings.ToLower(pin), ":", "")
	} else if p.flag("insecure") || p.flag("allowInsecure") {
		return Node{}, ErrInsecure
	}
	stream := map[string]any{
		"network":          "hysteria",
		"hysteriaSettings": map[string]any{"version": 2, "auth": auth, "udpIdleTimeout": 60},
		"security":         "tls",
		"tlsSettings":      tls,
	}
	switch o := strings.ToLower(p.get("obfs")); o {
	case "", "none":
	case "salamander":
		stream["finalmask"] = map[string]any{"udp": []map[string]any{
			{"type": "salamander", "settings": map[string]any{"password": p.get("obfs-password")}}}}
	default:
		return Node{}, fmt.Errorf("不支持 Hysteria2 混淆方式 %q", o)
	}
	return Node{Name: fragment(u), Proto: "hysteria2", Host: host, Port: port,
		out: map[string]any{"protocol": "hysteria",
			"settings":       map[string]any{"version": 2, "address": host, "port": port},
			"streamSettings": stream}}, nil
}

func parseProxy(link, proto string) (Node, error) {
	u, err := url.Parse(link)
	if err != nil {
		return Node{}, errors.New("链接格式不对")
	}
	host, port, err := hostPort(u)
	if err != nil {
		return Node{}, err
	}
	user, pass := u.User.Username(), ""
	if pw, ok := u.User.Password(); ok {
		pass = pw
	} else if proto == "socks" && user != "" {
		// v2rayN writes socks://base64(user:pass)@host:port.
		if dec, err := decodeB64(user); err == nil && strings.Contains(string(dec), ":") {
			user, pass, _ = strings.Cut(string(dec), ":")
		}
	}
	settings := map[string]any{"address": host, "port": port}
	if user != "" {
		settings["user"], settings["pass"] = user, pass
	}
	out := map[string]any{"protocol": proto, "settings": settings}
	if strings.EqualFold(u.Scheme, "https") {
		out["streamSettings"] = map[string]any{"security": "tls", "tlsSettings": map[string]any{"serverName": host}}
	}
	return Node{Name: fragment(u), Proto: proto, Host: host, Port: port, out: out}, nil
}

// streamSettings turns the usual share-link parameters into Xray's streamSettings.
func streamSettings(p params, server, defSecurity string) (map[string]any, error) {
	s := map[string]any{}
	hostHeader := p.get("host")
	path := p.get("path")
	if path == "" || path[0] != '/' {
		path = "/" + path
	}
	switch t := strings.ToLower(p.get("type")); t {
	case "", "tcp", "raw", "none":
		s["network"] = "raw"
		switch h := strings.ToLower(p.get("headerType")); h {
		case "", "none":
		case "http":
			// The old "HTTP disguise" of plain TCP.
			req := map[string]any{"path": []string{path}}
			if hostHeader != "" {
				req["headers"] = map[string]any{"Host": strings.Split(hostHeader, ",")}
			}
			s["rawSettings"] = map[string]any{"header": map[string]any{"type": "http", "request": req}}
		default:
			return nil, fmt.Errorf("不支持 TCP 伪装类型 %q", h)
		}
	case "ws", "websocket":
		s["network"] = "ws"
		ws := map[string]any{"path": path}
		if hostHeader != "" {
			ws["host"] = hostHeader
		}
		s["wsSettings"] = ws
	case "grpc":
		name := p.get("serviceName")
		if name == "" {
			name = p.get("servicename")
		}
		s["network"] = "grpc"
		g := map[string]any{"serviceName": name}
		if a := p.get("authority"); a != "" {
			g["authority"] = a
		}
		if strings.EqualFold(p.get("mode"), "multi") {
			g["multiMode"] = true
		}
		s["grpcSettings"] = g
	case "httpupgrade":
		s["network"] = "httpupgrade"
		h := map[string]any{"path": path}
		if hostHeader != "" {
			h["host"] = hostHeader
		}
		s["httpupgradeSettings"] = h
	case "xhttp", "splithttp":
		s["network"] = "xhttp"
		mode := p.get("mode")
		if mode == "" {
			mode = "auto"
		}
		x := map[string]any{"path": path, "mode": mode}
		if hostHeader != "" {
			x["host"] = hostHeader
		}
		if extra := p.get("extra"); extra != "" {
			var e map[string]any
			if json.Unmarshal([]byte(extra), &e) == nil {
				x["extra"] = e
			}
		}
		s["xhttpSettings"] = x
	default:
		return nil, fmt.Errorf("不支持传输方式 %q", t)
	}

	security := strings.ToLower(p.get("security"))
	if security == "" {
		security = defSecurity
	}
	fp := p.get("fp")
	sni := p.get("sni")
	if sni == "" {
		sni = p.get("peer")
	}
	switch security {
	case "none":
	case "tls", "xtls":
		if p.flag("allowInsecure") || p.flag("insecure") {
			if pin := p.get("pcs"); pin == "" {
				return nil, ErrInsecure
			}
		}
		if sni == "" {
			sni = hostHeader
		}
		if sni == "" && net.ParseIP(server) == nil {
			sni = server
		}
		tls := map[string]any{"serverName": sni}
		if fp != "" {
			tls["fingerprint"] = fp
		}
		if alpn := p.get("alpn"); alpn != "" {
			tls["alpn"] = strings.Split(alpn, ",")
		}
		if pin := p.get("pcs"); pin != "" {
			tls["pinnedPeerCertSha256"] = pin
		}
		if ech := p.get("ech"); ech != "" {
			tls["echConfigList"] = ech
		}
		s["security"] = "tls"
		s["tlsSettings"] = tls
	case "reality":
		pbk := p.get("pbk")
		if b, err := base64.RawURLEncoding.DecodeString(pbk); err != nil || len(b) != 32 {
			return nil, errors.New("REALITY 公钥（pbk）不正确")
		}
		sid := p.get("sid")
		if _, err := hex.DecodeString(sid); err != nil || len(sid) > 16 {
			return nil, errors.New("REALITY short id（sid）不正确")
		}
		if fp == "" {
			fp = "chrome"
		}
		r := map[string]any{"serverName": sni, "fingerprint": fp, "publicKey": pbk, "shortId": sid}
		if spx := p.get("spx"); spx != "" {
			r["spiderX"] = spx
		}
		if pqv := p.get("pqv"); pqv != "" {
			r["mldsa65Verify"] = pqv
		}
		s["security"] = "reality"
		s["realitySettings"] = r
	default:
		return nil, fmt.Errorf("不支持安全类型 %q", security)
	}
	return s, nil
}

// decodeB64 accepts standard or URL-safe base64, with or without padding.
func decodeB64(s string) ([]byte, error) {
	s = strings.TrimRight(strings.Join(strings.Fields(s), ""), "=")
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}
