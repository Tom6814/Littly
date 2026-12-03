#!/usr/bin/env bash
# Smoke-test the single product entry: one process serves the console pages and
# the Littly API. Uses a throwaway data directory; never touches real state.
#
#   scripts/smoke-littly.sh            # expects littly-ui/dist to exist
#   PORT=18111 scripts/smoke-littly.sh
#
# Requires: go, curl, python3. Prints measured RSS/idle CPU at the end.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
PORT="${PORT:-18101}"
ADDR="127.0.0.1:${PORT}"
TOKEN="${LITTLY_ADMIN_TOKEN:-smoke-$$-token}"
DIST="${LITTLY_UI_DIST:-$ROOT/littly-ui/dist}"
OWN_BIN=0
if [ -z "${BIN:-}" ]; then
  BIN="$(mktemp -t littly-smoke.XXXXXX)"
  OWN_BIN=1
fi
DATA="$(mktemp -d -t littly-smoke-data.XXXXXX)"
COOKIES="$(mktemp -t littly-smoke-cookies.XXXXXX)"

if [ ! -f "$DIST/index.html" ]; then
  echo "missing console build at $DIST (run: cd littly-ui && pnpm build)" >&2
  exit 2
fi

export PATH="${HOME}/.local/bin:${PATH}"
if [ "$OWN_BIN" = 1 ]; then
  GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go build -o "$BIN" ./cmd/littly
fi

LITTLY_DATA_DIR="$DATA" LITTLY_ADMIN_TOKEN="$TOKEN" VOICE_TOKEN_SECRET="smoke-voice" \
  LITTLY_UI_DIST="$DIST" LITTLY_ADDR="$ADDR" "$BIN" >"$DATA/server.log" 2>&1 &
PID=$!
cleanup() {
  kill "$PID" 2>/dev/null || true
  wait "$PID" 2>/dev/null || true
  rm -f "$COOKIES"
  rm -rf "$DATA"
  if [ "$OWN_BIN" = 1 ]; then rm -f "$BIN"; fi
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; echo "--- server log ---" >&2; tail -20 "$DATA/server.log" >&2; exit 1; }

for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://${ADDR}/littly/api/ready" 2>/dev/null && break
  sleep 0.2
done
curl -fsS -o /dev/null "http://${ADDR}/littly/api/ready" || fail "server did not become ready"

ready="$(curl -fsS "http://${ADDR}/littly/api/ready")"
python3 - "$ready" <<'PY' || fail "ready payload is not ready"
import json,sys
d=json.loads(sys.argv[1])
assert d.get("ready") is True, d
core=d.get("core") or {}
build=core.get("build") or {}
assert build.get("stamp"), f"missing build stamp: {core}"
print("ready:", json.dumps({"ready":d["ready"],"degraded":d.get("degraded",[]),
                            "build":build.get("stamp"),"state_schema":core.get("state_schema")}, ensure_ascii=False))
PY

code="$(curl -s -o "$DATA/ui.html" -w '%{http_code}' "http://${ADDR}/littly/")"
[ "$code" = 200 ] || fail "console root returned $code"
grep -q 'id="app"' "$DATA/ui.html" || fail "console root is not the app shell"

code="$(curl -s -o /dev/null -w '%{http_code}' "http://${ADDR}/littly/today")"
[ "$code" = 200 ] || fail "client-route deep link returned $code"

asset="$(ls "$DIST/assets" | grep -E '^index-.*\.js$' | head -1)"
code="$(curl -s -o /dev/null -w '%{http_code}' "http://${ADDR}/littly/assets/${asset}")"
[ "$code" = 200 ] || fail "console asset returned $code"

code="$(curl -s -o /dev/null -w '%{http_code}' "http://${ADDR}/littly/api/today")"
[ "$code" = 401 ] || fail "unauthenticated API returned $code, want 401"

code="$(curl -s -c "$COOKIES" -H 'content-type: application/json' \
  -d "{\"token\":\"${TOKEN}\"}" -o /dev/null -w '%{http_code}' "http://${ADDR}/littly/api/auth/login")"
[ "$code" = 200 ] || fail "login returned $code"

