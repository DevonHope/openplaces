# OpenPlaces: map data for services on this machine (guide for agents)

You are reading the guide of a local, read-only HTTP API. Use it whenever a program here needs places, businesses,
parks, addresses, cities, transit or routes. It is private to this machine: don't look for a public version, and don't
scrape maps yourself.

- Base address, as you reached it: `{{BASE}}`
- This guide: `GET {{BASE}}/guide` (no key). Machine-readable: `GET {{BASE}}/openapi.json` (no key).
- Everything else needs a key: header `X-Api-Key: ops_…` or `Authorization: Bearer ops_…`.
- Answers are JSON, times are UTC, `distanceKm` is km, other distances are metres. Errors: `{"error": "in words"}`.

## 1. Get a key for your service

One key per service, named after it. Don't reuse another service's key.

```bash
docker exec openplaces openplaces service-key "my-service"    # prints the key once: ops_…
```

(Or ask the owner to make one on the website: *Admin → Other services on this machine*. A name that is taken gives an
error: the service has a key already, so look in its own settings first.) A lost key can't be shown again: the owner
removes it on that page, which works at once, and you make a new one.

Keep the key in the service's `.env` or secret store as `OPENPLACES_KEY`, never in code, git, logs or a message.

## 2. Reach it

| Your code runs | Base address |
|---|---|
| directly on this machine | `http://127.0.0.1:6221/v1` (port: `SERVICE_PORT` of OpenPlaces) |
| in a container | join the network `openplaces_default` as external and use `http://openplaces:8082/v1` |
| in a container that can't join | `http://<gateway of Docker's bridge>:6221/v1`, if the owner bound it there |

From another machine it can't be reached; that is on purpose. Don't publish or proxy it.

First check, before writing code:

```bash
curl -s -H "X-Api-Key: $OPENPLACES_KEY" {{BASE}}/stats
```

## 3. Pick the endpoint

| You need | Call |
|---|---|
| what somebody typed ("coffee", "tims", "park near the lake") | `GET /places/search?q=&lat=&lon=&limit=` |
| **all** places of a kind in a town | `GET /places?in=Springfield&category=parks` |
| what is around a point | `GET /places?near=51.5,-0.12&radius_km=0.5&category=pharmacies` |
| all in a box | `GET /places?bbox=west,south,east,north` |
| one place with hours, phone, website, reviews | `GET /places/{id}` |
| the names of the kinds | `GET /categories` |
| a city, town or region: position, size, box | `GET /areas?q=spring` |
| address → point | `GET /geocode?q=88+harbour+st+springfield` (URL-encode spaces) |
| point → address | `GET /reverse?lat=51.5&lon=-0.12` |
| a route | `POST /directions` |
| transit lines, stops, departures | `GET /transit`, `/transit/search`, `/transit/stop`, `/transit/route` |
| road closures, bike lanes, Meshtastic nodes | `GET /closures?bbox=`, `/bike-lanes`, `/meshtastic/nodes?bbox=` |
| what has been collected so far | `GET /regions` |
| a full copy that stays up to date | `GET /sync` |

`/places/search` ranks and returns the best matches, at most 100. `/places` leaves nothing out and has pages. Use the
first for people, the second for programs.

**Mind the order:** `near` is `lat,lon`; `bbox` is `west,south,east,north`, so longitude first. Swapped numbers are often
still a valid point somewhere else, and you get an empty list. `radius_km` is 1 unless given, at most 50. `/places` also
takes `min_rating=4` and `since=2026-12-01T00:00:00Z` (changed since). A parameter that doesn't exist gives 400.

## 4. Know what you get

**A place** in `/places` and `/places/{id}`:

```json
{"id": 17, "name": "Cafe Example", "category": "Cafe", "categories": ["Cafe", "Bakery"], "lat": 51.5, "lon": -0.12,
 "address": "1 High St, Springfield", "rating": 4.5, "reviewCount": 120, "priceRange": "$$", "prominence": 120,
 "thumbnail": null, "phone": "+44 20 7946 0000",
 "website": "https://cafe.example.org", "hours": [{"day": "Monday", "hours": ["9 am–5 pm"]}], "timezone": "Europe/London",
 "description": null, "status": "Closed · Opens 9 am", "completeAddress": {"street": "1 High St", "city": "Springfield"},
 "links": {"source": "https://…"}, "sources": ["google", "osm"], "osmPlaceId": null, "updatedAt": "2026-12-21T17:30:00Z"}
