//go:build windows

// 肖勤立VPN for Windows: a small window (WebView2) with the engine inside. The whole
// computer's traffic goes through a Wintun adapter into Xray (core/vpn, ModeWindows).
// Runs as administrator (see winres/), which Wintun and the system routes need.
// Closing the window disconnects.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"github.com/Freecode100Year/XiaoQinLi-VPN/core/vpn"
)

//go:embed ui.html
var page string

//go:embed wintun.dll
var wintunDLL []byte

type uiState struct {
	Phase   string `json:"phase"` // off, connecting, connected, reconnecting
	Server  string `json:"server"`
	Latency int64  `json:"latency"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
	Error   string `json:"error"`
	Key     string `json:"key"` // first 8 characters, or ""
	Version string `json:"version"`
}

var (
	mu     sync.Mutex
	state  = uiState{Phase: "off", Version: version}
	engine *vpn.Engine
	w      webview2.WebView
)

var version = "dev" // -ldflags "-X main.version=x.y.z"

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
	w = webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title: "肖勤立VPN", Width: 420, Height: 640, Center: true, IconId: 1,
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
	must(w.Bind("xqlState", func() uiState { mu.Lock(); defer mu.Unlock(); return state }))
	must(w.Bind("xqlSaveKey", saveKeyUI))
	must(w.Bind("xqlConnect", func() { go connect() }))
	must(w.Bind("xqlDisconnect", func() { go disconnect() }))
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

// push sends the state to the page.
func push() {
	mu.Lock()
	js, _ := json.Marshal(state)
	mu.Unlock()
	if w != nil {
		w.Dispatch(func() { w.Eval("render(" + string(js) + ")") })
	}
}

func saveKeyUI(k string) string {
	k = vpn.CleanKey(k)
	if !vpn.ValidKey(k) {
		return "这不是有效的密钥，请检查后再粘贴"
	}
	if err := saveKey(k); err != nil {
		return "保存失败：" + err.Error()
	}
	mu.Lock()
	changed := state.Key != short(k)
	state.Key = short(k)
	running := engine != nil
	mu.Unlock()
	if changed && running {
		go disconnect()
	}
	push()
	return ""
}

func connect() {
	mu.Lock()
	if engine != nil {
		mu.Unlock()
		return
	}
	key := loadKey()
	if key == "" {
		state.Error = "请先填写密钥"
		mu.Unlock()
		push()
		return
	}
	e := &vpn.Engine{Key: key, Mode: vpn.ModeWindows}
	engine = e
	state.Phase, state.Error, state.Server, state.Up, state.Down = "connecting", "", "", 0, 0
	mu.Unlock()
	push()
	e.OnStatus = func(s vpn.Status) {
		mu.Lock()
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
		}
		mu.Unlock()
		push()
	}
	if err := e.Start(); err != nil {
		mu.Lock()
		engine = nil
		state.Phase = "off"
		switch {
		case errors.Is(err, vpn.ErrKey):
			state.Error = "密钥无效、已停用或本月流量已用完"
		case errors.Is(err, vpn.ErrUnreachable):
			state.Error = "连不上服务器（当前网络可能没有 IPv6，或被封锁）"
		default:
			state.Error = "连接失败：" + err.Error()
		}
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
// Stored in %APPDATA%\XiaoQinLiVPN\key, encrypted with DPAPI for the current Windows user.

func keyFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "XiaoQinLiVPN", "key")
}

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
