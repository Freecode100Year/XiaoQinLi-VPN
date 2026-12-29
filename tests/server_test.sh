#!/bin/bash
# Tests server/xqlvpn against a stand-in xray (stats from a file) and a temporary config.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
W="$(mktemp -d)"; trap 'rm -rf "$W"' EXIT
export XQLVPN_NO_WAIT=1 XQLVPN_ETC="$W/etc" XQLVPN_XRAY_CONFIG="$W/config.json" XQLVPN_XRAY="$W/xray" STATS="$W/stats.json"
mkdir -p "$W/bin"
cat >"$W/xray" <<'S'
#!/bin/bash
case "$1 $2" in
  "run -test") exit 0 ;;
  "api statsquery") cat "$STATS" 2>/dev/null || echo '{}'; echo '{}' >"$STATS" ;;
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

KA=$("$T" add 阿明 --quota 1)
KB=$("$T" add bob)
check "key is a uuid" grep -qE '^[0-9a-f-]{36}$' <<<"$KA"
check "two clients" test "$(clients | wc -w)" = 2
check "client email is an id, not the name" bash -c "[[ \$(echo '$(clients)') != *阿明* ]]"
check "duplicate refused" bash -c "! '$T' add bob 2>/dev/null"
check "key command" test "$("$T" key 阿明)" = "$KA"

ea="u-${KA:0:8}"
echo "{\"stat\":[{\"name\":\"user>>>$ea>>>traffic>>>uplink\",\"value\":600000000},{\"name\":\"user>>>$ea>>>traffic>>>downlink\",\"value\":600000000}]}" >"$STATS"
"$T" collect
check "over quota disables" bash -c "[[ \$(echo '$(clients)') != *$ea* ]]"
out="$("$T" list)"
check "list shows over" grep -q "阿明.*超额" <<<"$out"
check "bob still on" grep -q "bob.*正常" <<<"$out"
"$T" quota 阿明 5
check "more quota re-enables" grep -q "$ea" <<<"$(clients)"
"$T" disable bob
check "disable removes" bash -c "[[ \$(echo '$(clients)') != *u-${KB:0:8}* ]]"
"$T" enable bob
# a new month starts from zero and re-enables
python3 - <<P
import json; p="$XQLVPN_ETC/users.json"; d=json.load(open(p))
d["users"]["阿明"].update(month="2000-01", over_quota=True, used=9*1024**3); json.dump(d, open(p,"w"))
P
"$T" collect
check "new month resets" grep -q "阿明 *0.00" <<<"$("$T" list)"
check "new month re-enables" grep -q "$ea" <<<"$(clients)"
# export / import keeps local usage
exp="$("$T" export)"
"$T" del bob
"$T" import "$exp"
check "import restores user" grep -q bob <<<"$("$T" list)"
"$T" del bob; "$T" del 阿明
check "placeholder when empty" test "$(clients)" = "u-none"
echo "passed $pass, failed $fail"
((fail == 0))