```

`/places/search` returns the short form: `id` to `priceRange`, `thumbnail`, `prominence`, `sources`, `osmPlaceId`.
Take the `id` to `/places/{id}` for the rest.

- **Nearly everything can be `null`**, also `rating`, `address`, `category`, `phone`, `hours`. Handle that.
- `status` was true when the place was collected (`updatedAt`), not now. For "open now", use `hours` with `timezone`.
- `hours` are those of **the week the place was collected**, so a holiday in that week shows up as that weekday's hours. Texts
  are `Closed`, `Open 24 hours`, or spans such as `9 am–5 pm`, `6–10 pm`, `11 am–2 am` (after midnight), several a day
  if there is a break. They contain an en dash and narrow no-break spaces (U+202F): normalize them before you parse.
- `reviews`, `images` and `description` are there only for places that were opened in detail; `null` doesn't mean there are none.
- `prominence` says how well known a place is; sort by it to show the important ones first.
- An `id` stays the same. A place known only from OpenStreetMap can later become a listed one with another id, which
  then names the old one in `osmPlaceId`; `/places/{old id}` still finds it. Store `id` together with name and position.

**Pages** of `/places`: up to `limit` (1-1000, default 100) places, and `after`. Ask again with `&after=<that>` until it
is `null`. `near` has no pages: the nearest `limit` come, with `distanceKm`.

**`category`** takes an everyday kind (`parks`, `restaurants`, `coffee`, `gas stations`, …; see `/categories`) or an
exact category of a place (`Thai restaurant`). It matches **any** of a place's categories: a nursery or a lawn care
company that also calls itself a garden comes with `parks`. If only the real ones count, filter the answer by the main
one yourself: `"park" in (p["category"] or "").lower()`. A kind that no place has gives 404.

**`in`** uses the best match for a name, **also when it is only similar**: a misspelled town can become another one far
away. It is returned as `area`: check `area.name` and `area.in` before you use the places, and write "Springfield,
Exampleshire" when there are several. An area is a **box**: places just outside the border can be among
them. Compare `completeAddress.city` if that matters.

**An empty answer isn't proof of absence.** The data is still being collected, one region after the other. Look at
`/regions`: `status` is `queued`, `collecting`, `details` (opening places for reviews) or `done`, and only `done` is
complete. `searchesDone` of `searchesTotal` is the progress; the total grows on the way, because dense squares are
searched more closely, so don't promise a time. `placeCount` is what is known in its box, also from before. `wide` ones
are the towns of a whole province.

## 5. Examples

```python
import json, os, urllib.error, urllib.parse, urllib.request

BASE = os.environ.get("OPENPLACES_URL", "{{BASE}}")
KEY = os.environ["OPENPLACES_KEY"]

def get(path, **query):
    url = BASE + path + ("?" + urllib.parse.urlencode(query) if query else "")
    try:
        with urllib.request.urlopen(urllib.request.Request(url, headers={"X-Api-Key": KEY}), timeout=30) as r:
            return json.load(r)
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"OpenPlaces {e.code}: {json.load(e).get('error')}") from None

def every(**query):                                  # all pages
    after = 0
    while after is not None:
        page = get("/places", limit=1000, after=after, **query)
        yield from page["places"]
        after = page["after"]

def in_town(town, region, **query):                 # all places, or an error if another town was found
    area = get("/places", limit=1, **{"in": town})["area"]
    if area["name"] != town or region not in area["in"]:
        raise RuntimeError(f"{town} was understood as {area['name']}, {area['in']}")
    return list(every(**{"in": town}, **query))

parks = in_town("Springfield", "Exampleshire", category="parks")
nearest = get("/places", near="51.5,-0.12", radius_km=2, category="pharmacies", limit=5)["places"]
best = get("/places/search", q="somewhere to eat", lat=51.5, lon=-0.12)["places"]
home = get("/geocode", q="88 harbour st springfield")["results"]     # [] when nothing fits; check "match"
```

```js
const BASE = process.env.OPENPLACES_URL ?? "{{BASE}}";
const get = async (path, query = {}) => {
  const r = await fetch(`${BASE}${path}?${new URLSearchParams(query)}`, { headers: { "X-Api-Key": process.env.OPENPLACES_KEY } });
  const body = await r.json();
  if (!r.ok) throw new Error(`OpenPlaces ${r.status}: ${body.error}`);
  return body;
};
const { places } = await get("/places", { near: "51.5,-0.12", radius_km: 1, category: "coffee" });
```

```yaml
# compose.yaml of your service
services:
  my-service:
    environment:
      OPENPLACES_URL: http://openplaces:8082/v1
      OPENPLACES_KEY: ${OPENPLACES_KEY}
    networks: [default, openplaces]
