#!/usr/bin/python3
"""Adds the 肖勤立VPN inbound to an existing Xray config (idempotent).

  setup-xray.py CONFIG LISTEN_ADDR PORT

Creates /etc/xqlvpn/reality.json (REALITY key pair and short id, 0600) on first run and
prints the public values the app needs. Adds:
  - inbound "xqlvpn": VLESS + REALITY (vision) on LISTEN_ADDR:PORT, camouflage as the
    server's existing REALITY inbound (same dest / serverNames)
  - stats + api (127.0.0.1:10085: StatsService, HandlerService for adding users live)
    + per-user traffic counters
  - the sign-up route: VPN users may reach the made-up host signup.xqlvpn, which goes to
    the sign-up service on 127.0.0.1:10086 (`xqlvpn serve`); the public "signup" client
    may reach nothing else
  - the inbound to the existing anti-abuse rules (BitTorrent, mail ports); adds them if missing
The config is written only if `xray run -test` accepts it; a backup is kept next to it.
"""
import base64
import json
import os
import secrets
import shutil
import subprocess
import sys
import time

TAG = "xqlvpn"
LEGACY_NAMES = ["www.microsoft.com"]
ETC = "/etc/xqlvpn"
SIGNUP_KEY = "6f1c2a9e-4b7d-4e35-9a10-2d8c5e7f3b41"  # same as in xqlvpn and the app
SIGNUP_OUT = "xqlvpn-signup"


def x25519():
    out = subprocess.run(["xray", "x25519"], capture_output=True, text=True, check=True).stdout
    vals = {}
    for line in out.splitlines():
        k, _, v = line.partition(":")
        vals[k.strip().lower()] = v.strip()
    priv = next((v for k, v in vals.items() if k.replace(" ", "") == "privatekey"), None)
    pub = next((v for k, v in vals.items() if "publickey" in k.replace(" ", "") or k == "password"), None)
    if not priv or not pub:
        sys.exit("xray x25519 output not understood:\n" + out)
    return priv, pub


