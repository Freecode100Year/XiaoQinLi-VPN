<p align="center"><img src="assets/icon-256.png" width="96" alt=""></p>

# 肖勤立VPN

一个按钮的 VPN：点「连接」，整台手机或电脑的网络就通过肖勤立的服务器出去。自动挑选最快的线路，线路断了会自动重连。

- 支持：安卓手机（Android 8 及以上）、Windows 10 / 11 电脑
- 每个人一个密钥，需要向肖勤立索取。没有密钥无法使用
- 服务器在美国纽约，共两台，入口地址每天自动更换（美东时间下午 4 点），更难被封锁
- 使用 VLESS + REALITY（XTLS Vision）协议，伪装成访问普通大网站
- 需要所在网络有 IPv6（中国大陆的手机网络和大多数家庭宽带都有）

## 使用方法

安卓：

1. 安装 APK（大多数手机选 arm64 版）
2. 打开「肖勤立VPN」，粘贴密钥，点「保存」
3. 点红色的大按钮「连接」。第一次会问「是否允许建立 VPN 连接」，点「确定」
4. 按钮变绿就是连上了。通知栏会显示状态，点「断开」可随时关闭

Windows：

1. 下载 `XiaoQinLiVPN-windows-x64.zip`，解压到一个文件夹（例如桌面）
2. 双击 `XiaoQinLiVPN.exe`，Windows 会问是否允许更改设备，点「是」（VPN 需要管理员权限来建立虚拟网卡）
3. 粘贴密钥，点「保存」，再点「连接」
4. 使用期间请保持窗口打开（可以最小化）。关闭窗口就会断开

## 限制与规则

- 每个密钥每月 10 GB 流量（每台服务器分别计算），每月 1 日自动重置
- 服务器屏蔽 BT 下载和发邮件端口，防止滥用导致服务器被封
- 访问局域网（打印机、路由器）的流量不会经过 VPN，连接期间可能无法访问局域网设备

## 项目结构

| 目录 | 内容 |
|---|---|
| `core/` | VPN 核心（Go）：挑选线路、每日地址计算、启动 Xray-core（含 TUN 全局接管） |
| `core/cmd/xqlvpn-core` | 命令行版核心，安卓应用以子进程运行它；也用于测试 |
| `core/cmd/xqlvpn-win` | Windows 程序：WebView2 窗口 + 核心 + Wintun |
| `android/` | 安卓应用（Java，VpnService） |
| `server/` | 服务器端：`xqlvpn` 用户管理（添加、停用、额度、流量统计），`setup-xray.py` 给 Xray 加入 VPN 入口 |
| `tests/` | 服务器工具的测试 |

## 管理员：发放密钥

在服务器上：

```
xqlvpn add 名字              # 新用户，输出的就是密钥
xqlvpn add 名字 --quota 20   # 每月 20 GB（默认 10 GB）
xqlvpn list                  # 所有人本月用量
xqlvpn disable 名字          # 停用；enable 恢复；del 删除
xqlvpn export | ...          # 同步到另一台服务器：xqlvpn import <内容>
```

## 构建

服务器的地址和参数不在公开代码里。正式版构建前用 `tools/gen_servers.py <私有 JSON>` 生成 `core/vpn/servers_real.go`，并加上 `-tags xqlservers`；不加时使用示例服务器（文档专用地址，连不上），只用于编译和测试。

- 安卓：`ANDROID_HOME=... GRADLE=... android/build-apk.sh release`（需要 Go、JDK 17、Android SDK 和 NDK）
- Windows：`tools/fetch_wintun.sh`，然后在 `core/` 里 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags xqlservers -ldflags "-H windowsgui" ./cmd/xqlvpn-win`

## 许可证

GPL-3.0。使用了 [Xray-core](https://github.com/XTLS/Xray-core)（MPL-2.0）、[go-webview2](https://github.com/jchv/go-webview2)（MIT），Windows 版附带官方 [Wintun](https://www.wintun.net/) 驱动（按其 Prebuilt Binaries License 原样分发）。服务器的每日换地址方式与 [UltraLightBrowser](https://github.com/Freecode100Year/UltraLightBrowser) 相同。
