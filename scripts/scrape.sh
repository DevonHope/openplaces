#!/usr/bin/env bash
# Scrape places with google-maps-scraper and import them into OpenPlaces.
#
#   scripts/scrape.sh QUERIES.txt --geo LAT,LON [--detailed] [--depth N] [--radius M] [--zoom Z]
#
# QUERIES.txt has one search per line ("cafes", "pharmacies", ...). Each search
# runs around --geo. By default it uses the scraper's fast mode (HTTP only, about
# 20 places per depth step, no reviews). --detailed opens each listing in a
# headless browser for reviews, owner and more: much slower and heavier.
#
# Output is saved as $DATA_PATH/scrapes/<queries>-<time>.json, then every new
# file there is imported (re-imports merge; nothing is lost from earlier runs).
# Set SCRAPER_NETWORK_MODE in .env to send the traffic through a VPN container.
set -euo pipefail
cd "$(dirname "$0")/.."

usage() { sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 1; }
[[ $# -ge 1 && -f "$1" ]] || usage
queries=$(realpath "$1"); shift
geo="" detailed=0 depth=3 radius=3000 zoom=15
while [[ $# -gt 0 ]]; do
  case "$1" in
    --geo) geo=$2; shift 2 ;;
    --detailed) detailed=1; shift ;;
    --depth) depth=$2; shift 2 ;;
    --radius) radius=$2; shift 2 ;;
    --zoom) zoom=$2; shift 2 ;;
    *) usage ;;
  esac
done
[[ "$geo" =~ ^-?[0-9]+(\.[0-9]+)?,-?[0-9]+(\.[0-9]+)?$ ]] || { echo "--geo LAT,LON is required" >&2; exit 1; }
[[ "$depth$radius$zoom" =~ ^[0-9]+$ ]] || { echo "--depth, --radius and --zoom must be whole numbers" >&2; exit 1; }

data=$(grep -E '^DATA_PATH=' .env 2>/dev/null | tail -1 | cut -d= -f2-)
data=${data:-./data}
mkdir -p "$data/scrapes"
name=$(basename "$queries" .txt | tr -c 'A-Za-z0-9_-' '-')
out="$data/scrapes/${name}-$(date +%Y%m%d-%H%M%S).json"

args=(-input /queries.txt -json -geo "$geo" -zoom "$zoom" -depth "$depth" -lang en -exit-on-inactivity 3m)
if [[ $detailed == 1 ]]; then args+=(-c 2); else args+=(-fast-mode -radius "$radius" -c 2); fi

echo "Scraping $(grep -cve '^\s*$' "$queries") searches around $geo ($([[ $detailed == 1 ]] && echo detailed || echo fast) mode)..."
# Results arrive on stdout and are written by this shell, so the file is yours, not root's.
docker compose --profile scrape run --rm -T -v "$queries:/queries.txt:ro" scraper "${args[@]}" > "$out.part" 2> "$out.log"
mv "$out.part" "$out"
echo "Saved $out ($(du -h "$out" | cut -f1)); log in $out.log"

docker compose exec -T openplaces openplaces import-dir /data/scrapes
