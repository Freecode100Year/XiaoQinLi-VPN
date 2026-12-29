package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/Freecode100Year/XiaoQinLi-VPN/core/vpn"
)

func node(t *testing.T, link string) vpn.Node {
	n, err := vpn.ParseLink(link)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lines.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !vpn.ValidKey(s.FreeKey) {
		t.Fatal("no free key")
	}
	if nodes, label := s.Chosen(); nodes != nil || label == "" {
		t.Fatal("default is the built-in servers")
	}
	a := node(t, "trojan://p@a.example.com:443#A")
	b := node(t, "trojan://p@b.example.com:443#B")
	if s.AddNodes([]vpn.Node{a, b, a}) != 2 {
		t.Fatal("duplicates")
	}
	if nodes, label := s.Chosen(); len(nodes) != 1 || label != "A" {
		t.Fatalf("first new node selected: %s", label)
	}
	p := vpn.Parsed{Nodes: []vpn.Node{
		node(t, "trojan://p@c.example.com:443#C"), node(t, "trojan://p@d.example.com:443#D"), node(t, "trojan://p@e.example.com:443#E")}}
	g := s.SetSubscription("https://sub.example.com/x", p, &vpn.SubInfo{Total: 5})
	if g.Name != "订阅 1" || s.Selected != (Selection{g.ID, -1}) {
		t.Fatalf("subscription %+v sel %+v", g, s.Selected)
	}
	links := []string{p.Nodes[0].Link, p.Nodes[1].Link, p.Nodes[2].Link}
	s.SetLatency(g.ID, links, []vpn.NodeResult{{Err: errors.New("x")}, {Latency: 300 * time.Millisecond}, {Latency: 100 * time.Millisecond}})
	nodes, label := s.Chosen()
	if label != "订阅 1（自动选最快）" || nodes[0].Name != "E" || nodes[1].Name != "D" || nodes[2].Name != "C" {
		t.Fatalf("fastest first: %s %v", label, nodes)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	// Reopen: everything is back, including the parsed outbounds.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s2.FreeKey != s.FreeKey || len(s2.Groups) != 2 || s2.Selected != s.Selected || s2.Group(g.ID).Latency[2] != 100 {
		t.Fatalf("reopened %+v", s2)
	}
	if res := vpn.TestNodes(nil); len(res) != 0 {
		t.Fatal()
	}
	// Updating the subscription keeps the selection, replaces the nodes.
	s2.SetSubscription("https://sub.example.com/x", vpn.Parsed{Nodes: p.Nodes[:1]}, nil)
	if len(s2.Group(g.ID).Nodes) != 1 || s2.Selected.Group != g.ID {
		t.Fatal("update")
	}
	s2.Select(Selection{Manual, 1})
	s2.DeleteNode(Manual, 0)
	if s2.Selected != (Selection{Manual, 0}) {
		t.Fatalf("selection follows: %+v", s2.Selected)
	}
	s2.DeleteNode(Manual, 0)
	if s2.Group(Manual) != nil || s2.Selected.Group != "" {
		t.Fatal("empty manual group goes away, selection back to built-in")
	}
	s2.DeleteGroup(g.ID)
	if len(s2.Groups) != 0 {
		t.Fatal("delete group")
	}
}
