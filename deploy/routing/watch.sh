#!/usr/bin/env bash
# Keeps the road data fresh: runs build.sh when there is none yet, when ROUTING_EXTRACTS changed,
# once a month, and when the admin page asks for it (build.request). Tells how it went in
# build.json and build.log. While there is nothing to do it only looks at a few small files.
set -uo pipefail
root=/routing
trap 'kill $! 2>/dev/null; exit 0' TERM INT

state() { printf '{"state":"%s","at":%d}\n' "$1" "$(date +%s)" > $root/build.json.new && mv $root/build.json.new $root/build.json; }
[[ -s $root/build.json ]] || state never
grep -q running $root/build.json && state failed # cut short; starts again below

while :; do
  if [[ -z ${ROUTING_EXTRACTS:-} ]]; then
    [[ -n ${told:-} ]] || echo "Set ROUTING_EXTRACTS in .env to say where directions should work."
    told=1
  elif [[ -e $root/build.request ]] ||
    { [[ $(cat $root/build.done 2>/dev/null) != "$ROUTING_EXTRACTS" || -n $(find $root/build.done -mtime +30) ]] && # due
      [[ -z $(find $root/build.failed -mmin -360 2>/dev/null) ]]; }; then # not right after a failure
    rm -f $root/build.request
    state running
    /scripts/build.sh > $root/build.log 2>&1 & wait $!
    if [[ $? == 0 ]]; then
      printf '%s\n' "$ROUTING_EXTRACTS" > $root/build.done; rm -f $root/build.failed; state ok
    else
      touch $root/build.failed; state failed
    fi
    tail -n 1 $root/build.log
  fi
  sleep 20 & wait $!
done
