package vpn

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xtls/xray-core/core"
)

const pbk = "Z84J2IelR9ch3k8VtlVhhs5ycBUlXA7wHBWcBrjqnAw"

func vmessLink(m map[string]any) string {
	js, _ := json.Marshal(m)
	return "vmess://" + base64.StdEncoding.EncodeToString(js)
}

// Every supported link must give a config that Xray itself accepts and can start.
func TestLinksLoadInXray(t *testing.T) {
	good := map[string]string{
		"vless reality": "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@1.2.3.4:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.microsoft.com&fp=chrome&pbk=" + pbk + "&sid=0a1b&type=tcp#东京%201",
		"vless ws tls":  "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@cdn.example.com:443?security=tls&type=ws&path=%2Fws%3Fed%3D2048&host=a.example.com#ws",
		"vless grpc":    "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@example.com:443?security=tls&type=grpc&serviceName=svc&sni=example.com",
		"vless xhttp":   "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@example.com:443?security=reality&pbk=" + pbk + "&sid=&sni=www.apple.com&type=xhttp&path=%2Fx&mode=auto",
		"vless hu":      "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@[2001:db8::1]:8080?type=httpupgrade&path=up&security=tls&sni=a.com",
		"trojan":        "trojan://pa%40ss@example.com:443?sni=example.com#tj",
		"trojan ws":     "trojan://pass@example.com:443?type=ws&path=%2Ft&host=example.com",
		"ss sip002":     "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret")) + "@5.6.7.8:8388#ss%20node",
		"ss legacy":     "ss://" + base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw@5.6.7.8:8388")) + "#old",
		"ss 2022 plain": "ss://2022-blake3-aes-128-gcm:" + "MTIzNDU2Nzg5MDEyMzQ1Ng%3D%3D" + "@5.6.7.8:8388",
		"hysteria2":     "hysteria2://auth@example.com:443?sni=example.com&obfs=salamander&obfs-password=xyz#hy",
		"hy2 pinned":    "hy2://auth@1.2.3.4:443?sni=x.com&insecure=1&pinSHA256=" + strings.Repeat("ab", 32),
		"vmess ws":      vmessLink(map[string]any{"v": "2", "ps": "vm", "add": "example.com", "port": "443", "id": "2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab", "aid": "0", "net": "ws", "path": "/v", "host": "example.com", "tls": "tls"}),
		"vmess http":    vmessLink(map[string]any{"add": "1.2.3.4", "port": "80", "id": "2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab", "aid": "0", "net": "tcp", "type": "http", "host": "a.com", "path": "/"}),
		"vless none":    "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@a.example.com:443?type=none&security=tls",
		"vmess tcp":     vmessLink(map[string]any{"v": "2", "add": "1.2.3.4", "port": 10086, "id": "2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab", "aid": 0, "net": "tcp"}),
		"socks":         "socks://dXNlcjpwYXNz@1.2.3.4:1080#s5",
		"socks plain":   "socks5://user:pass@1.2.3.4:1080",
		"https":         "https://user:pass@proxy.example.com:443",
	}
	for name, link := range good {
		n, err := ParseLink(link)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		js, err := buildConfig(n.out, ModeSocks, RouteGlobal, 10808)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := core.LoadConfig("json", bytes.NewReader(js))
		if err != nil {
			t.Errorf("%s: Xray refuses: %v\n%s", name, err, js)
			continue
		}
		inst, err := core.New(cfg)
		if err != nil {
			t.Errorf("%s: Xray cannot start it: %v", name, err)
			continue
		}
		inst.Close()
		if n.Name == "" || n.Host == "" || n.Port == 0 {
			t.Errorf("%s: %+v", name, n)
		}
	}
	if n, _ := ParseLink(good["vless reality"]); n.Name != "东京 1" || n.Proto != "vless" {
		t.Errorf("name %q", n.Name)
	}
	if n, _ := ParseLink(good["ss legacy"]); n.Host != "5.6.7.8" || n.Port != 8388 {
		t.Errorf("ss legacy %+v", n)
	}
	if n, _ := ParseLink(good["socks"]); n.out["settings"].(map[string]any)["user"] != "user" {
		t.Error("socks base64 user")
	}
	if n, _ := ParseLink(good["hysteria2"]); !n.UDP() {
		t.Error("hysteria2 is UDP")
	}
}

