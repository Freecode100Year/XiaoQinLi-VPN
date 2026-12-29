package vpn

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/xtls/xray-core/core"
)

// localServer starts an Xray server on 127.0.0.1 with VLESS (WebSocket) and Shadowsocks
// inbounds that go straight out.
func localServer(t *testing.T) (vlessPort, ssPort int) {
	vlessPort, ssPort = freePort(), freePort()
	js := fmt.Sprintf(`{"log":{"loglevel":"none"},
"inbounds":[
 {"listen":"127.0.0.1","port":%d,"protocol":"vless","settings":{"clients":[{"id":"%s"}],"decryption":"none"},
  "streamSettings":{"network":"ws","wsSettings":{"path":"/w"}}},
 {"listen":"127.0.0.1","port":%d,"protocol":"shadowsocks","settings":{"method":"aes-128-gcm","password":"pw","network":"tcp,udp"}}],
"outbounds":[{"protocol":"freedom"}]}`, vlessPort, testKey, ssPort)
	cfg, err := core.LoadConfig("json", bytes.NewReader([]byte(js)))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inst.Close() })
	return
}

func online(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the internet")
	}
	c, err := net.DialTimeout("tcp", "www.gstatic.com:443", 5*time.Second)
	if err != nil {
		t.Skip("no internet:", err)
	}
	c.Close()
}

// The user's own nodes: speed test, then a running engine that carries traffic.
func TestOwnNodes(t *testing.T) {
	online(t)
	vp, sp := localServer(t)
	links := []string{
		"vless://" + testKey + "@127.0.0.1:" + strconv.Itoa(vp) + "?type=ws&path=%2Fw#本地vless",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:pw")) + "@127.0.0.1:" + strconv.Itoa(sp) + "#本地ss",
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:wrong")) + "@127.0.0.1:" + strconv.Itoa(sp) + "#密码错",
		"trojan://p@127.0.0.1:1?sni=x.com#没开",
	}
	var nodes []Node
	for _, l := range links {
		n, err := ParseLink(l)
		if err != nil {
			t.Fatal(l, err)
		}
		nodes = append(nodes, n)
	}
	res := TestNodes(nodes)
	if res[0].Err != nil || res[1].Err != nil || res[0].Latency <= 0 {
		t.Fatalf("working nodes failed: %+v", res)
	}
	if res[2].Err == nil || res[3].Err == nil {
		t.Fatalf("broken nodes passed: %+v", res)
	}
	t.Logf("results: %+v", res)

	// Several nodes: the engine takes a working one.
	var last Status
	e := &Engine{Nodes: nodes[1:], Mode: ModeSocks, OnStatus: func(s Status) { last = s }}
	if err := e.Start(); err != nil {
		t.Fatal(err)
	}
	if last.Server != "本地ss" || last.Usage != nil {
		t.Fatalf("status %+v", last)
	}
	if _, err := fetch(e.ViaSocks(), 10*time.Second); err != nil {
		t.Fatal("no traffic through the engine:", err)
	}
	e.Stop()
	if e.ViaSocks() != 0 {
		t.Fatal("still running")
	}

	// Only broken nodes: a NodeError in Chinese.
	e = &Engine{Nodes: nodes[3:], Mode: ModeSocks}
	err := e.Start()
	var ne *NodeError
	if err == nil || !asNodeError(err, &ne) {
		t.Fatalf("want NodeError, got %v", err)
	}
	t.Log(err)
}

func asNodeError(err error, ne **NodeError) bool {
	n, ok := err.(*NodeError)
	*ne = n
	return ok
}