code="$(curl -s -b "$COOKIES" -o "$DATA/today.json" -w '%{http_code}' "http://${ADDR}/littly/api/today")"
[ "$code" = 200 ] || fail "today returned $code"
python3 - "$DATA/today.json" <<'PY' || fail "today payload lacks the day shape"
import json,sys
d=json.load(open(sys.argv[1]))
for key in ("activities","goals","counts","health"):
    assert key in d, f"missing {key}"
print("today: activities=%d goals=%d" % (len(d.get("activities") or []), len(d.get("goals") or [])))
PY

# Extensions: shipped, off by default, toggleable through the typed API.
code="$(curl -s -b "$COOKIES" -o "$DATA/ext.json" -w '%{http_code}' "http://${ADDR}/littly/api/extensions")"
[ "$code" = 200 ] || fail "extensions returned $code"
python3 - "$DATA/ext.json" <<'PYEXT' || fail "extension list lacks the shipped RSS extension"
import json,sys
d=json.load(open(sys.argv[1]))
exts={e["id"]:e for e in d.get("extensions") or []}
assert "rss" in exts, d
assert exts["rss"]["enabled"] is False, "shipped extension must be off by default"
assert "reading" in exts, "second host extension missing from the list"
print("extensions:", ",".join(sorted(exts)))
PYEXT
code="$(curl -s -H "Authorization: Bearer ${TOKEN}" -H 'content-type: application/json' -d '{"enabled":true}' \
  -o "$DATA/ext-on.json" -w '%{http_code}' "http://${ADDR}/littly/api/extensions/rss")"
[ "$code" = 200 ] || fail "enabling rss returned $code"
python3 - "$DATA/ext-on.json" <<'PYEXT' || fail "rss did not become enabled"
import json,sys
d=json.load(open(sys.argv[1]))
assert d.get("enabled") is True, d
print("extension rss: enabled")
PYEXT

# The smoke instance starts with shell access off; the brake is only reachable
# when the operator enabled shell at all.
code="$(curl -s -H "Authorization: Bearer ${TOKEN}" -X PUT -H 'content-type: application/json' \
  -d '{"allow_shell":true}' -o /dev/null -w '%{http_code}' "http://${ADDR}/littly/api/config")"
[ "$code" = 200 ] || fail "enabling shell for the approval check returned $code"

# Approval loop: a dangerous command must wait for a human, appear on today,
# and be answerable. It must not run on its own.
code="$(curl -s -H "Authorization: Bearer ${TOKEN}" -H 'content-type: application/json' \
  -d '{"command":"rm -rf /tmp/littly-smoke-never"}' \
  -o "$DATA/term.json" -w '%{http_code}' "http://${ADDR}/littly/api/terminal")"
[ "$code" = 200 ] || fail "terminal request returned $code"
python3 - "$DATA/term.json" <<'PYAPV' || fail "dangerous command was not held for approval"
import json,sys
d=json.load(open(sys.argv[1]))
out=d.get("output") or ""
assert "等待主人批准" in out or "approval=" in out, out
print("approval: held")
PYAPV
code="$(curl -s -b "$COOKIES" -o "$DATA/today2.json" -w '%{http_code}' "http://${ADDR}/littly/api/today")"
[ "$code" = 200 ] || fail "today (approvals) returned $code"
apv="$(python3 - "$DATA/today2.json" <<'PYAPV'
import json,sys
d=json.load(open(sys.argv[1]))
items=d.get("approvals") or []
assert items, "approval missing from today"
print(items[0]["id"])
PYAPV
)" || fail "today does not expose the pending approval"
code="$(curl -s -H "Authorization: Bearer ${TOKEN}" -X POST -o "$DATA/deny.json" -w '%{http_code}' \
  "http://${ADDR}/littly/api/approvals/${apv}/deny")"
[ "$code" = 200 ] || fail "deny returned $code"
grep -q '"status":"denied"' "$DATA/deny.json" || fail "approval was not denied"

# Resource observation on this host. This is not a 2c/4G target measurement.
sleep 3
RSS_KB="$(ps -o rss= -p "$PID" | tr -d ' ')"
CPU="$(ps -o %cpu= -p "$PID" | tr -d ' ')"
echo "process: rss=$((RSS_KB/1024))MB cpu=${CPU}% (host: $(uname -sm); not the 2c/4G target)"
echo "OK: single entry serves console + API"