networks:
  openplaces: {name: openplaces_default, external: true}
```

## 6. Routes, transit and copies

**A route:** `mode` is `car`, `bike`, `walk` or `transit`; `points` are 2-10 stops, each with `lat` and `lon` or a `placeId`. In the answer,
`routes[0].distance` is in metres and `duration` in seconds.

```bash
curl -s -H "X-Api-Key: $OPENPLACES_KEY" -H 'Content-Type: application/json' {{BASE}}/directions \
  -d '{"mode": "walk", "points": [{"lat": 51.500, "lon": -0.120}, {"lat": 51.510, "lon": -0.100}]}'
```

Also: `avoid` (`tolls`, `highways`, `ferries`), `alternatives` (0-2 more routes, default 2, only between two points),
`language`, `units` (for texts). Each route has `legs` with `steps` and `line`, an encoded polyline. `transit` takes exactly two
points and other fields: `"time": "2026-12-31T08:30"` (the clock at the start; without it: now) and `"arriveBy": true` to be there by then.

**Transit:** find a line with `GET /transit/search?q=26&lat=51.5&lon=-0.12`; it gives `feed` and `id`. Then
`GET /transit/route?feed=<feed>&route=<id>` has `directions[].stops[]`, and `GET /transit/stop?feed=<feed>&stop=<id>` the next
`departures[]` of a stop: `route`, `headsign`, `planned`, `expected` (`null` without live data), `delay` in seconds,
`status` (`scheduled`, `live`, `cancelled`, `skipped`, `added`). Times carry the stop's own offset. Ids can change with a
new timetable: look them up again on a 404 instead of keeping them forever.

**A copy:** `GET /sync?limit=10000` answers lines of JSON (`application/x-ndjson`), a short form of each place:

```json
{"id": 17, "n": "Cafe Example", "c": "Cafe", "k": ["Bakery"], "y": 51.5, "x": -0.12, "a": "1 High St", "r": 4.5, "v": 120, "w": 120, "t": "+44 20 7946 0000", "u": "https://cafe.example.org", "h": [[1, "9 am–5 pm"]]}
{"id": 18, "gone": true}
{"after": "4211", "more": true}
```

`n` name, `c` main category, `k` further ones, `y` lat, `x` lon, `a` address, `r` rating, `v` reviews, `p` price, `w` prominence,
`t` phone, `u` website, `h` hours (1 = Monday), `o` the OpenStreetMap-only id it replaces; unknown ones are left out. Store
the last line's `after` in the same transaction as the places, and ask again with `&after=<that>` while `more` is true,
later whenever you want the news. No last line: the answer broke off, ask again. 410: start over with an empty copy.

## 7. Rules

1. **Read only.** There is nothing to write here. Don't open or change OpenPlaces' database, containers or settings
   from another project; if data is missing, tell the owner that a region can be added on the website
   (*Settings → Regions*).
2. **Ask for what you need.** Up to 50 requests a second for each key. On 429 wait for `Retry-After` seconds. Cache
   answers; places change over weeks, not seconds.
3. **No timers that fetch everything again.** For a copy, use `/sync` and keep its `after`: the next call brings only
   what changed (section 6).
4. **Expect it to be away** for a minute when it is updated: a short timeout, and go on without it.
5. **Keep it private.** Don't publish the data or put it on a site without a sign-in. Reviews name their authors: leave
   them out unless they are the point. Show the `attribution` from `/stats` where people see a map or a list.

## 8. When something goes wrong

| Answer | Meaning |
|---|---|
| connection refused | wrong address for where your code runs (section 2), or OpenPlaces is being updated |
| 401 | no key, a removed key, or a phone's token (`op_…`) instead of a service key (`ops_…`) |
| 400 | a parameter is wrong; `error` says which |
| 404 | no such place, area, kind or endpoint; `error` says which |
| 429 | too fast; wait for `Retry-After` |
| 503 | something behind it is away (place names, the router); try again later |
