#!/bin/bash
# Tests server/xqlvpn against a stand-in xray (stats from a file, live users in a file) and
# a temporary config, including the sign-up service over HTTP.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
W="$(mktemp -d)"
SERVE_PID=
trap '[ -n "$SERVE_PID" ] && kill $SERVE_PID 2>/dev/null; rm -rf "$W"' EXIT
export XQLVPN_NO_WAIT=1 XQLVPN_ETC="$W/etc" XQLVPN_XRAY_CONFIG="$W/config.json" XQLVPN_XRAY="$W/xray" \
  STATS="$W/stats.json" LIVE="$W/live.txt" XQLVPN_PROC_NET_DEV="$W/netdev" XQLVPN_BOOT_ID="$W/bootid" \
  XQLVPN_SERVE_PORT=$((20000 + RANDOM % 20000))
mkdir -p "$W/bin"
echo boot1 >"$W/bootid"
netdev() { printf 'Inter-|\n face |\n  eth9: %s 0 0 0 0 0 0 0 %s 0 0 0 0 0 0 0\n' "$1" "$2" >"$W/netdev"; }
netdev 0 0
touch "$LIVE"
# Stand-in xray: "live" users are lines (email) in $LIVE.
cat >"$W/xray" <<'S'
#!/bin/bash
case "$1 $2" in
  "run -test") exit 0 ;;
  "api statsquery")
    if [[ " $* " == *" -reset "* ]]; then cat "$STATS" 2>/dev/null || echo '{}'; echo '{}' >"$STATS"
    else cat "$STATS" 2>/dev/null || echo '{}'; fi ;;
  "api inbounduser")
    python3 -c 'import json,sys;print(json.dumps({"users":[{"email":l.strip()} for l in open(sys.argv[1]) if l.strip()]}))' "$LIVE" ;;
  "api adu")
    python3 - "${@: -1}" "$LIVE" <<'P'
import json,sys
live=[l.strip() for l in open(sys.argv[2]) if l.strip()]
n=0
for c in json.load(open(sys.argv[1]))["inbounds"][0]["settings"]["clients"]:
    if c["email"] not in live: live.append(c["email"]); n+=1
open(sys.argv[2],"w").write("".join(e+"\n" for e in live))
print(f"Added {n} user(s) in total.")
P
    ;;
  "api rmu")
    shift 2; rm_=" $* "
    grep -v '^$' "$LIVE" | while read -r e; do [[ "$rm_" == *" $e "* ]] || echo "$e"; done >"$LIVE.new"; mv "$LIVE.new" "$LIVE" ;;
esac
S
printf '#!/bin/bash\nexit 0\n' >"$W/bin/systemctl"
chmod +x "$W/xray" "$W/bin/systemctl"
export PATH="$W/bin:$PATH"
cat >"$XQLVPN_XRAY_CONFIG" <<'J'
{"inbounds":[{"tag":"xqlvpn","listen":"127.0.0.1","port":1,"protocol":"vless","settings":{"clients":[],"decryption":"none"}}]}
J
T="$ROOT/server/xqlvpn"
pass=0 fail=0
check() { local n="$1"; shift; if "$@"; then pass=$((pass+1)); else fail=$((fail+1)); echo "FAIL: $n"; fi; }
clients() { python3 -c "import json;print(' '.join(c['email'] for c in json.load(open('$XQLVPN_XRAY_CONFIG'))['inbounds'][0]['settings']['clients']))"; }
live() { tr '\n' ' ' <"$LIVE"; }
has() { [[ " $1 " == *" $2 "* ]]; }

KA=$("$T" add 阿明 --quota 1)
KB=$("$T" add bob)
ea="u-${KA:0:8}" eb="u-${KB:0:8}"
check "key is a uuid" grep -qE '^[0-9a-f-]{36}$' <<<"$KA"
check "signup + two clients" test "$(clients | wc -w)" = 3
check "signup client always there" has "$(clients)" signup
check "added live too" has "$(live)" "$ea"
check "client email is an id, not the name" bash -c "[[ '$(clients)' != *阿明* ]]"
check "duplicate refused" bash -c "! '$T' add bob 2>/dev/null"
check "free- names reserved" bash -c "! '$T' add free-x 2>/dev/null"
check "key command" test "$("$T" key 阿明)" = "$KA"

echo "{\"stat\":[{\"name\":\"user>>>$ea>>>traffic>>>uplink\",\"value\":600000000},{\"name\":\"user>>>$ea>>>traffic>>>downlink\",\"value\":600000000}]}" >"$STATS"
"$T" collect
check "over quota leaves the config" bash -c "! [[ ' $(clients) ' == *' $ea '* ]]"
check "over quota removed live" bash -c "! [[ ' $(live) ' == *' $ea '* ]]"
out="$("$T" list)"
check "list shows over" grep -q "阿明.*超额" <<<"$out"
check "bob still on" grep -q "bob.*正常" <<<"$out"
"$T" quota 阿明 5
check "more quota re-enables" has "$(live)" "$ea"
"$T" disable bob
check "disable removes" bash -c "! [[ ' $(live) ' == *' $eb '* ]]"
"$T" enable bob
check "enable adds back" has "$(live)" "$eb"
# a new month starts from zero and re-enables
python3 - <<P
import json; p="$XQLVPN_ETC/users.json"; d=json.load(open(p))
d["users"]["阿明"].update(month="2000-01", over_quota=True, used=9*1024**3); json.dump(d, open(p,"w"))
P
"$T" collect
check "new month resets" grep -q "阿明 *0.00" <<<"$("$T" list)"
check "new month re-enables" has "$(live)" "$ea"

