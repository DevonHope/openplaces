#!/usr/bin/env bash
# Builds the road data for directions from OpenStreetMap extracts. Run it with
#   docker compose exec openplaces-routing-build /scripts/build.sh
# It works beside the running router, which switches over by itself when a new set is
# ready, and does nothing when neither the extracts nor the settings have changed.
#   -f  build even so
set -euo pipefail

root=/routing
shared=$root/shared   # kept between builds: elevation, time zones, default speeds
work=$root/build      # emptied at every start
speeds_url=https://raw.githubusercontent.com/OpenStreetMapSpeeds/schema/c9c6872d5ec656f5d290944b44eb1a103ed539fa/default_speeds.json
threads=${BUILD_THREADS:-4}
agent="OpenPlaces/0.x"

say() { echo "$(date -u +%H:%M:%S) $*"; }
fail() { echo "error: $*" >&2; exit 1; }
curl() { command curl -sSfL --proto '=https' --retry 3 -A "$agent" "$@"; }

read -r -a extracts <<< "${ROUTING_EXTRACTS:-}"
[[ ${#extracts[@]} -gt 0 ]] || fail "set ROUTING_EXTRACTS in .env to the https address of an .osm.pbf extract"
[[ -w $root ]] || fail "the routing folder is not writable for user $(id -u)"
exec 9> "$root/build.lock"
flock -n 9 || fail "another build is running"

rm -rf "$work"
mkdir -p "$shared/elevation" "$root/graphs" "$work/tiles" "$work/tmp" "$work/graph"
trap 'rm -rf "$work"' EXIT
export TMPDIR=$work/tmp

version=$(valhalla_service --version)
{
  echo "valhalla $version, layout 1"
  for u in "${extracts[@]}"; do
    [[ $u == https://* ]] || fail "extracts must be https addresses: $u"
    seen=$(curl -I -o /dev/null -w '%{url_effective} %header{content-length} %header{last-modified}' "$u") || fail "can't reach $u"
    # An address that leads to a dated file says enough; the time differs between a site's mirrors.
    [[ $seen == "$u "* ]] || seen=$(cut -d' ' -f1,2 <<< "$seen")
    echo "$u $seen"
  done
} > "$work/graph/source"

newest() { find "$root/graphs" -mindepth 1 -maxdepth 1 -type d ! -name '*.bad' | sort | tail -n 1; }
old=$(newest)
if [[ ${1:-} != -f && -n $old ]] && cmp -s "$old/source" "$work/graph/source"; then
  say "nothing has changed since the last build"
  exit 0
fi

files=() total=0
for i in "${!extracts[@]}"; do
  f=$work/$i.osm.pbf
  say "downloading ${extracts[$i]##*/}"
  curl --max-filesize 12G -o "$f" "${extracts[$i]}"
  files+=("$f"); total=$((total + $(stat -c %s "$f")))
done
free=$(df --output=avail -B1 "$root" | tail -n 1)
(( free > total * 6 )) || fail "not enough disk space: $((total * 6 >> 30)) GB needed beside the extracts"

[[ -s $shared/timezones-$version.sqlite ]] || {
  say "time zones"
  (cd "$work/tmp" && valhalla_build_timezones > tz 2> tz.log && mv tz "$shared/timezones-$version.sqlite") || fail "time zones: $(tail -n 3 "$work/tmp/tz.log")"
}
[[ -s $shared/default_speeds.json ]] || { curl -o "$work/tmp/speeds" "$speeds_url"; mv "$work/tmp/speeds" "$shared/default_speeds.json"; }

config=$work/valhalla.json
valhalla_build_config --mjolnir-tile-dir "$work/tiles" --mjolnir-tile-extract "$work/graph/tiles.tar" \
  --mjolnir-traffic-extract "$work/graph/traffic.tar" --mjolnir-admin "$work/admins.sqlite" \
  --mjolnir-timezone "$shared/timezones-$version.sqlite" --mjolnir-default-speeds-config "$shared/default_speeds.json" \
  --mjolnir-concurrency "$threads" --additional-data-elevation "$shared/elevation" --logging-color false > "$config"

run() { # the log is only of interest when a step fails
  say "$1"; shift
  nice -n 19 "$@" > "$work/log" 2>&1 || { tail -n 25 "$work/log" >&2; fail "$1 failed"; }
}
run "borders" valhalla_build_admins --config "$config" "${files[@]}"
run "roads" valhalla_build_tiles -c "$config" -e build "${files[@]}"
run "elevation (downloads what is missing)" valhalla_build_elevation --from-tiles -c "$config" -p 4
run "connections" valhalla_build_tiles -c "$config" -s enhance "${files[@]}"
run "packing" valhalla_build_extract -c "$config" -t

size=$(stat -c %s "$work/graph/tiles.tar")
if [[ -n $old && $(cut -d' ' -f1 "$old/source") == $(cut -d' ' -f1 "$work/graph/source") ]] && (( size * 2 < $(stat -c %s "$old/tiles.tar") )); then
  fail "the new set is less than half as large as the last one, so the extract is probably damaged; nothing changed"
fi
sync -f "$work/graph/tiles.tar"
name=$(date -u +%Y%m%dT%H%M%S)
mv "$work/graph" "$root/graphs/$name"
say "done: $((size >> 20)) MB of roads. The router switches to them within seconds, if it is running."
