//go:build windows

// 肖勤立VPN for Windows: a small window (WebView2) with the engine inside. The whole
// computer's traffic goes through a Wintun adapter into Xray (core/vpn, ModeWindows).
// Runs as administrator (see winres/), which Wintun and the system routes need.
// Closing the window disconnects.
//
// Lines: the built-in 肖勤立 servers (free: every device gets 10 GB a month, signed up
// by itself; or an invited key), or the user's own nodes: pasted share links,
// subscriptions, QR codes (from the screen, an image file or a pasted screenshot).
package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"github.com/kbinani/screenshot"
	"golang.org/x/sys/windows"

	"github.com/Freecode100Year/XiaoQinLi-VPN/core/qr"
	"github.com/Freecode100Year/XiaoQinLi-VPN/core/store"
	"github.com/Freecode100Year/XiaoQinLi-VPN/core/vpn"
)

//go:embed ui.html
var page string

//go:embed wintun.dll
var wintunDLL []byte

type usageView struct {
	Used  int64 `json:"used"`
	Quota int64 `json:"quota"`
}

type uiState struct {
	Phase   string     `json:"phase"` // off, connecting, connected, reconnecting
	Server  string     `json:"server"`
	Latency int64      `json:"latency"`
	Up      int64      `json:"up"`
	Down    int64      `json:"down"`
	Error   string     `json:"error"`
	Key     string     `json:"key"` // invited key: first 8 characters, or ""
	Line    string     `json:"line"`
	Builtin bool       `json:"builtin"`
	Usage   *usageView `json:"usage"`
	Busy    string     `json:"busy"` // what is being done in the background, or ""
	Version string     `json:"version"`
}

var (
	mu     sync.Mutex
	state  = uiState{Phase: "off", Version: version}
	engine *vpn.Engine
	w      webview2.WebView
	st     *store.Store
)

var version = "dev" // -ldflags "-X main.version=x.y.z"

func dataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "XiaoQinLiVPN")
}

func main() {
	// One copy at a time: two would fight over the adapter.
	name, _ := windows.UTF16PtrFromString("Local\\XiaoQinLiVPN")
	if _, err := windows.CreateMutex(nil, false, name); errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		msg("肖勤立VPN 已经在运行了。")
		return
	}
	if err := placeWintun(); err != nil {
		msg("无法放置 wintun.dll：" + err.Error())
		return
	}
	var err error
	vpn.SetDataDir(dataDir()) // the newest signed server list is kept there
	if st, err = store.Open(filepath.Join(dataDir(), "lines.json")); err != nil {
		msg("读取线路设置失败：" + err.Error())
		return
	}
	w = webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: "肖勤立VPN", Width: 520, Height: 760, Center: true, IconId: 1,
		},
	})
	if w == nil {
		msg("这台电脑缺少 Microsoft Edge WebView2 运行库。\n请从 https://go.microsoft.com/fwlink/p/?LinkId=2124703 安装后再打开。")
		return
	}
	defer w.Destroy()
	if k := loadKey(); k != "" {
		state.Key = short(k)
	}
	refreshLine()
	must(w.Bind("xqlState", func() uiState { mu.Lock(); defer mu.Unlock(); return state }))
	must(w.Bind("xqlLines", linesView))
	must(w.Bind("xqlSaveKey", saveKeyUI))
	must(w.Bind("xqlClearKey", clearKeyUI))
	must(w.Bind("xqlConnect", func() { go connect() }))
	must(w.Bind("xqlDisconnect", func() { go disconnect() }))
	must(w.Bind("xqlAdd", func(text string) { go background("正在添加…", func() string { return addText(text) }) }))
	must(w.Bind("xqlAddImage", func(dataURL string) {
		go background("正在识别二维码…", func() string { return addImage(dataURL) })
	}))
	must(w.Bind("xqlScanScreen", func() { go background("正在扫描屏幕上的二维码…", scanScreen) }))
	must(w.Bind("xqlSelect", func(group string, index int) { selectLine(group, index) }))
	must(w.Bind("xqlTest", func(group string) { go background("正在测速…", func() string { return testGroup(group) }) }))
	must(w.Bind("xqlUpdate", func(group string) { go background("正在更新订阅…", func() string { return updateSub(group) }) }))
	must(w.Bind("xqlDeleteGroup", func(group string) { changeLines(func() { st.DeleteGroup(group) }) }))
	must(w.Bind("xqlDeleteNode", func(group string, index int) { changeLines(func() { st.DeleteNode(group, index) }) }))
	w.SetHtml(page)
	w.Run()
	disconnect()
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func short(k string) string {
	if len(k) > 8 {
		return k[:8]
	}
	return k
}