# ---- sign-up service
"$T" serve & SERVE_PID=$!
U="http://127.0.0.1:$XQLVPN_SERVE_PORT"
for _ in $(seq 50); do curl -s -o /dev/null "$U/" && break; sleep 0.1; done
FK=$(python3 -c 'import uuid;print(uuid.uuid4())')
ef="u-${FK:0:8}"
r=$(curl -s -d "{\"key\":\"$FK\"}" "$U/v1/signup")
check "signup ok" grep -q '"ok": true' <<<"$r"
check "signup quota 10 GB" grep -q "\"quota\": $((10*1024**3))" <<<"$r"
check "signup added live" has "$(live)" "$ef"
check "signup in config" has "$(clients)" "$ef"
r=$(curl -s -d "{\"key\":\"$FK\"}" "$U/v1/signup")
check "signup again is fine" grep -q '"ok": true' <<<"$r"
check "one free user" test "$(grep -c "\"free\": true" "$XQLVPN_ETC/users.json")" = 1
check "bad key refused" test "$(curl -s -o /dev/null -w '%{http_code}' -d '{"key":"nope"}' "$U/v1/signup")" = 400
check "signup key refused" test "$(curl -s -o /dev/null -w '%{http_code}' -d '{"key":"6f1c2a9e-4b7d-4e35-9a10-2d8c5e7f3b41"}' "$U/v1/signup")" = 400
r=$(curl -s "$U/v1/usage?key=$FK")
check "usage ok" grep -q '"ok": true' <<<"$r"
echo "{\"stat\":[{\"name\":\"user>>>$ef>>>traffic>>>downlink\",\"value\":2000000000}]}" >"$STATS"
r=$(curl -s "$U/v1/usage?key=$FK")
check "usage counts live traffic" grep -q '"used": 2000000000' <<<"$r"
check "free users hidden in list" bash -c "! '$T' list | grep -q free-"
check "list --free shows them" bash -c "'$T' list --free | grep -q free-"
check "list counts free users" bash -c "'$T' list | grep -q '免费用户 1 人'"
echo "{\"stat\":[{\"name\":\"user>>>$ef>>>traffic>>>downlink\",\"value\":$((11*1024**3))}]}" >"$STATS"
"$T" collect
r=$(curl -s "$U/v1/usage?key=$FK")
check "free user over 10 GB" grep -q '"reason": "used_up"' <<<"$r"
check "free user over removed live" bash -c "! [[ ' $(live) ' == *' $ef '* ]]"

# ---- the pool: interface traffic in + out against limit - reserve
"$T" set pool_limit_gb 100
"$T" set reserve_gb 10
"$T" set iface eth9
"$T" collect                                   # first reading: nothing counted yet
netdev $((50*1024**3)) $((30*1024**3)); "$T" collect
check "pool counts in+out" grep -q "80.00 GB" <<<"$("$T" pool)"
check "pool still open" grep -q "开放" <<<"$("$T" pool)"
FK2=$(python3 -c 'import uuid;print(uuid.uuid4())')
curl -s -d "{\"key\":\"$FK2\"}" "$U/v1/signup" >/dev/null
check "second free user live" has "$(live)" "u-${FK2:0:8}"
netdev $((60*1024**3)) $((31*1024**3)); "$T" collect
check "pool closed at limit - reserve" grep -q "已暂停" <<<"$("$T" pool)"
check "pool closed removes free users" bash -c "! [[ ' $(live) ' == *' u-${FK2:0:8} '* ]]"
check "invited users stay" has "$(live)" "$eb"
r=$(curl -s -d "{\"key\":\"$(python3 -c 'import uuid;print(uuid.uuid4())')\"}" "$U/v1/signup")
check "no new sign-ups when closed" grep -q '"reason": "pool"' <<<"$r"
echo boot2 >"$W/bootid"; netdev $((1*1024**3)) 0; "$T" collect
check "reboot: counters restart, total kept" grep -q "92.00 GB" <<<"$("$T" pool)"
"$T" set pool_limit_gb 1000
check "bigger pool reopens" has "$(live)" "u-${FK2:0:8}"

# ---- pruning of unused free users
python3 - <<P
import json; p="$XQLVPN_ETC/users.json"; d=json.load(open(p))
for u in d["users"].values():
    if u.get("id") == "$FK2": u.update(created="2000-01-01", used=0)
json.dump(d, open(p,"w"))
P
"$T" collect
check "unused free user pruned" bash -c "! grep -q '$FK2' '$XQLVPN_ETC/users.json'"
check "used free user kept" grep -q "$FK" "$XQLVPN_ETC/users.json"

# ---- export / import: invited users only, local free users kept
exp="$("$T" export)"
check "export has no free users" bash -c "! base64 -d <<<'$exp' | grep -q free-"
"$T" del bob
"$T" import "$exp"
check "import restores user" grep -q bob <<<"$("$T" list)"
check "import keeps free users" grep -q "$FK" "$XQLVPN_ETC/users.json"
"$T" del bob; "$T" del 阿明
check "only signup + free left" test "$(clients)" = "signup $ef" -o "$(clients)" = "signup"
echo "passed $pass, failed $fail"
((fail == 0))