func TestBadLinks(t *testing.T) {
	bad := map[string]string{
		"insecure tls":    "trojan://p@example.com:443?allowInsecure=1",
		"insecure hy2":    "hysteria2://a@example.com:443?insecure=1",
		"port hopping":    "hysteria2://a@example.com:443,5000-6000",
		"no port":         "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@example.com",
		"bad pbk":         "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@1.2.3.4:443?security=reality&pbk=abc",
		"vless encrypted": "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@1.2.3.4:443?encryption=mlkem768x25519plus",
		"old vmess":       vmessLink(map[string]any{"add": "1.2.3.4", "port": "1", "id": "x", "aid": "64"}),
		"ss plugin":       "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pw")) + "@1.2.3.4:1?plugin=obfs-local",
		"ss method":       "ss://" + base64.RawURLEncoding.EncodeToString([]byte("rc4-md5:pw")) + "@1.2.3.4:1",
		"tuic":            "tuic://u:p@1.2.3.4:443",
		"not a link":      "hello",
		"plain vless":     "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@8.8.4.4:80",
		"h2 transport":    "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@1.2.3.4:443?type=h2",
	}
	for name, link := range bad {
		if _, err := ParseLink(link); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestSubscriptions(t *testing.T) {
	links := []string{
		"vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@1.2.3.4:443?security=reality&sni=a.com&pbk=" + pbk + "&sid=ab#a",
		"trojan://p@example.com:443#b",
		"trojan://p@example.com:443#b", // duplicate
		"tuic://u:p@1.2.3.4:443#c",     // not supported
	}
	plain := strings.Join(links, "\n")
	for name, body := range map[string]string{
		"plain":  plain,
		"base64": base64.StdEncoding.EncodeToString([]byte(plain)),
		"b64url": base64.RawURLEncoding.EncodeToString([]byte(plain)),
		"wrapped": func() string {
			b := base64.StdEncoding.EncodeToString([]byte(plain))
			return b[:20] + "\n" + b[20:]
		}(),
	} {
		p := ParseText([]byte(body))
		if len(p.Nodes) != 2 || p.Skipped != 1 || len(p.Reasons) != 1 {
			t.Errorf("%s: %d nodes, %d skipped, %v", name, len(p.Nodes), p.Skipped, p.Reasons)
		}
	}

	clash := `
port: 7890
proxies:
  - {name: "香港 01", type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: "pw"}
  - name: vm
    type: vmess
    server: v.example.com
    port: 443
    uuid: 2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab
    alterId: 0
    cipher: auto
    tls: true
    servername: v.example.com
    network: ws
    ws-opts: {path: /ray, headers: {Host: v.example.com}}
  - name: rl
    type: vless
    server: 5.6.7.8
    port: 443
    uuid: 2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab
    flow: xtls-rprx-vision
    tls: true
    servername: www.microsoft.com
    client-fingerprint: chrome
    reality-opts: {public-key: ` + pbk + `, short-id: "0123"}
  - {name: tj, type: trojan, server: t.example.com, port: 443, password: p, sni: t.example.com}
  - {name: hy, type: hysteria2, server: h.example.com, port: 443, password: p, obfs: salamander, obfs-password: o}
  - {name: bad, type: trojan, server: t.example.com, port: 443, password: p, skip-cert-verify: true}
  - {name: tu, type: tuic, server: 1.2.3.4, port: 443, uuid: x, password: y}
  - {name: s5, type: socks5, server: 1.2.3.4, port: 1080, username: u, password: p}
proxy-groups: []
`
	p := ParseText([]byte(clash))
	if len(p.Nodes) != 6 || p.Skipped != 2 {
		t.Fatalf("clash: %d nodes, %d skipped %v", len(p.Nodes), p.Skipped, p.Reasons)
	}
	names := []string{}
	for _, n := range p.Nodes {
		names = append(names, n.Name)
		js, _ := buildConfig(n.out, ModeSocks, RouteGlobal, 1)
		if _, err := core.LoadConfig("json", bytes.NewReader(js)); err != nil {
			t.Errorf("clash %s: %v", n.Name, err)
		}
	}
	if strings.Join(names, ",") != "香港 01,vm,rl,tj,hy,s5" {
		t.Errorf("names %v", names)
	}
	// The links made from Clash read back the same.
	for _, n := range p.Nodes {
		if m, err := ParseLink(n.Link); err != nil || m.Name != n.Name {
			t.Errorf("round trip %s: %v", n.Name, err)
		}
	}
}

func TestIsSubscriptionURL(t *testing.T) {
	for s, want := range map[string]bool{
		"https://sub.example.com/api/v1/client/subscribe?token=abc": true,
		"http://example.com/s/abc":                                  true,
		"https://user:pass@proxy.example.com:443":                   false,
		"http://1.2.3.4:8080":                                       false,
		"vless://x@1.2.3.4:1":                                       false,
		"https://a.com/x https://b.com/y":                           false,
	} {
		if IsSubscriptionURL(s) != want {
			t.Errorf("%s: want %v", s, want)
		}
	}
}

func TestSubInfo(t *testing.T) {
	s := parseSubInfo("upload=100; download=200; total=1073741824; expire=1767225600")
	if s == nil || s.Upload != 100 || s.Download != 200 || s.Total != 1<<30 || s.Expire != 1767225600 {
		t.Fatalf("%+v", s)
	}
}

func TestPinAddress(t *testing.T) {
	n, _ := ParseLink("vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@cdn.example.com:443?security=tls&type=ws&path=%2Fws")
	out := pinAddress(n.out, "9.9.9.9", "cdn.example.com")
	ss := out["streamSettings"].(map[string]any)
	if out["settings"].(map[string]any)["address"] != "9.9.9.9" ||
		ss["wsSettings"].(map[string]any)["host"] != "cdn.example.com" ||
		ss["tlsSettings"].(map[string]any)["serverName"] != "cdn.example.com" {
		t.Fatalf("%v", out)
	}
	if n.out["settings"].(map[string]any)["address"] != "cdn.example.com" {
		t.Fatal("original changed")
	}
}
