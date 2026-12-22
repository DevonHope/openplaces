#!/usr/bin/env bash
# Runs the router (Valhalla) on the newest road data in /routing/graphs, and moves to a newer
# set without a gap: it starts a second router on the other port, waits until that one answers,
# names it in active.json, where OpenPlaces looks, and only then stops the first.
set -uo pipefail

root=/routing
declare -A pid
active="" port=8003 # the first router takes the other port, 8002
trap 'kill "${pid[@]}" 2>/dev/null; wait; exit 0' TERM INT

newest() { find "$root/graphs" -mindepth 1 -maxdepth 1 -type d ! -name '*.bad' 2>/dev/null | sort | tail -n 1; }

start() { # graph folder, port
  local config=/tmp/valhalla-$2.json
  # No request log: it would say where people go.
  valhalla_build_config --mjolnir-tile-dir /nowhere --mjolnir-tile-extract "$1/tiles.tar" \
    --mjolnir-traffic-extract "$1/traffic.tar" --mjolnir-admin /nowhere --mjolnir-timezone /nowhere \
    --mjolnir-max-cache-size 200000000 --additional-data-elevation /nowhere --logging-type "" \
    --httpd-service-listen "tcp://*:$2" --httpd-service-drain-seconds 2 --httpd-service-loopback "ipc:///tmp/loopback-$2" --httpd-service-interrupt "ipc:///tmp/interrupt-$2" \
    --loki-service-proxy "ipc:///tmp/loki-$2" --thor-service-proxy "ipc:///tmp/thor-$2" --odin-service-proxy "ipc:///tmp/odin-$2" \
    --meili-service-proxy "ipc:///tmp/meili-$2" --loki-actions "route,trace_attributes,status" \
    > "$config" || return 1
  valhalla_service "$config" "${ROUTING_THREADS:-4}" &
  pid[$2]=$!
  for _ in {1..60}; do
    kill -0 "${pid[$2]}" 2>/dev/null || return 1
    curl -sf -m 2 "http://127.0.0.1:$2/status" > /dev/null && return 0
    sleep 1
  done
  return 1
}

while :; do
  graph=$(newest)
  if [[ -z $graph ]]; then
    [[ -n ${told:-} ]] || echo "No road data yet. Run: docker compose exec openplaces-routing-build /scripts/build.sh"
    told=1
  elif [[ $graph != "$active" ]]; then
    next=$(( port == 8002 ? 8003 : 8002 ))
    if start "$graph" "$next"; then
      printf '{"graph":"%s","port":%d}\n' "${graph##*/}" "$next" > "$root/active.json.new" && mv "$root/active.json.new" "$root/active.json"
      echo "Serving ${graph##*/}"
      if [[ -n $active ]]; then
        sleep 40 & wait $! # answers still under way
        kill "${pid[$port]}"; wait "${pid[$port]}" 2>/dev/null
        unset "pid[$port]"
      fi
      active=$graph port=$next
      find "$root/graphs" -mindepth 1 -maxdepth 1 -type d ! -path "$graph" ! -newer "$graph" -exec rm -rf {} +
    else
      echo "${graph##*/} does not start; staying with the last one" >&2
      kill "${pid[$next]}" 2>/dev/null; unset "pid[$next]"
      mv "$graph" "$graph.bad"
    fi
  fi
  if [[ -n $active ]] && ! kill -0 "${pid[$port]}" 2>/dev/null; then
    echo "The router stopped" >&2; exit 1 # Docker starts it again
  fi
  sleep 5 & wait $!
done
