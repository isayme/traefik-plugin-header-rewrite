#!/usr/bin/env bash
set -uo pipefail

cd "$(dirname "$0")"

BASE_URL="${BASE_URL:-http://127.0.0.1:8090}"
PASS_COUNT=0
FAIL_COUNT=0

pass() {
  PASS_COUNT=$((PASS_COUNT + 1))
  printf 'PASS: %s\n' "$1"
}

fail() {
  FAIL_COUNT=$((FAIL_COUNT + 1))
  printf 'FAIL: %s\n' "$1" >&2
  if [[ $# -gt 1 ]]; then
    printf '      %s\n' "$2" >&2
  fi
}

random_value() {
  if command -v openssl >/dev/null 2>&1; then
    printf '%s-%s' "$1" "$(openssl rand -hex 8)"
  else
    printf '%s-%s-%s-%s' "$1" "$RANDOM" "$RANDOM" "$(date +%s%N)"
  fi
}

request() {
  curl -sS --max-time 10 "$@" "${BASE_URL}/"
}

response_headers() {
  curl -sS --max-time 10 -o /dev/null -w '%{header_json}' "$@" "${BASE_URL}/"
}

assert_jq() {
  local desc="$1"
  local json="$2"
  shift 2

  if jq -e "$@" <<<"${json}" >/dev/null 2>&1; then
    pass "${desc}"
  else
    fail "${desc}" "response: ${json}"
  fi
}

wait_ready() {
  local i
  for i in $(seq 1 60); do
    if curl -sS --max-time 2 -o /dev/null -H 'Host: echo1.localtest.me' "${BASE_URL}/" 2>/dev/null; then
      return 0
    fi
    sleep 1
  done
  echo "service ${BASE_URL} is not ready" >&2
  return 1
}

if ! command -v curl >/dev/null 2>&1 || ! command -v jq >/dev/null 2>&1; then
  echo "curl and jq are required" >&2
  exit 1
fi

if [[ "${SKIP_COMPOSE:-0}" != "1" ]]; then
  docker compose up -d --force-recreate
  trap 'if [[ "${KEEP_ENV:-0}" != "1" ]]; then docker compose down; fi' EXIT
fi

wait_ready || exit 1

# ---------------------------------------------------------------------------
# 请求 header 改写：Host = echo1.localtest.me
# ---------------------------------------------------------------------------
echo "== 请求 header: Host = echo1.localtest.me =="

resp=$(request -H 'Host: echo1.localtest.me')
assert_jq "host is rewritten to not-echo1.localtest.me" "${resp}" \
  '.host == "not-echo1.localtest.me"'

# ---------------------------------------------------------------------------
# 请求 header 改写：Host = echo2.localtest.me
# ---------------------------------------------------------------------------
echo "== 请求 header: Host = echo2.localtest.me =="

rand_a=$(random_value x-a)
resp=$(request -H 'Host: echo2.localtest.me' -H "x-a: ${rand_a}")
assert_jq "request set: existing x-a is replaced with v-a" "${resp}" \
  '.headers["X-A"] == "v-a"'

resp=$(request -H 'Host: echo2.localtest.me')
assert_jq "request set: missing x-a is set to v-a" "${resp}" \
  '.headers["X-A"] == "v-a"'

rand_d=$(random_value x-d)
resp=$(request -H 'Host: echo2.localtest.me' -H "x-d: ${rand_d}")
assert_jq "request add: existing x-d becomes array containing x-d" "${resp}" \
  '(.headers["X-D"] | type) == "array" and (.headers["X-D"] | index("x-d") != null)'

resp=$(request -H 'Host: echo2.localtest.me')
assert_jq "request add: missing x-d is set to x-d" "${resp}" \
  '.headers["X-D"] == "x-d"'

rand_b=$(random_value x-b)
resp=$(request -H 'Host: echo2.localtest.me' -H "x-b: ${rand_b}")
assert_jq "request replace: existing x-b is replaced with v-b" "${resp}" \
  '.headers["X-B"] == "v-b"'

resp=$(request -H 'Host: echo2.localtest.me')
assert_jq "request replace: missing x-b is still absent" "${resp}" \
  '.headers | has("X-B") | not'

rand_c=$(random_value x-c)
resp=$(request -H 'Host: echo2.localtest.me' -H "x-c: ${rand_c}")
assert_jq "request remove: existing x-c is removed" "${resp}" \
  '.headers | has("X-C") | not'

resp=$(request -H 'Host: echo2.localtest.me')
assert_jq "request remove: missing x-c stays absent" "${resp}" \
  '.headers | has("X-C") | not'

rand_host=$(random_value proxy-host)
rand_port=$(random_value proxy-port)
resp=$(request -H 'Host: echo2.localtest.me' \
  -H "x-proxy-host: ${rand_host}" -H "x-proxy-port: ${rand_port}")
assert_jq "request remove glob: x-proxy-* headers are removed when present" "${resp}" \
  '(.headers | has("X-Proxy-Host") | not) and (.headers | has("X-Proxy-Port") | not)'

resp=$(request -H 'Host: echo2.localtest.me')
assert_jq "request remove glob: x-proxy-* headers stay absent when missing" "${resp}" \
  '(.headers | has("X-Proxy-Host") | not) and (.headers | has("X-Proxy-Port") | not)'

# ---------------------------------------------------------------------------
# 响应 header 改写：Host = echo3.localtest.me（无初始响应测试 header）
# ---------------------------------------------------------------------------
echo "== 响应 header: Host = echo3.localtest.me =="

resp=$(response_headers -H 'Host: echo3.localtest.me')
assert_jq "echo3 response set: x-aa = v-aa" "${resp}" \
  '.["x-aa"] == ["v-aa"]'

resp=$(response_headers -H 'Host: echo3.localtest.me')
assert_jq "echo3 response replace: missing x-bb stays absent" "${resp}" \
  '.["x-bb"] | not'

resp=$(response_headers -H 'Host: echo3.localtest.me')
assert_jq "echo3 response add: x-cc = v-cc" "${resp}" \
  '.["x-cc"] == ["v-cc"]'

resp=$(response_headers -H 'Host: echo3.localtest.me')
assert_jq "echo3 response remove: missing x-dd stays absent" "${resp}" \
  '.["x-dd"] | not'

resp=$(response_headers -H 'Host: echo3.localtest.me')
assert_jq "echo3 response remove glob: x-ee-a and x-ee-b stay absent" "${resp}" \
  '(.["x-ee-a"] | not) and (.["x-ee-b"] | not)'

# ---------------------------------------------------------------------------
# 响应 header 改写：Host = echo4.localtest.me（前置 headers 中间件注入初始 header）
# ---------------------------------------------------------------------------
echo "== 响应 header: Host = echo4.localtest.me =="

resp=$(response_headers -H 'Host: echo4.localtest.me')
assert_jq "echo4 response set: x-aa = v-aa" "${resp}" \
  '.["x-aa"] == ["v-aa"]'

resp=$(response_headers -H 'Host: echo4.localtest.me')
assert_jq "echo4 response replace: x-bb is replaced with v-bb" "${resp}" \
  '.["x-bb"] == ["v-bb"]'

resp=$(response_headers -H 'Host: echo4.localtest.me')
assert_jq "echo4 response add: x-cc has 2 values including v-cc" "${resp}" \
  '(.["x-cc"] | type) == "array" and (.["x-cc"] | length) == 2 and (.["x-cc"] | index("v-cc") != null)'

resp=$(response_headers -H 'Host: echo4.localtest.me')
assert_jq "echo4 response remove: x-dd is removed" "${resp}" \
  '.["x-dd"] | not'

resp=$(response_headers -H 'Host: echo4.localtest.me')
assert_jq "echo4 response remove glob: x-ee-a and x-ee-b are removed" "${resp}" \
  '(.["x-ee-a"] | not) and (.["x-ee-b"] | not)'

echo
echo "passed: ${PASS_COUNT}, failed: ${FAIL_COUNT}"
[[ ${FAIL_COUNT} -eq 0 ]]
