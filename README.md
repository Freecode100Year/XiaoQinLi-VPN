<p align="center"><img src="assets/icon-256.png" width="96" alt=""></p>

# 肖勤立VPN

一个按钮的 VPN：点「连接」，整台手机或电脑的网络就通过 VPN 出去。自动挑选最快的线路，线路断了会自动重连。

- 支持：安卓手机（Android 8 及以上）、Windows 10 / 11 电脑
- 免费：装好就能用，不用注册、不用密钥。每台设备每月 10 GB（每台服务器分别计算），每月 1 日重置
- 也可以添加自己的节点：粘贴分享链接、订阅地址，或扫二维码（手机摄像头 / 相册图片；电脑可扫描屏幕、选图片或粘贴截图）
- 支持的节点类型：VLESS（含 REALITY、XHTTP、WebSocket、gRPC、HTTPUpgrade）、VMess、Trojan、Shadowsocks、Hysteria2、SOCKS、HTTP；订阅支持通用（v2rayN / Base64）和 Clash（YAML）格式。可测速、自动选最快
- 免费线路的服务器在美国纽约，共两台，入口地址每天自动更换（美东时间下午 4 点），更难被封锁
- 服务器地址被封锁时，服务器可以换到新地址，应用会自动找到新地址，不用下载新版本
- 使用 VLESS + REALITY（XTLS Vision）协议，伪装成访问普通大网站
- 免费线路需要所在网络有 IPv6（中国大陆的手机网络和大多数家庭宽带都有）；自己的节点没有这个要求

## 使用方法

安卓：

1. 安装 APK（大多数手机选 arm64 版）
2. 打开「肖勤立VPN」，点红色的大按钮「连接」。第一次会问「是否允许建立 VPN 连接」，点「确定」
3. 按钮变绿就是连上了。通知栏会显示状态，点「断开」可随时关闭
4. 想用自己的节点：点「更换线路 / 添加节点」，可以粘贴链接、扫二维码、从相册识别二维码，也可以在别的应用里把链接或二维码图片「分享」给肖勤立VPN。长按节点可以删除

Windows：

1. 下载 `XiaoQinLiVPN-windows-x64.zip`，解压到一个文件夹（例如桌面）
2. 双击 `XiaoQinLiVPN.exe`，Windows 会问是否允许更改设备，点「是」（VPN 需要管理员权限来建立虚拟网卡）
3. 点「连接」
4. 使用期间请保持窗口打开（可以最小化）。关闭窗口就会断开
5. 想用自己的节点：点「更换线路 / 添加节点」，粘贴链接或订阅地址；或点「扫描屏幕上的二维码」；或截图后按 Ctrl+V

## 限制与规则

- 免费线路每台设备每月 10 GB 流量（每台服务器分别计算），每月 1 日自动重置
- 两台服务器的总流量有上限；当月免费流量全部用完时，免费线路暂停到下个月 1 日（自己的节点不受影响）
- 有邀请密钥的人可以在主界面填写，按密钥的额度使用（可以不限量）
- 不支持：TUIC、AnyTLS、WireGuard；要求跳过证书验证（insecure）的节点；Hysteria2 多端口
- 服务器屏蔽 BT 下载和发邮件端口，防止滥用导致服务器被封
- 访问局域网（打印机、路由器）的流量不会经过 VPN，连接期间可能无法访问局域网设备

## 项目结构

