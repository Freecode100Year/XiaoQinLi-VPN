#!/usr/bin/env bash
# Signs the server list and publishes it everywhere the apps look (see core/vpn/directory.go):
#   DNS TXT _xql.freedom8964.com, dl.freedom8964.com/xqlvpn/directory.txt, and directory.txt
#   in this repo (raw.githubusercontent.com + jsDelivr).
#   tools/publish_directory.sh [SERVERS.json]     default /root/.xqlvpn-servers.json
# Needs the signing key /root/.xqlvpn-directory-key, core/vpn/servers_real.go (made by tools/gen_servers.py
# with the list key /root/.xqlvpn-directory-secret) and /root/.cloudflare-deploy.env. None of them are in git.
# The published record is encrypted: it says nothing without the app.
set -euo pipefail
cd "$(dirname "$0")/.."
SERVERS=${1:-/root/.xqlvpn-servers.json}
KEY=/root/.xqlvpn-directory-key
TOOL=$(mktemp -d)/xqlvpn-dir
trap 'rm -rf "$(dirname "$TOOL")"' EXIT
(cd core && go build -tags xqlservers -o "$TOOL" ./cmd/xqlvpn-dir) # the list key is in servers_real.go
REC=$("$TOOL" sign "$KEY" "$SERVERS")
echo "record: ${#REC} characters"

# 1. DNS: the whole record at _xql, and in pieces at _p1._xql, _p2._xql, ... for resolvers that
#    drop long answers. TXT strings hold 255 characters at most, so values go in quoted parts.
set -a; . /root/.cloudflare-deploy.env; set +a
API=https://api.cloudflare.com/client/v4
auth=(-H "Authorization: Bearer $CLOUDFLARE_API_TOKEN" -H "Content-Type: application/json")
ZONE=$(curl -fsS "${auth[@]}" "$API/zones?name=freedom8964.com" | python3 -c 'import json,sys; print(json.load(sys.stdin)["result"][0]["id"])')
record_id() { curl -fsS "${auth[@]}" "$API/zones/$ZONE/dns_records?type=TXT&name=$1" | python3 -c 'import json,sys; r=json.load(sys.stdin)["result"]; print(r[0]["id"] if r else "")'; }
put_txt() { # name value
    local body id
    body=$(NAME="$1" VALUE="$2" python3 -c '
import json, os
v = os.environ["VALUE"]
print(json.dumps({"type": "TXT", "name": os.environ["NAME"], "ttl": 300,
    "content": " ".join("\"%s\"" % v[i:i+255] for i in range(0, len(v), 255)),
    "comment": "XiaoQinLi VPN server list (tools/publish_directory.sh)"}))')
    id=$(record_id "$1")
    if [[ -n $id ]]; then
        curl -fsS -X PUT "${auth[@]}" "$API/zones/$ZONE/dns_records/$id" --data "$body" >/dev/null
    else
        curl -fsS -X POST "${auth[@]}" "$API/zones/$ZONE/dns_records" --data "$body" >/dev/null
    fi
}
NAME=_xql.freedom8964.com
put_txt "$NAME" "$REC"
i=0
while IFS= read -r piece; do
    i=$((i + 1))
    put_txt "_p$i.$NAME" "$piece"
done < <("$TOOL" pieces "$REC")
for ((j = i + 1; j <= 8; j++)); do # pieces left over from a longer record
    id=$(record_id "_p$j.$NAME")
    [[ -z $id ]] || curl -fsS -X DELETE "${auth[@]}" "$API/zones/$ZONE/dns_records/$id" >/dev/null
done
echo "dns: ok ($i pieces)"

# 1b. dynv6 neutral domain (_xql.wanmei.dynv6.net): still resolves in mainland China, where
#     freedom8964.com is DNS-poisoned. Same record + pieces, via dynv6's REST API.
if [[ -f /root/.dynv6-credentials ]]; then
    PIECES=$(mktemp)
    "$TOOL" pieces "$REC" > "$PIECES"
    python3 -I tools/publish_dynv6.py "$REC" "$PIECES" || echo "dynv6: skipped (publish failed; other sources still updated)"
    rm -f "$PIECES"
fi

# 2. dl.freedom8964.com (served from /srv/dl on this server).
install -d -m 755 /srv/dl/xqlvpn
printf '%s\n' "$REC" > /srv/dl/xqlvpn/directory.txt.tmp && mv /srv/dl/xqlvpn/directory.txt.tmp /srv/dl/xqlvpn/directory.txt
chmod 644 /srv/dl/xqlvpn/directory.txt
echo "dl: ok"

# 3. The repo copy, then refresh jsDelivr's cache of it.
printf '%s\n' "$REC" > directory.txt
"$TOOL" check directory.txt
if ! git diff --quiet -- directory.txt || ! git ls-files --error-unmatch directory.txt >/dev/null 2>&1; then
    git add directory.txt
    git commit -q -m "Server list $(date -u +%Y-%m-%dT%H:%MZ)" -- directory.txt
    git push -q origin HEAD
    curl -fsS "https://purge.jsdelivr.net/gh/Freecode100Year/XiaoQinLi-VPN@main/directory.txt" >/dev/null || echo "jsdelivr purge failed (its copy refreshes within 12 hours anyway)"
fi
echo "repo: ok"
