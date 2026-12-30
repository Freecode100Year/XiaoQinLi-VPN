#!/usr/bin/env python3
# Publishes the signed directory record to the dynv6 dead-drop (a neutral domain that still
# resolves in mainland China, where freedom8964.com is DNS-poisoned). Writes the whole record
# at _xql.<zone> and the pieces at _p1._xql.<zone> ... for resolvers that drop long answers.
#   tools/publish_dynv6.py <record> <pieces-file>   (pieces-file: one "i/n:..." piece per line)
# Credentials in /root/.dynv6-credentials (zone=, http_token=). The dynv6 REST API is flaky
# from some hosts (intermittent connection resets), so every call is retried.
#
# Records are updated IN PLACE (PATCH), not deleted+recreated: dynv6's ns1 lags on REST changes,
# and deleting first leaves a window where the name has no record, which recursive resolvers
# negative-cache. Updating in place means ns1 keeps serving the (still valid, signed) old record
# until it syncs, while ns2/ns3 serve the new one — and the app always takes the newest valid
# list across resolvers. Duplicate records left by earlier failed runs are pruned to one per name.
import json, os, sys, time, urllib.request, urllib.error

CREDS = "/root/.dynv6-credentials"
API = "https://dynv6.com/api/v2"


def creds():
    zone = token = None
    for line in open(CREDS):
        if line.startswith("zone="):
            zone = line.strip().split("=", 1)[1]
        elif line.startswith("http_token="):
            token = line.strip().split("=", 1)[1]
    if not zone or not token:
        sys.exit("dynv6: zone/http_token missing in " + CREDS)
    return zone, token


def main():
    if len(sys.argv) != 3:
        sys.exit("usage: publish_dynv6.py <record> <pieces-file>")
    rec = sys.argv[1]
    pieces = [l.rstrip("\n") for l in open(sys.argv[2]) if l.strip()]
    zone, token = creds()
    H = {"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json"}

    def req(method, path, body=None):
        data = json.dumps(body).encode() if body is not None else None
        last = None
        for _ in range(6):
            try:
                r = urllib.request.Request(API + path, data=data, headers=H, method=method)
                with urllib.request.urlopen(r, timeout=25) as resp:
                    raw = resp.read().decode()
                    return resp.status, (json.loads(raw) if raw.strip() else None)
            except urllib.error.HTTPError as e:
                return e.code, None
            except Exception as e:
                last = e
                time.sleep(4)
        raise SystemExit(f"dynv6: {method} {path} failed: {last}")

    st, zones = req("GET", "/zones")
    zid = next((z["id"] for z in (zones or []) if z.get("name") == zone), None)
    if not zid:
        sys.exit(f"dynv6: zone {zone} not found")
    base = f"/zones/{zid}/records"

    want = {"_xql": rec}
    for i, p in enumerate(pieces, 1):
        want[f"_p{i}._xql"] = p

    _, existing = req("GET", base)
    # Group every _xql / _pN._xql TXT record by name (there may be duplicates from failed runs).
    by_name = {}
    for r in (existing or []):
        n = r.get("name", "")
        if r.get("type") == "TXT" and (n == "_xql" or (n.startswith("_p") and n.endswith("._xql"))):
            by_name.setdefault(n, []).append(r)

    for name, data in want.items():
        recs = by_name.pop(name, [])
        if recs:
            keep = recs[0]
            if keep.get("data") != data:
                st, _ = req("PATCH", f"{base}/{keep['id']}", {"data": data})
                if st != 200:
                    sys.exit(f"dynv6: patch {name} -> HTTP {st}")
            for dup in recs[1:]:  # prune duplicates
                req("DELETE", f"{base}/{dup['id']}")
        else:
            st, _ = req("POST", base, {"name": name, "type": "TXT", "data": data})
            if st != 200:
                sys.exit(f"dynv6: create {name} -> HTTP {st}")
    # Delete leftover names not wanted anymore (stale pieces from a longer record, dups included).
    for name, recs in by_name.items():
        for r in recs:
            req("DELETE", f"{base}/{r['id']}")
    print(f"dynv6: ok ({len(pieces)} pieces) at _xql.{zone}")


if __name__ == "__main__":
    main()