// push sends the state to the page; lines too if they changed.
func push() {
	mu.Lock()
	js, _ := json.Marshal(state)
	mu.Unlock()
	eval("render(" + string(js) + ")")
}

func eval(js string) {
	if w != nil {
		w.Dispatch(func() { w.Eval(js) })
	}
}

func toast(text string) {
	js, _ := json.Marshal(text)
	eval("toast(" + string(js) + ")")
}

// background runs a slow job (network, speed test) with a note on screen, then shows its
// message and the new lines.
func background(note string, job func() string) {
	mu.Lock()
	if state.Busy != "" {
		mu.Unlock()
		toast("请等上一件事做完")
		return
	}
	state.Busy = note
	mu.Unlock()
	push()
	m := job()
	mu.Lock()
	state.Busy = ""
	mu.Unlock()
	refreshLine()
	push()
	eval("reloadLines()")
	if m != "" {
		toast(m)
	}
}

// --------------------------------------------------------------------- lines --

type nodeView struct {
	Name    string `json:"name"`
	Proto   string `json:"proto"`
	Host    string `json:"host"`
	Latency int64  `json:"latency"`
}

type groupView struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Sub     bool         `json:"sub"`
	Info    *vpn.SubInfo `json:"info"`
	Updated int64        `json:"updated"`
	Nodes   []nodeView   `json:"nodes"`
}

type linesData struct {
	Selected store.Selection `json:"selected"`
	Groups   []groupView     `json:"groups"`
}

func linesView() linesData {
	st.Lock()
	defer st.Unlock()
	d := linesData{Selected: st.Selected, Groups: []groupView{}}
	for _, g := range st.Groups {
		gv := groupView{ID: g.ID, Name: g.Name, Sub: g.URL != "", Info: g.Info, Updated: g.Updated, Nodes: []nodeView{}}
		for i, n := range g.Nodes {
			gv.Nodes = append(gv.Nodes, nodeView{Name: n.Name, Proto: n.Proto, Host: n.Host, Latency: g.Latency[i]})
		}
		d.Groups = append(d.Groups, gv)
	}
	return d
}

// refreshLine shows the chosen line's name on the main screen.
func refreshLine() {
	st.Lock()
	nodes, label := st.Chosen()
	st.Unlock()
	mu.Lock()
	state.Line, state.Builtin = label, nodes == nil
	mu.Unlock()
}

func changeLines(f func()) {
	st.Lock()
	f()
	err := st.Save()
	st.Unlock()
	if err != nil {
		toast("保存失败：" + err.Error())
	}
	refreshLine()
	push()
	eval("reloadLines()")
}

func selectLine(group string, index int) {
	st.Lock()
	before := st.Selected
	st.Unlock()
	changeLines(func() { st.Select(store.Selection{Group: group, Index: index}) })
	st.Lock()
	changed := st.Selected != before
	st.Unlock()
	mu.Lock()
	running := engine != nil
	mu.Unlock()
	if changed && running {
		go func() { disconnect(); connect() }()
	}
}

// viaSocks gives a SOCKS port that reaches the internet through the VPN: the running
// engine's, or a short-lived one through the built-in servers (stop() when done).
func viaSocks() (port int, stop func()) {
	mu.Lock()
	e := engine
	mu.Unlock()
	if e != nil {
		if p := e.ViaSocks(); p > 0 {
			return p, func() {}
		}
	}
	key, free := builtinKey()
	t := &vpn.Engine{Key: key, Free: free, Mode: vpn.ModeSocks}
	if t.Start() != nil {
		return 0, func() {}
	}
	return t.ViaSocks(), t.Stop
}

func fetchSub(url string) (vpn.Parsed, *vpn.SubInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	body, info, err := vpn.FetchSubscription(ctx, url, 0)
	if err != nil {
		// Subscription sites are often blocked: try again through the VPN.
		if port, stop := viaSocks(); port > 0 {
			body, info, err = vpn.FetchSubscription(ctx, url, port)
			stop()
		}
	}
	if err != nil {
		return vpn.Parsed{}, nil, err
	}
	return vpn.ParseText(body), info, nil
}

func describe(p vpn.Parsed) string {
	s := ""
	if p.Skipped > 0 {
		s = fmt.Sprintf("，另有 %d 个用不了（%s）", p.Skipped, strings.Join(p.Reasons, "；"))
	}
	return s
}

