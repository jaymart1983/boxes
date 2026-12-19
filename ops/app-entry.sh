#!/usr/bin/env bash
# Starts Uvicorn (127.0.0.1:8000) and embedded Cloudflare Tunnel (cloudflared) with isolated env vars.
# Set MOVING_TUNNEL=off for local HTTP testing without Cloudflare Tunnel.
set -euo pipefail

log() { printf '[app-entry] %s\n' "$*" >&2; }

tunnel_token="${TUNNEL_TOKEN:-}"
unset TUNNEL_TOKEN TUNNEL_TOKEN_FILE
tunnel_mode="${MOVING_TUNNEL:-on}"
unset MOVING_TUNNEL

if [[ "$tunnel_mode" != "off" && -z "$tunnel_token" ]]; then
  log "TUNNEL_TOKEN is empty. Set TUNNEL_TOKEN in app.env or MOVING_TUNNEL=off for local dev."
  exit 64
fi

pids=()
stop_all() {
  local pid
  for pid in "${pids[@]}"; do
    kill -TERM "$pid" 2>/dev/null || true
  done
}
on_signal() {
  log "Received stop signal. Shutting down processes."
  stop_all
  wait || true
  exit 0
}
trap on_signal TERM INT

bind_host="127.0.0.1"
if [[ "$tunnel_mode" == "off" ]]; then
  bind_host="0.0.0.0"
fi

log "Starting Uvicorn on ${bind_host}:8000."
uvicorn moving.main:app --factory \
  --host "$bind_host" --port 8000 \
  --proxy-headers --forwarded-allow-ips 127.0.0.1 \
  --no-server-header --timeout-graceful-shutdown 20 &
pids+=("$!")

if [[ "$tunnel_mode" != "off" ]]; then
  log "Starting cloudflared with --no-autoupdate."
  env -i PATH=/usr/local/bin:/usr/bin:/bin HOME=/tmp TUNNEL_TOKEN="$tunnel_token" \
    cloudflared tunnel --no-autoupdate --metrics 127.0.0.1:20241 run &
  pids+=("$!")
else
  log "MOVING_TUNNEL=off. cloudflared disabled."
fi
unset tunnel_token

rc=0
wait -n "${pids[@]}" || rc=$?
log "Process exited with code $rc. Stopping remaining processes."
stop_all
wait || true
if [[ $rc -eq 0 ]]; then
  rc=70
fi
exit "$rc"
