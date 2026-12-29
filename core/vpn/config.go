package vpn

import (
	"encoding/json"
	"fmt"
)

// Mode says how traffic gets into the engine.
type Mode int

const (
	ModeSocks   Mode = iota // only a local SOCKS5 port (tests, probes)
	ModeAndroid             // TUN file descriptor from VpnService (XRAY_TUN_FD)
	ModeWindows             // Wintun adapter, system routes, leak filters
)

// The address inside the tunnel. DNS servers are ordinary public ones: their queries are
// routed into the tunnel like any other packet and leave from the VPN server.
var (
	TunAddr4 = "172.19.0.1/30"
	TunAddr6 = "fdfe:dcba:9876::1/126"
	TunDNS   = []string{"1.1.1.1", "8.8.8.8"}
)

const TunName = "XiaoQinLiVPN"

func proxyOutbound(ep Endpoint, key string) map[string]any {
	return map[string]any{
		"tag":      "proxy",
		"protocol": "vless",
		"settings": map[string]any{
			"address": ep.Host, "port": ep.Port, "id": key,
			"encryption": "none", "flow": "xtls-rprx-vision",
		},
		"streamSettings": map[string]any{
			"network":  "raw",
			"security": "reality",
			"realitySettings": map[string]any{
				"serverName": ep.Server.SNI, "fingerprint": "chrome",
				"publicKey": ep.Server.PublicKey, "shortId": ep.Server.ShortID,
			},
		},
	}
}

// buildConfig returns the Xray JSON config that sends everything to the outbound out.
func buildConfig(out map[string]any, mode Mode, socksPort int) ([]byte, error) {
	if len(out) == 0 {
		return nil, fmt.Errorf("no outbound")
	}
	proxy := make(map[string]any, len(out)+1)
	for k, v := range out {
		proxy[k] = v
	}
	proxy["tag"] = "proxy"
	inbounds := []map[string]any{{
		"tag": "socks", "listen": "127.0.0.1", "port": socksPort, "protocol": "socks",
		"settings": map[string]any{"udp": true, "auth": "noauth"},
	}}
	switch mode {
	case ModeAndroid:
		inbounds = append(inbounds, map[string]any{
			"tag": "tun", "port": 0, "protocol": "tun",
			"settings": map[string]any{"name": "tun0", "mtu": 1500},
			"sniffing": map[string]any{"enabled": true, "destOverride": []string{"http", "tls"}, "routeOnly": true},
		})
	case ModeWindows:
		inbounds = append(inbounds, map[string]any{
			"tag": "tun", "port": 0, "protocol": "tun",
			"settings": map[string]any{
				"name": TunName, "desc": "XiaoQinLi VPN", "mtu": 1500,
				"gateway":                []string{TunAddr4, TunAddr6},
				"dns":                    TunDNS,
				"autoSystemRoutingTable": []string{"0.0.0.0/0", "::/0"},
				"autoOutboundsInterface": "auto",
				"autoSystemWfpBlockLeak": []string{"dns", "misconfigtun"},
			},
			"sniffing": map[string]any{"enabled": true, "destOverride": []string{"http", "tls"}, "routeOnly": true},
		})
	}
	cfg := map[string]any{
		"log":      map[string]any{"loglevel": "none", "access": "none"},
		"inbounds": inbounds,
		"outbounds": []map[string]any{
			proxy,
			// Xray's newer form of the old "blackhole" outbound.
			{"tag": "block", "protocol": "freedom", "settings": map[string]any{
				"firewall": []map[string]any{{"action": "block", "delay": 0, "logLevel": "none"}}}},
		},
		"routing": map[string]any{
			"domainStrategy": "AsIs",
			"rules": []map[string]any{
				// QUIC (UDP 443) is refused so browsers use TCP, which XTLS Vision carries best.
				{"network": "udp", "port": "443", "outboundTag": "block"},
				// Addresses on the local network never go to the server.
				{"ip": []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fc00::/7", "fe80::/10"}, "outboundTag": "block"},
			},
		},
		"stats":  map[string]any{},
		"policy": map[string]any{"system": map[string]any{"statsOutboundUplink": true, "statsOutboundDownlink": true}},
	}
	return json.Marshal(cfg)
}