// addText adds what was pasted: a subscription address, or share links.
func addText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return "请先粘贴分享链接或订阅地址"
	}
	if vpn.IsSubscriptionURL(text) {
		p, info, err := fetchSub(text)
		if err != nil {
			return "下载订阅失败：" + err.Error()
		}
		if len(p.Nodes) == 0 {
			return "订阅里没有能用的节点" + describe(p)
		}
		st.Lock()
		g := st.SetSubscription(text, p, info)
		_ = st.Save()
		st.Unlock()
		return fmt.Sprintf("已添加「%s」：%d 个节点%s。建议点「测速」", g.Name, len(g.Nodes), describe(p))
	}
	p := vpn.ParseText([]byte(text))
	if len(p.Nodes) == 0 {
		if len(p.Reasons) > 0 {
			return "不能添加：" + strings.Join(p.Reasons, "；")
		}
		return "没有找到分享链接（应以 vless://、vmess://、trojan://、ss://、hysteria2:// 等开头）"
	}
	st.Lock()
	n := st.AddNodes(p.Nodes)
	_ = st.Save()
	st.Unlock()
	if n == 0 {
		return "这些节点已经添加过了"
	}
	return fmt.Sprintf("已添加 %d 个节点并选中%s", n, describe(p))
}

func addCodes(texts []string) string {
	var msgs []string
	for _, t := range texts {
		msgs = append(msgs, addText(t))
	}
	return strings.Join(msgs, "\n")
}

func addImage(dataURL string) string {
	_, b64, ok := strings.Cut(dataURL, ",")
	if !ok {
		b64 = dataURL
	}
	b, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "图片读取失败"
	}
	codes, err := qr.DecodeBytes(b)
	if err != nil {
		return err.Error()
	}
	return addCodes(codes)
}

func scanScreen() string {
	var codes []string
	for i := 0; i < screenshot.NumActiveDisplays(); i++ {
		img, err := screenshot.CaptureRect(screenshot.GetDisplayBounds(i))
		if err != nil {
			continue
		}
		if c, err := qr.Decode(image.Image(img)); err == nil {
			codes = append(codes, c...)
		}
	}
	if len(codes) == 0 {
		return "屏幕上没有找到二维码。请把二维码完整地显示在屏幕上（不要被这个窗口挡住），再点一次"
	}
	return addCodes(codes)
}

func testGroup(id string) string {
	st.Lock()
	g := st.Group(id)
	if g == nil {
		st.Unlock()
		return ""
	}
	nodes := append([]vpn.Node(nil), g.Nodes...)
	st.Unlock()
	links := make([]string, len(nodes))
	for i, n := range nodes {
		links[i] = n.Link
	}
	res := vpn.TestNodes(nodes)
	ok := 0
	for _, r := range res {
		if r.Err == nil {
			ok++
		}
	}
	st.Lock()
	st.SetLatency(id, links, res)
	_ = st.Save()
	st.Unlock()
	return fmt.Sprintf("测速完成：%d 个节点里 %d 个能用", len(nodes), ok)
}

func updateSub(id string) string {
	st.Lock()
	g := st.Group(id)
	url := ""
	if g != nil {
		url = g.URL
	}
	st.Unlock()
	if url == "" {
		return ""
	}
	p, info, err := fetchSub(url)
	if err != nil {
		return "更新失败：" + err.Error()
	}
	if len(p.Nodes) == 0 {
		return "订阅里现在没有能用的节点，没有更新" + describe(p)
	}
	st.Lock()
	g = st.SetSubscription(url, p, info)
	_ = st.Save()
	st.Unlock()
	return fmt.Sprintf("已更新：%d 个节点%s", len(g.Nodes), describe(p))
}

// ---------------------------------------------------------------- connecting --

// builtinKey is the invited key if there is one, else this device's free key.
func builtinKey() (string, bool) {
	if k := loadKey(); k != "" {
		return k, false
	}
	st.Lock()
	defer st.Unlock()
	return st.FreeKey, true
}

func saveKeyUI(k string) string {
	k = vpn.CleanKey(k)
	if !vpn.ValidKey(k) {
		return "这不是有效的密钥，请检查后再粘贴"
	}
	if err := saveKey(k); err != nil {
		return "保存失败：" + err.Error()
	}
	keyChanged(short(k))
	return ""
}

