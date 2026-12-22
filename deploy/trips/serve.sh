#!/bin/sh
# Runs the trip planner (MOTIS) on the newest set in /trips/sets, and moves to a newer one without
# a gap: it starts a second planner on the other port, waits until that one answers and has its
# first live data, names it in active.json, where OpenPlaces looks, and only then stops the first.
set -u

root=/trips
active="" port=8092 pid="" # the first planner takes the other port, 8091
next=""
trap 'kill $pid $next 2>/dev/null; wait; exit 0' TERM INT

newest() { find "$root/sets" -mindepth 1 -maxdepth 1 -type d ! -name '*.bad' 2>/dev/null | sort | tail -n 1; }

start() { # set, port, instance
  sed -i "s/^  port: .*/  port: $2/; s#/live/[^/]*/#/live/$3/#" "$1/data/config.yml" || return 1
  # Errors only: a log of requests would say where people go.
  /motis server -d "$1/data" --log-level error &
  next=$!
  n=0
  while [ $n -lt 90 ]; do
    kill -0 $next 2>/dev/null || return 1
    wget -q -T 2 -O /dev/null "http://127.0.0.1:$2/api/v1/health" 2>/dev/null && return 0
    n=$((n + 1)); sleep 1
  done
  return 1
}

while :; do
  set=$(newest)
  if [ -z "$set" ]; then
    [ -n "${told:-}" ] || echo "No timetables prepared yet. Run: docker compose exec openplaces-trips-build /scripts/build.sh"
    told=1
  elif [ "$set" != "$active" ]; then
    other=$(( port == 8091 ? 8092 : 8091 )) instance=$(date -u +%Y%m%dT%H%M%S)
    if start "$set" $other "$instance"; then
      printf '{"set":"%s","port":%d,"instance":"%s"}\n' "${set##*/}" $other "$instance" > $root/active.json.new && mv $root/active.json.new $root/active.json
      echo "Serving ${set##*/}"
      if [ -n "$pid" ]; then
        sleep 40 & wait $! # answers still under way
        kill $pid; wait $pid 2>/dev/null
      fi
      pid=$next next="" port=$other active=$set
      find "$root/sets" -mindepth 1 -maxdepth 1 -type d ! -path "$set" ! -newer "$set" -exec rm -rf {} +
    else
      echo "${set##*/} does not start; staying with the last one" >&2
      kill $next 2>/dev/null; next=""
      mv "$set" "$set.bad"
    fi
  fi
  if [ -n "$pid" ] && ! kill -0 $pid 2>/dev/null; then
    echo "The planner stopped" >&2; exit 1 # Docker starts it again
  fi
  sleep 5 & wait $!
done