def main(cfg_path, listen, port):
    port = int(port)
    os.makedirs(ETC, mode=0o700, exist_ok=True)
    rpath = os.path.join(ETC, "reality.json")
    if os.path.exists(rpath):
        reality = json.load(open(rpath))
    else:
        priv, pub = x25519()
        reality = {"privateKey": priv, "publicKey": pub, "shortId": secrets.token_hex(8)}
        with open(os.open(rpath, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
            json.dump(reality, f, indent=2)

    cfg = json.load(open(cfg_path))
    template = next((i for i in cfg["inbounds"]
                     if i.get("streamSettings", {}).get("security") == "reality" and i.get("tag") != TAG), None)
    if template is None:
        sys.exit("no REALITY inbound to copy the camouflage from")
    rs = template["streamSettings"]["realitySettings"]
    # 0.2.0 was released with www.microsoft.com as the name it sends; keep accepting it.
    # (The camouflage site answers any name the same way, so this shows nothing new.)
    names = list(rs["serverNames"]) + [n for n in LEGACY_NAMES if n not in rs["serverNames"]]
    inbound = {
        "tag": TAG, "listen": listen, "port": port, "protocol": "vless",
        "settings": {"clients": [], "decryption": "none"},
        "streamSettings": {
            "network": "raw", "security": "reality",
            "realitySettings": {"show": False, "dest": rs.get("dest") or rs.get("target"), "xver": 0,
                                "serverNames": names, "privateKey": reality["privateKey"],
                                "shortIds": [reality["shortId"]]},
        },
        "sniffing": {"enabled": True, "destOverride": ["http", "tls", "quic"], "routeOnly": True},
    }
    old = next((i for i in cfg["inbounds"] if i.get("tag") == TAG), None)
    if old:
        inbound["settings"]["clients"] = old.get("settings", {}).get("clients", [])
        cfg["inbounds"][cfg["inbounds"].index(old)] = inbound
    else:
        cfg["inbounds"].append(inbound)

    cfg["stats"] = cfg.get("stats", {})
    api = cfg.setdefault("api", {"tag": "api"})
    api["listen"] = "127.0.0.1:10085"
    api["services"] = sorted(set(api.get("services", [])) | {"StatsService", "HandlerService"})
    pol = cfg.setdefault("policy", {})
    lvl = pol.setdefault("levels", {}).setdefault("0", {})
    lvl["statsUserUplink"] = lvl["statsUserDownlink"] = True

    rules = cfg.setdefault("routing", {}).setdefault("rules", [])
    have_bt = have_mail = False
    for r in rules:
        if "bittorrent" in r.get("protocol", []) and r.get("outboundTag") == "block":
            r.setdefault("inboundTag", [])
            if TAG not in r["inboundTag"]:
                r["inboundTag"].append(TAG)
            have_bt = True
        if r.get("port") == "25,465,587" and r.get("outboundTag") == "block":
            r.setdefault("inboundTag", [])
            if TAG not in r["inboundTag"]:
                r["inboundTag"].append(TAG)
            have_mail = True
    # Sign-up rules go first, before anything that could send the made-up host elsewhere.
    rules[:] = [r for r in rules if r.get("outboundTag") != SIGNUP_OUT and r.get("ruleTag") != "xqlvpn-signup-only"]
    rules[0:0] = [
        {"inboundTag": [TAG], "domain": ["full:signup.xqlvpn"], "outboundTag": SIGNUP_OUT},
        {"inboundTag": [TAG], "user": ["signup"], "outboundTag": "block", "ruleTag": "xqlvpn-signup-only"},
    ]
    outs = cfg.setdefault("outbounds", [])
    outs[:] = [o for o in outs if o.get("tag") != SIGNUP_OUT]
    outs.append({"tag": SIGNUP_OUT, "protocol": "freedom", "settings": {
        "redirect": "127.0.0.1:10086",
        # Freedom refuses local addresses by default; this one is the point.
        "firewall": [{"action": "allow", "ip": ["127.0.0.1"], "port": "10086"}]}})
    if not any(o.get("tag") == "block" for o in outs):
        outs.append({"tag": "block", "protocol": "freedom",
                     "settings": {"firewall": [{"action": "block", "delay": 0, "logLevel": "none"}]}})
    clients = inbound["settings"]["clients"]
    if not any(c.get("email") == "signup" for c in clients):
        clients.insert(0, {"id": SIGNUP_KEY, "email": "signup", "flow": "xtls-rprx-vision"})
    clients[:] = [c for c in clients if c.get("email") != "u-none"]
    if not have_bt:
        rules.append({"inboundTag": [TAG], "protocol": ["bittorrent"], "outboundTag": "block"})
    if not have_mail:
        rules.append({"inboundTag": [TAG], "port": "25,465,587", "outboundTag": "block"})

    tmp = cfg_path + ".xqlvpn-setup.tmp.json"
    with open(tmp, "w") as f:
        json.dump(cfg, f, indent=2, ensure_ascii=False)
        f.write("\n")
    t = subprocess.run(["xray", "run", "-test", "-c", tmp], capture_output=True, text=True)
    if t.returncode != 0:
        os.unlink(tmp)
        sys.exit("xray -test failed, nothing changed:\n" + t.stdout[-3000:] + t.stderr[-3000:])
    backup = f"{cfg_path}.bak-xqlvpn-{time.strftime('%Y%m%d-%H%M%S')}"
    shutil.copy2(cfg_path, backup)
    st = os.stat(cfg_path)
    os.chmod(tmp, st.st_mode & 0o777)
    os.chown(tmp, st.st_uid, st.st_gid)
    os.replace(tmp, cfg_path)
    print(f"backup={backup}")
    print(f"publicKey={reality['publicKey']}")
    print(f"shortId={reality['shortId']}")
    print(f"serverName={rs['serverNames'][0]}")


if __name__ == "__main__":
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    main(*sys.argv[1:])