func clearKeyUI() {
	_ = os.Remove(keyFile())
	keyChanged("")
}

func keyChanged(s string) {
	mu.Lock()
	changed := state.Key != s
	state.Key = s
	running := engine != nil && state.Builtin
	mu.Unlock()
	push()
	if changed && running {
		go func() { disconnect(); connect() }()
	}
}

func errorText(err error) string {
	var ne *vpn.NodeError
	switch {
	case errors.Is(err, vpn.ErrFreeUsedUp):
		return "本月 10GB 免费流量已用完，下月 1 日自动恢复。也可以在「更换线路」里添加自己的节点继续用"
	case errors.Is(err, vpn.ErrFreePool):
		return "本月服务器的免费总流量已经发完，下月 1 日自动恢复。也可以在「更换线路」里添加自己的节点继续用"
	case errors.Is(err, vpn.ErrKey):
		return "邀请密钥无效、已停用或本月流量已用完"
	case errors.Is(err, vpn.ErrUnreachable):
		return "连不上服务器（当前网络可能没有 IPv6，或被封锁）。可以在「更换线路」里添加自己的节点"
	case errors.As(err, &ne):
		return ne.Error() + "。可以换一个节点，或先点「测速」"
	}
	return "连接失败：" + err.Error()
}

func setUsage(u *vpn.Usage) {
	if u == nil {
		return
	}
	state.Usage = &usageView{Used: u.Used, Quota: u.Quota}
}

func connect() {
	mu.Lock()
	if engine != nil {
		mu.Unlock()
		return
	}
	mu.Unlock()
	st.Lock()
	nodes, label := st.Chosen()
	st.Unlock()
	key, free := builtinKey()
	e := &vpn.Engine{Key: key, Free: free, Nodes: nodes, Mode: vpn.ModeWindows}
	mu.Lock()
	engine = e
	state.Phase, state.Error, state.Server, state.Up, state.Down = "connecting", "", "", 0, 0
	state.Line, state.Builtin = label, nodes == nil
	if nodes != nil {
		state.Usage = nil
	}
	mu.Unlock()
	push()
	e.OnStatus = func(s vpn.Status) {
		mu.Lock()
		setUsage(s.Usage)
		switch s.State {
		case "connected", "reconnecting", "connecting":
			state.Phase = s.State
			if s.Server != "" {
				state.Server = s.Server
			}
			state.Latency = s.Latency.Milliseconds()
			if s.State == "connected" {
				state.Up, state.Down = s.Up, s.Down
			}
		case "error":
			// Stopped on its own while reconnecting (traffic used up, key refused).
			if engine == e {
				engine = nil
				state.Phase, state.Error = "off", errorText(s.Err)
			}
		}
		mu.Unlock()
		push()
	}
	if err := e.Start(); err != nil {
		mu.Lock()
		if engine == e {
			engine = nil
		}
		state.Phase = "off"
		state.Error = errorText(err)
		mu.Unlock()
		push()
	}
}

func disconnect() {
	mu.Lock()
	e := engine
	engine = nil
	mu.Unlock()
	if e != nil {
		e.OnStatus = nil
		e.Stop()
	}
	mu.Lock()
	state.Phase = "off"
	mu.Unlock()
	push()
}

// placeWintun writes the embedded wintun.dll next to the program, where Wintun's loader
// looks for it, unless the same file is already there.
func placeWintun() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	p := filepath.Join(filepath.Dir(exe), "wintun.dll")
	if b, err := os.ReadFile(p); err == nil && string(b) == string(wintunDLL) {
		return nil
	}
	return os.WriteFile(p, wintunDLL, 0o644)
}

// ---------------------------------------------------------------- the key --
// The invited key (optional) is stored in %APPDATA%\XiaoQinLiVPN\key, encrypted with
// DPAPI for the current Windows user.

func keyFile() string { return filepath.Join(dataDir(), "key") }

func saveKey(k string) error {
	enc, err := dpapi([]byte(k), true)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(keyFile()), 0o700); err != nil {
		return err
	}
	return os.WriteFile(keyFile(), enc, 0o600)
}

func loadKey() string {
	b, err := os.ReadFile(keyFile())
	if err != nil {
		return ""
	}
	plain, err := dpapi(b, false)
	if err != nil {
		return ""
	}
	return vpn.CleanKey(string(plain))
}

func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func msg(text string) {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("肖勤立VPN")
	windows.MessageBox(0, t, c, windows.MB_OK|windows.MB_ICONINFORMATION)
}