| 目录 | 内容 |
|---|---|
| `core/` | VPN 核心（Go）：挑选线路、每日地址计算、启动 Xray-core（含 TUN 全局接管） |
| `core/vpn` | 分享链接与订阅解析（含 Clash YAML）、测速、免费注册 |
| `core/qr`, `core/store` | 识别图片里的二维码；Windows 版的节点列表 |
| `core/cmd/xqlvpn-core` | 命令行版核心，安卓应用以子进程运行它（连接、读链接、下载订阅、测速）；也用于测试 |
| `core/cmd/xqlvpn-win` | Windows 程序：WebView2 窗口 + 核心 + Wintun |
| `core/cmd/xqlvpn-dir` | 生成签名密钥、签名和检查服务器列表（`tools/publish_directory.sh` 用它） |
| `android/` | 安卓应用（Java，VpnService） |
| `server/` | 服务器端：`xqlvpn` 用户管理（免费注册服务、邀请用户、额度、流量统计、服务器总流量），`setup-xray.py` 给 Xray 加入 VPN 入口和注册通道 |
| `tests/` | 服务器工具的测试 |

## 管理员

免费注册：应用第一次连接时自己生成一个密钥，通过 VPN 通道向服务器的注册服务（`xqlvpn serve`，systemd `xqlvpn-signup`，只监听 127.0.0.1）登记，不经过公网。用户随时加入，Xray 不用重启。

在服务器上：

```
xqlvpn add 名字              # 邀请用户，输出的就是密钥
xqlvpn add 名字 --quota 0    # 不限量（默认每月 10 GB）
xqlvpn list                  # 邀请用户本月用量 + 免费用户汇总；--free 列出全部
xqlvpn pool                  # 服务器本月总流量（网卡进+出）和免费线路状态
xqlvpn set pool_limit_gb 20000   # 每月总量；reserve_gb 预留；free_quota_gb 免费额度
xqlvpn disable 名字          # 停用；enable 恢复；del 删除
xqlvpn export | ...          # 邀请用户同步到另一台服务器：xqlvpn import <内容>
```

服务器换地址（例如原来的地址被封锁）：改好私有 JSON 里的地址，重新运行 `tools/gen_servers.py`，然后运行 `tools/publish_directory.sh`。它把加密并签名的服务器列表发布到 DNS（`_xql.freedom8964.com` 的 TXT 记录，另有分段的 `_p1._xql…`，给只能收短记录的 DNS 用）和几个下载地址（dl.freedom8964.com、jsDelivr、GitHub 上的 `directory.txt`）。应用在所有地址都连不上时、以及连接期间每 6 小时会去取最新的列表；只接受用私钥签过名、并且比手上的更新的列表，其他人伪造不了。列表的内容是加密的，不装应用看不出服务器是哪些。

## 构建

服务器的地址和参数不在公开代码里。正式版构建前用 `tools/gen_servers.py <私有 JSON>` 生成 `core/vpn/servers_real.go`（同时写入服务器列表的解密密钥），并加上 `-tags xqlservers`；不加时使用示例服务器（文档专用地址，连不上），只用于编译和测试。

发布前用正式版的核心检查每个服务器地址都能连上：`XQL_KEY=<密钥> xqlvpn-core -probe`。

- 安卓：`ANDROID_HOME=... GRADLE=... android/build-apk.sh release`（需要 Go、JDK 17、Android SDK 和 NDK）
- Windows：`tools/fetch_wintun.sh`，然后在 `core/` 里 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -tags xqlservers -ldflags "-H windowsgui" ./cmd/xqlvpn-win`

## 许可证

GPL-3.0。使用了 [Xray-core](https://github.com/XTLS/Xray-core)（MPL-2.0）、[go-webview2](https://github.com/jchv/go-webview2)（MIT）、[gozxing](https://github.com/makiuchi-d/gozxing)（Apache-2.0）、[screenshot](https://github.com/kbinani/screenshot)（MIT）、[ZXing](https://github.com/zxing/zxing) 与 [zxing-android-embedded](https://github.com/journeyapps/zxing-android-embedded)（Apache-2.0），Windows 版附带官方 [Wintun](https://www.wintun.net/) 驱动（按其 Prebuilt Binaries License 原样分发）。服务器的每日换地址方式与 [UltraLightBrowser](https://github.com/Freecode100Year/UltraLightBrowser) 相同。
