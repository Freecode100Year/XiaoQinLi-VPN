// Package store keeps the Windows app's lines: the user's own nodes, subscriptions, which
// line is chosen and the last speed test. (The Android app keeps the same in Java.)
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Freecode100Year/XiaoQinLi-VPN/core/vpn"
)

// MaxNodes is how many nodes of one subscription are kept (some lists have thousands).
const MaxNodes = 1000

// AutoPick is how many of a group's nodes are tried when "fastest" is chosen.
const AutoPick = 24

// Manual is the group of nodes added one by one (pasted links, QR codes).
const Manual = "manual"

// Group is a subscription, or the manual nodes.
type Group struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	URL     string       `json:"url,omitempty"`
	Nodes   []vpn.Node   `json:"nodes"`
	Latency []int64      `json:"latency,omitempty"` // ms per node; 0 untested, -1 failed
	Info    *vpn.SubInfo `json:"info,omitempty"`
	Updated int64        `json:"updated,omitempty"`
}

// Selection: Group "" is the built-in 肖勤立 servers; Index -1 is "the fastest of the group".
type Selection struct {
	Group string `json:"group"`
	Index int    `json:"index"`
}

type Store struct {
	FreeKey  string    `json:"freeKey"`
	Selected Selection `json:"selected"`
	Groups   []*Group  `json:"groups"`

	path string
	mu   sync.Mutex
}

// Open loads the store, or starts an empty one (with a new free key).
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(b, s); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if !vpn.ValidKey(s.FreeKey) {
		s.FreeKey = vpn.NewKey()
	}
	// Only the links are kept on disk; read them again.
	for _, g := range s.Groups {
		nodes := g.Nodes[:0]
		lat := []int64{}
		for i, n := range g.Nodes {
			if p, err := vpn.ParseLink(n.Link); err == nil {
				p.Name = n.Name
				nodes = append(nodes, p)
				if i < len(g.Latency) {
					lat = append(lat, g.Latency[i])
				} else {
					lat = append(lat, 0)
				}
			}
		}
		g.Nodes, g.Latency = nodes, lat
	}
	s.path = path
	s.fixSelection()
	return s, s.saveLocked()
}

func (s *Store) Lock()   { s.mu.Lock() }
func (s *Store) Unlock() { s.mu.Unlock() }

// Save writes the store; the caller holds the lock.
func (s *Store) Save() error { return s.saveLocked() }

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Group(id string) *Group {
	for _, g := range s.Groups {
		if g.ID == id {
			return g
		}
	}
	return nil
}

func (s *Store) fixSelection() {
	sel := s.Selected
	if sel.Group == "" {
		return
	}
	g := s.Group(sel.Group)
	if g == nil || len(g.Nodes) == 0 || sel.Index >= len(g.Nodes) || sel.Index < -1 {
		s.Selected = Selection{}
	}
}

func (s *Store) newID() string {
	for i := 1; ; i++ {
		id := "s" + strconv.Itoa(i)
		if s.Group(id) == nil {
			return id
		}
	}
}

// AddNodes puts pasted or scanned nodes into the manual group (no duplicates) and selects
// the first new one. Returns how many were new.
func (s *Store) AddNodes(nodes []vpn.Node) int {
	g := s.Group(Manual)
	if g == nil {
		g = &Group{ID: Manual, Name: "我添加的节点"}
		s.Groups = append([]*Group{g}, s.Groups...)
	}
	have := map[string]bool{}
	for _, n := range g.Nodes {
		have[n.Link] = true
	}
	added, first := 0, -1
	for _, n := range nodes {
		if have[n.Link] {
			continue
		}
		have[n.Link] = true
		if first < 0 {
			first = len(g.Nodes)
		}
		g.Nodes = append(g.Nodes, n)
		g.Latency = append(g.Latency, 0)
		added++
	}
	if first >= 0 {
		s.Selected = Selection{Group: Manual, Index: first}
	}
	return added
}

