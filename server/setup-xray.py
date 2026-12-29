#!/usr/bin/python3
"""Adds the 肖勤立VPN inbound to an existing Xray config (idempotent).

  setup-xray.py CONFIG LISTEN_ADDR PORT

Creates /etc/xqlvpn/reality.json (REALITY key pair and short id, 0600) on first run and
prints the public values the app needs. Adds:
  - inbound "xqlvpn": VLESS + REALITY (vision) on LISTEN_ADDR:PORT, camouflage as the
    server's existing REALITY inbound (same dest / serverNames)
  - stats + api (127.0.0.1:10085, StatsService only) + per-user traffic counters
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
ETC = "/etc/xqlvpn"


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
    inbound = {
        "tag": TAG, "listen": listen, "port": port, "protocol": "vless",
        "settings": {"clients": [], "decryption": "none"},
        "streamSettings": {
            "network": "raw", "security": "reality",
            "realitySettings": {"show": False, "dest": rs.get("dest") or rs.get("target"), "xver": 0,
                                "serverNames": rs["serverNames"], "privateKey": reality["privateKey"],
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
    api["services"] = sorted(set(api.get("services", [])) | {"StatsService"})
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
    if not have_bt:
        rules.append({"inboundTag": [TAG], "protocol": ["bittorrent"], "outboundTag": "block"})
    if not have_mail:
        rules.append({"inboundTag": [TAG], "port": "25,465,587", "outboundTag": "block"})

    tmp = cfg_path + ".xqlvpn-setup.tmp.json"
    with open(tmp, "w") as f:
        json.dump(cfg, f, indent=2, ensure_ascii=False)
        f.write("\n")
    if not inbound["settings"]["clients"]:
        # xray -test needs a client; `xqlvpn sync` replaces it.
        import uuid
        c2 = json.load(open(tmp))
        next(i for i in c2["inbounds"] if i["tag"] == TAG)["settings"]["clients"] = [
            {"id": str(uuid.uuid4()), "email": "u-none", "flow": "xtls-rprx-vision"}]
        json.dump(c2, open(tmp, "w"), indent=2, ensure_ascii=False)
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
