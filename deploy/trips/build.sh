#!/bin/sh
# Prepares the trip planner's data from the timetables, roads and choices that
# "openplaces transit" put into the data folder. Run it with
#   docker compose exec openplaces-trips-build /scripts/build.sh
# It works beside the running planner, which switches over by itself when a new set is
# ready, and does nothing when neither timetables nor roads have changed. It needs no network.
#   -f  build even so
set -eu

root=/trips
work=$root/build # emptied at every start

say() { echo "$(date -u +%H:%M:%S) $*"; }
fail() { echo "error: $*" >&2; exit 1; }
newest() { find "$root/sets" -mindepth 1 -maxdepth 1 -type d ! -name '*.bad' | sort | tail -n 1; }

[ -w $root ] || fail "the trips folder is not writable for user $(id -u)"
exec 9> $root/build.lock
flock -n 9 || fail "another build is running"
rm -rf $work
mkdir -p $root/sets $work/set
trap 'rm -rf $work' EXIT

[ -s $root/input/config.yml ] || fail "no timetables to plan with. Run first: docker compose exec openplaces openplaces transit refresh"
[ -s $root/roads.osm.pbf ] || fail "no roads. Set TRIPS_EXTRACT in .env, then: docker compose up -d && docker compose exec openplaces openplaces transit refresh"
cp $root/input/* $work/

{ echo "layout 1, $(sha256sum /motis | cut -c1-16)"; cat $work/config.yml; for f in $work/*.lua; do [ ! -f "$f" ] || cat "$f"; done; } > $work/set/source
old=$(newest)
# A set knows only the days ahead of its making, so it doesn't get older than a month.
if [ "${1:-}" != -f ] && [ -n "$old" ] && cmp -s "$old/source" $work/set/source && [ -z "$(find "$old/source" -mtime +30)" ]; then
  say "nothing has changed since the last build"
  exit 0
fi

ln $root/roads.osm.pbf $work/roads.osm.pbf # a new download replaces the name, not this file
need=$(( $(stat -c %s $root/roads.osm.pbf) * 3 + 3221225472 ))
free=$(( $(df -Pk $root | tail -n 1 | awk '{print $4}') * 1024 ))
[ $free -gt $need ] || fail "not enough disk space: $((need >> 30)) GB needed"

say "timetables, streets, and the ways between stops"
cd $work
# The log is only of interest when it fails, and very long.
if ! nice -n 19 /motis import -c config.yml -d set/data > log 2>&1; then
  tr '\r' '\n' < log | grep -E 'rror|FAIL|xception' | tail -n 15 >&2
  fail "the import failed; the planner stays with what it has"
fi
[ -s set/data/tt.bin ] || fail "the import made no timetable"
rm -rf set/data/logs
sync -f set/data/tt.bin # only this disk: a bare sync waits for every disk of the host
name=$(date -u +%Y%m%dT%H%M%S)
size=$(du -sm set | cut -f1)
mv set $root/sets/$name
say "done: $size MB. The planner switches to it within a minute, if it is running."
