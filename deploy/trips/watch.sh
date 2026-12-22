#!/bin/sh
# Keeps the trip planner's data fresh: runs build.sh when "openplaces transit" put new timetables
# or roads into the data folder, once a month, and when the admin page asks for it
# (build.request). Tells how it went in build.json and build.log. While there is nothing to do
# it only looks at a few small files.
set -u
root=/trips
trap 'kill $! 2>/dev/null; exit 0' TERM INT

state() { printf '{"state":"%s","at":%d}\n' "$1" "$(date +%s)" > $root/build.json.new && mv $root/build.json.new $root/build.json; }
[ -s $root/build.json ] || state never
grep -q running $root/build.json && state failed # cut short; starts again below

due() {
  [ -e $root/build.request ] && return 0
  [ -z "$(find $root/build.failed -mmin -180 2>/dev/null)" ] || return 1
  [ -z "$(find $root/input -mmin -1)" ] || return 1 # still being written
  [ ! -e $root/build.done ] || [ -n "$(find $root/build.done -mtime +30)" ] || [ -n "$(find $root/input $root/roads.osm.pbf -newer $root/build.done)" ]
}

while :; do
  if [ -s $root/input/config.yml ] && [ -s $root/roads.osm.pbf ] && due; then
    rm -f $root/build.request
    state running
    touch $root/build.started
    /scripts/build.sh > $root/build.log 2>&1 & wait $!
    if [ $? = 0 ]; then
      mv $root/build.started $root/build.done; rm -f $root/build.failed; state ok
    else
      mv $root/build.started $root/build.failed; state failed
    fi
    tail -n 1 $root/build.log
  fi
  sleep 20 & wait $!
done