// SetSubscription adds the subscription at url, or replaces its nodes if it is known.
// A new subscription is selected ("fastest").
func (s *Store) SetSubscription(url string, p vpn.Parsed, info *vpn.SubInfo) *Group {
	var g *Group
	for _, x := range s.Groups {
		if x.URL == url {
			g = x
		}
	}
	isNew := g == nil
	if isNew {
		subs := 0
		for _, x := range s.Groups {
			if x.URL != "" {
				subs++
			}
		}
		g = &Group{ID: s.newID(), URL: url, Name: fmt.Sprintf("订阅 %d", subs+1)}
		s.Groups = append(s.Groups, g)
	}
	nodes := p.Nodes
	if len(nodes) > MaxNodes {
		nodes = nodes[:MaxNodes]
	}
	g.Nodes, g.Latency, g.Info, g.Updated = nodes, make([]int64, len(nodes)), info, time.Now().Unix()
	if isNew && len(nodes) > 0 {
		s.Selected = Selection{Group: g.ID, Index: -1}
	}
	s.fixSelection()
	return g
}

func (s *Store) DeleteGroup(id string) {
	for i, g := range s.Groups {
		if g.ID == id {
			s.Groups = append(s.Groups[:i], s.Groups[i+1:]...)
			break
		}
	}
	if s.Selected.Group == id {
		s.Selected = Selection{}
	}
}

func (s *Store) DeleteNode(id string, index int) {
	g := s.Group(id)
	if g == nil || index < 0 || index >= len(g.Nodes) {
		return
	}
	g.Nodes = append(g.Nodes[:index], g.Nodes[index+1:]...)
	g.Latency = append(g.Latency[:index], g.Latency[index+1:]...)
	if s.Selected.Group == id {
		switch {
		case s.Selected.Index == index:
			s.Selected = Selection{}
		case s.Selected.Index > index:
			s.Selected.Index--
		}
	}
	if len(g.Nodes) == 0 && g.URL == "" {
		s.DeleteGroup(id)
	}
	s.fixSelection()
}

func (s *Store) Select(sel Selection) {
	s.Selected = sel
	s.fixSelection()
}

// Chosen returns the nodes to connect to (nil = the built-in servers) and a label.
func (s *Store) Chosen() ([]vpn.Node, string) {
	sel := s.Selected
	g := s.Group(sel.Group)
	if g == nil || len(g.Nodes) == 0 {
		return nil, "肖勤立免费线路（自动选择）"
	}
	if sel.Index >= 0 && sel.Index < len(g.Nodes) {
		return []vpn.Node{g.Nodes[sel.Index]}, g.Nodes[sel.Index].Name
	}
	// Fastest of the group: the best of the last speed test, else the first ones.
	idx := make([]int, len(g.Nodes))
	for i := range idx {
		idx[i] = i
	}
	rank := func(i int) int64 {
		switch l := g.Latency[i]; {
		case l > 0:
			return l
		case l == 0:
			return 1 << 40 // untested: after the tested ones
		}
		return 1 << 50 // failed last time: last
	}
	sort.SliceStable(idx, func(a, b int) bool { return rank(idx[a]) < rank(idx[b]) })
	if len(idx) > AutoPick {
		idx = idx[:AutoPick]
	}
	nodes := make([]vpn.Node, len(idx))
	for i, j := range idx {
		nodes[i] = g.Nodes[j]
	}
	return nodes, g.Name + "（自动选最快）"
}

// SetLatency records a speed test of a group (results in node order).
func (s *Store) SetLatency(id string, links []string, res []vpn.NodeResult) {
	g := s.Group(id)
	if g == nil {
		return
	}
	pos := map[string]int{}
	for i, n := range g.Nodes {
		pos[n.Link] = i
	}
	for i, r := range res {
		j, ok := pos[links[i]]
		if !ok {
			continue
		}
		if r.Err == nil {
			g.Latency[j] = max(1, r.Latency.Milliseconds())
		} else {
			g.Latency[j] = -1
		}
	}
}
