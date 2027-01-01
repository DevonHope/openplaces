# OpenPlaces API (v1)

The Android app (and any other client) talks to an OpenPlaces server over HTTPS.
All JSON is UTF-8. Field names are camelCase. Missing data is `null` or an empty
list, never an empty-string placeholder.

## Authentication

Every `/api/v1/*` request needs a **device token**:

    Authorization: Bearer op_<43 url-safe base64 chars>

A signed-in user makes a token on the web portal ("Connect a phone"). The portal
shows it once, as text, as a QR code, and as a link the phone can open:

    openplaces://connect?server=<url-encoded base URL>&token=<token>

`server` is the base URL with no trailing slash and no `/api/v1`
(e.g. `https://maps.example.org`). Clients must only accept `https://` servers,
except `http://` on `localhost`, `127.0.0.1` and `10.0.2.2` for development.

Errors use HTTP status codes with a body `{"error": "<message>"}`:

| Status | Meaning |
|---|---|
| 400 | bad parameter |
| 401 | missing, unknown or revoked token |
| 404 | no such place / no APK published |
| 429 | rate limited (see `Retry-After`, seconds) |

[Uploads](#uploading) use a few more, listed there.

The web portal (everything outside `/api/v1/` and `/healthz`) sits behind the
server's sign-in proxy and is not part of this API.

## Endpoints

### `GET /api/v1/me`

Checks a token.

```json
{"user": "alice", "tokenName": "Pixel 8"}
```

### `GET /api/v1/config`

What a client needs. Read it at launch, and again when the app returns to the front, at most every 15 minutes (no timers).

```json
{
  "name": "OpenPlaces",
  "mapStyleUrl": "https://tiles.openfreemap.org/styles/liberty",
  "looks": [
    {"id": "standard", "name": "Standard", "styleUrl": "https://tiles.openfreemap.org/styles/liberty", "dark": false},
    {"id": "light", "name": "Light", "styleUrl": "https://tiles.openfreemap.org/styles/positron", "dark": false},
    {"id": "dark", "name": "Dark", "styleUrl": "https://tiles.openfreemap.org/styles/dark", "dark": true},
    {"id": "terrain", "name": "Terrain", "styleUrl": "https://tiles.openfreemap.org/styles/liberty", "dark": false,
     "relief": {"tiles": "https://tiles.example.org/{z}/{x}/{y}.webp", "tileSize": 512, "maxZoom": 12, "credit": "© Example Heights"}},
    {"id": "satellite", "name": "Satellite", "styleUrl": "https://tiles.openfreemap.org/styles/liberty", "dark": true,
     "imagery": [{"tiles": "https://tiles.example.org/{z}/{y}/{x}.jpg", "tileSize": 256, "maxZoom": 14, "credit": "Example Imagery"}]}
  ],
  "defaultCenter": {"lat": 51.5072, "lon": -0.1276},
  "defaultZoom": 12,
  "placeCount": 1700,
  "attribution": "© OpenStreetMap contributors",
  "app": {
    "versionName": "0.1.0",
    "versionCode": 1,
    "size": 8123456,
    "sha256": "…",
    "downloadPath": "/api/v1/app/apk"
  },
  "directions": {"modes": ["car", "bike", "walk", "transit"], "maxStops": 10},
  "closures": {"credits": ["Example Roads"]},
  "trafficColors": {"tiles": "/api/v1/traffic-colors/{z}/{x}/{y}", "tileSize": 512, "minZoom": 8, "maxZoom": 17,
                    "attribution": "Traffic © 2026 HERE", "terms": "https://legal.here.com/…"},
  "addresses": {"count": 4900000, "credits": [{"name": "City of Springfield", "credit": "© City of Springfield, open licence",
                "url": "https://data.example.org/licence", "houses": 520000}]},
  "areas": {"credit": "© OpenStreetMap contributors"},
  "sync": {"places": 214000}
}
```

`looks` are the ways to draw the base map that this server offers; `standard` is always there and first. Load the
`styleUrl`. `relief` is a source of heights in the "terrarium" encoding: shade it in below the first line layer.
`imagery` are pictures from above: lay them, later ones on top, below the first layer with names. An entry with
`bounds` (west, south, east, north) exists only there. With `dark`, names of our own need light text. Show each
`credit`. `mapStyleUrl` is the standard look for clients that don't know `looks`.

`areas` (regions can be found by name) and `sync` (a copy of all places for the phone) are missing on older servers.

`directions`, `closures` and `trafficColors` are `null` when this server doesn't have them (or can't
reach its router right now): hide what belongs to them. See [Directions](#directions).

`addresses` is `null` when the server knows no street addresses. See [Addresses](#addresses).

`app` is `null` when the server has no APK published. A client compares
`versionCode` with its own to offer an update. `downloadPath` is always a path on the
same server (never another host); `sha256` is 64 lowercase hex characters. `emails`
(a list) also appears on `Place` when the scraper collected any.

### `GET /api/v1/app/apk`

The latest APK (`application/vnd.android.package-archive`, with `Content-Length`). 404 if none.

### `GET /api/v1/places/search`

Search by name, kind, address and description. It understands everyday wishes ("somewhere to eat"), typing
mistakes, initials of well-known places, and "something near somewhere". With `lat` and `lon`, what the
source answered to the same search around there before comes first.

| Param | Required | Notes |
|---|---|---|
| `q` | yes | 1–200 chars |
| `lat`, `lon` | no | bias: closer results rank higher |
| `bbox` | no | `minLon,minLat,maxLon,maxLat`: only places inside |
| `limit` | no | 1–100, default 20 |

```json
{"places": [PlaceSummary, …]}
```

### `POST /api/v1/places/search/live`

Searches the source right now (1-10 s, or about 20 s for the name of a single place nobody has looked for before), stores what it finds, and returns it in the
source's order. Show the stored results of `/places/search` first and replace or extend
them when this answers. Repeating a search nearby within a day is answered from the store.
A search goes on when the client leaves, so asking again soon gets its answer.

Body: `{"q": "ramen", "lat": 51.5, "lon": -0.12}` (`lat`/`lon`: the map centre, required).
Answer: `{"places": [PlaceSummary, …]}`. 503 when the server has no collector or the
source can't be reached: keep the stored results.

### `GET /api/v1/areas?q=`

Cities, towns, villages and larger regions by name, to add one as a region. For type-ahead: ask after a pause of
300 ms in the typing, from 2 characters, and drop answers to older text. The server asks a place-name service
([Photon](https://photon.komoot.io), OpenStreetMap data) and keeps the answers for a day; it sends the typed text
and nothing about the user. Optional `lat` and `lon` (the map's middle) prefer what is near. Only offered when
`/config` has `areas`; its `credit` belongs below the results.

```json
{"areas": [
  {"id": "R51800", "name": "Springfield", "kind": "town", "in": "Exampleshire, England, United Kingdom",
   "lat": 51.5, "lon": -0.12, "bbox": [-0.20, 51.45, -0.05, 51.55], "km": [10.4, 11.1], "tooLarge": false}
]}
```

`kind`: `city`, `town`, `village`, `suburb`, `region` (counties, districts and the like) or `province`. `km`: width and
height. `tooLarge`: more than 150 km wide or high; show it, but say that its towns have to be added one by one.
At most 8, best first. 503 when the service can't be reached.

### Regions

A region is an area a user picked, by name, to be collected in full. The server works through it in the background,
sharing what is already known.

| Request | Answer |
|---|---|
| `GET /api/v1/regions` | `{"regions": [Region, …]}`: the user's own, newest first |
| `POST /api/v1/regions` with `{"name": "Springfield", "bbox": [minLon,minLat,maxLon,maxLat], "details": true}` | `name` and `bbox` as `/areas` gave them. 201 and the `Region`. 400 if a side is over 150 km or the name is not 1-60 characters; 409 with 10 unfinished regions; 503 without a collector |
| `GET /api/v1/regions/{id}` | `Region` |
| `DELETE /api/v1/regions/{id}` | 204. Stops collecting; places stay on the server |
| `GET /api/v1/regions/{id}/places` | for apps before 0.13, which save places by region: every place in the rectangle as `application/x-ndjson`, one full `Place` per line (gzip if accepted) |

```json
{"id": 3, "name": "Springfield", "bbox": [-0.20, 51.45, -0.05, 51.55], "details": true, "wide": false,
 "status": "collecting", "searchesDone": 40, "searchesTotal": 230,
 "detailsDone": 0, "detailsTotal": 0, "placeCount": 812,
 "createdAt": "2026-12-21T17:30:00Z", "finishedAt": null}
```

`details: true` also opens every place for its reviews, which is much slower. `status` is
`queued`, `collecting`, `details` or `done`. Totals grow while collecting: a dozen broad searches in every square
come first, and squares with more in them are then searched more closely. `wide: true` marks the towns of a whole
province or country, which the server's owner had collected (`openplaces add-towns`): its box is no area to save a map of.

### `GET /api/v1/sync?after=&limit=`

Every place the server knows, for a copy on the phone that is kept up to date. Answers `application/x-ndjson` (ask
for gzip: about 90 bytes a place). Start without `after`; `limit` is 1-20000 (default 10000) changes.

```json
{"id": 17, "n": "Cafe Example", "c": "Cafe", "k": ["Coffee shop"], "y": 51.5, "x": -0.12, "a": "1 High St", "r": 4.5, "v": 120, "p": "$$", "w": 120, "o": 1024000000001, "t": "+44 20 7946 0000", "u": "https://cafe.example.org", "h": [[1, "9 a.m.–5 p.m."]]}
{"id": 18, "gone": true}
{"after": "4211", "more": true}
```

- A place: `n` name, `c` its kind, `k` further kinds, `y` lat, `x` lon, `a` address, `r` rating, `v` number of reviews,
  `p` price, `w` how well known (`prominence`), `o` the id of the OpenStreetMap-only place it replaces (`osmPlaceId`),
  `t` phone, `u` website, `h` opening hours as `[weekday (1 = Monday), text]`. What is unknown is left out.
- `gone`: delete it.
- The last line says where to go on. Store it **together with** the places of the same answer, then ask again with
  `after` while `more` is true. An answer without a last line broke off: drop it and ask for it again.
- A place comes again whenever it changed, so later lines win. 410 when `after` is from another database: delete the
  copy and start again.
- `/config` has `sync` with the number of `places`, for a size estimate before the first time.

Reviews, photos and descriptions are not in it: `/places/{id}` has them. Fetch on a connection that isn't metered.

### `GET /api/v1/events`

Server-Sent Events. Keep it open only while a screen needs it; reconnect with a backoff. One person can have
20 streams open; one more closes the oldest. Revoking a device's token closes its streams.

- `event: region`, data `Region`: progress of one of the user's regions.
- `event: places`, data `{"bbox": [minLon,minLat,maxLon,maxLat]}`: new places were stored
  there; reload if it overlaps the visible map.
- `event: closures`, data `{"bbox": [minLon,minLat,maxLon,maxLat]}`: road closures there began, ended or
  changed. Reload the layer if it overlaps the map, and ask again for a car route that runs through it.
- `event: contributions`, data `{"placeId": 17}`: notes, photos or videos on that place changed;
  reload them if the place is open. Changes to private ones are only sent to their owner.
- `event: lists`: something on the user's own lists changed, on any of their devices; load `/lists` again.
- `event: shared-mobility`: news for a client that follows shared bikes, see below. Only sent
  when the stream was opened with `?client=<id>`.
- `event: transit`: news for a client that follows public transit, see below. Also only with `?client=<id>`.
- Comment lines (`:`) are keepalives, every 25 s.

### Shared bikes and scooters

The server finds the systems that operate in the area being viewed, reads their public GBFS
feeds once for everybody while someone looks, and tells clients when numbers in their view change.
A client that shows this layer:

1. makes up an id for itself, 8-64 characters of `A-Za-z0-9_-`, new for every start;
2. opens `GET /api/v1/events?client=<id>`;
3. sends its view when the camera stops, when the stream (re)opens, and when a `shared-mobility`
   event says `"changed": true`. Never on a timer;
4. sends `"bbox": null` when the layer is switched off. A view without an open stream lapses
   after 45 s.

#### `POST /api/v1/shared-mobility/view`

Body: `{"client": "<id>", "bbox": [minLon,minLat,maxLon,maxLat], "zoom": 14.2}`. The box is at most
2° × 2°. `zoom` counts as in MapLibre (512-pixel tiles) and decides how much is summed up.
`"bbox": null` stops and answers 204. Otherwise (gzip if accepted):

```json
{
  "loading": false,
  "systems": [{"id": "example_bikes", "name": "Example Bikes", "url": "https://example.org",
               "licence": "https://example.org/terms", "updatedAt": "2026-12-21T17:30:00Z"}],
  "stations": [{"system": "example_bikes", "id": "7001", "name": "High Street", "lat": 51.5, "lon": -0.12,
                "known": true, "vehicles": 7, "kinds": {"bike": 5, "ebike": 2}, "docks": 12,
                "renting": true, "returning": true}],
  "vehicles": [{"system": "example_scooters", "id": "a1", "kind": "scooter", "lat": 51.5, "lon": -0.12}],
  "groups": [{"lat": 51.5, "lon": -0.12, "bikes": 142, "scooters": 31, "others": 0, "stations": 12}]
}
```

- `loading`: more is being looked up; an event follows. The very first use can take half a minute.
- Below zoom 14 everything that shares a 76-pixel cell is one `Group`; from 14 docked stations come
  one by one, and from 16 single vehicles and marked parking spots too. Whatever is alone in
  its cell is sent as itself at any zoom. `bikes` includes e-bikes and cargo bikes; `others` is mostly mopeds.
- Vehicle kinds: `bike`, `ebike`, `cargo`, `scooter`, `moped`, `other`. Shared cars are left out.
- `docks`: free docks, `null` where there are none to count. `known: false`: the operator reports no
  numbers for the station. `url` and `licence` may be absent.
- Web colours: green for 3 or more, orange for 1-2, red for none, grey when not renting or unknown.

400 for a bad parameter, 503 when too many maps are open.

#### Event `shared-mobility`

`{"changed": true, "systems": {"example_bikes": "2026-12-21T17:30:30Z"}}`, at most every 10 s.
`changed`: numbers in this client's view differ, so send the view again. When it is false, the
numbers were only confirmed: use the times to update "updated x ago". `systems` can be `null`.

#### `GET /api/v1/shared-mobility/details?system=<id>&station=<id>`

Or `&vehicle=<id>`. Reads what the server holds, so it only works for something in a current view. 404
when it is gone (vehicles leave, and many operators change their ids).

```json
{
  "system": {"id": "example_bikes", "name": "Example Bikes", "updatedAt": "…", "url": "…", "licence": "…",
             "operator": "Example Ltd", "credit": "Example Ltd", "creditUrl": "https://…",
             "androidApp": "https://play.google.com/…", "iosApp": "https://apps.apple.com/…",
             "plans": [{"id": "day", "name": "Day pass", "description": "…", "price": "EUR 5 + 0.1/min after 30 min", "url": "https://…"}],
             "morePlans": 0},
  "station": {"system": "example_bikes", "id": "7001", "…": "all fields of a station above",
              "address": "…", "capacity": 20, "types": [{"name": "City bike", "kind": "bike", "count": 5}],
              "reportedAt": "2026-12-21T17:29:40Z", "rent": {"web": "https://…", "android": "https://…", "ios": "https://…"}},
  "vehicle": null
}
```

For a vehicle, `vehicle` has the fields above plus `type`, `rangeMeters`, `batteryPercent` (or `null`) and
`rent`. Text and links other than `id`, `name`, `updatedAt`, `plans`, `morePlans` and `price` are absent when
unknown; `reportedAt` is then `null`. Links are always http(s). At most 12 plans are sent, the
vehicle's own first. Show `credit` when present.

Credit while the layer shows: "Shared bikes: the operators' GBFS feeds, listed by MobilityData;
located with GeoNames (CC BY)".

### Bike lanes

#### `GET /api/v1/bike-lanes`

```json
{"areas": [{"bbox": [-0.5, 51.3, 0.3, 51.7], "importedAt": "2026-12-21T17:30:00Z"}],
 "tiles": "/api/v1/bike-lanes/tiles/{z}/{x}/{y}?v=1797885000123456789", "minZoom": 9, "maxZoom": 15,
 "attribution": "© OpenStreetMap contributors"}
```

`areas` are the areas the server's owner imported from OpenStreetMap, empty when none. `tiles` is a path on the same server.

#### `GET /api/v1/bike-lanes/tiles/{z}/{x}/{y}`

Mapbox Vector Tiles (needs the token like everything else; 204 when empty; may be cached for a week,
because the address changes with every import). One layer, `lanes`, of lines with one property, `class`:

| `class` | Meaning | Web style | From zoom |
|---|---|---|---|
| `protected` | a cycle track or a lane behind a barrier | thick blue `#1e40af` | 9 |
| `trail` | away from cars, shared with people walking | green `#15803d` | 9 |
| `painted` | a lane marked on the road | light blue dashes `#0284c7` | 11 |
| `shared` | with cars or buses: signed routes, sharrows, cycle streets | brown dots `#b45309` | 12 |
| `path` | a park path or the like that is also open to bikes | thin light green dashes `#65a30d` | 13 |

Draw them in the order `path`, `shared`, `painted`, `trail`, `protected`, the last on top. More classes may
be added: leave out what you don't know.

### Public transit

#### `GET /api/v1/transit`

```json
{"feeds": [{"id": "mdb-123", "name": "Springfield Transit", "url": "https://example.org", "licence": "https://example.org/terms",
            "bbox": [-0.5, 51.3, 0.3, 51.7], "from": "2026-12-01", "until": "2027-02-28", "over": false, "kinds": ["subway", "tram", "bus"], "realtime": true}],
 "tiles": "/api/v1/transit/tiles/{z}/{x}/{y}?v=1797885000123456789", "minZoom": 8, "maxZoom": 15}
```

`feeds` is empty when the server's owner added none. `from` and `until` are the first and last day of the timetable; `over` means it has
passed and there are no departures. `url` and `licence` may be absent. Kinds, from the most to the
least prominent: `rail`, `subway`, `ferry`, `tram`, `lift` (cable cars and funiculars), `bus`.

#### `GET /api/v1/transit/tiles/{z}/{x}/{y}`

Mapbox Vector Tiles, like those of the bike lanes: they need the token, 204 when empty, may be cached for a week. Two layers:

- `lines`, from zoom 8 (rail, subway, ferry), 11 (tram, lift) and 13 (bus). `kind`; `color` and `text`, a line colour and
  a text colour that is readable on it, as `#rrggbb`; `label`, the route numbers for a sign on the line ("7 · 12 · 40 +3"),
  absent where there is no room; `slot`, how far to the right the line lies, in halves of a line's width,
  in the direction it is drawn. In MapLibre: `line-offset` = `slot` × width ÷ 2.
- `stops`, from zoom 11 (rail, subway, ferry) and 14 (all). `feed` and `stop` for the requests below, `name`, `kind` (the most
  prominent that stops there) and `routes`, in the form of `label`.

Draw kinds in the order above, `rail` on top.

#### `POST /api/v1/transit/view`

What moves in the visible area, and the wish to hear about it. It works like the view of shared bikes:
send it when the camera stops, when the stream (re)opens and when a `transit` event says `"changed": true`, never
on a timer; `"bbox": null` stops. Body: `{"client": "<id>", "bbox": […], "zoom": 14.2, "feeds": ["mdb-123"]}`. The box may have any size.
`"estimated": true` (optional) also asks for vehicles whose place is an estimate; ask only if the app shows them as such.
`feeds` (optional, at most 10) are followed even when they are elsewhere: name the feed whose
stop, route or trip is open on the screen.

```json
{"loading": false, "feeds": [{"id": "mdb-123", "updatedAt": "2026-12-21T17:30:00Z"}],
 "vehicles": [{"feed": "mdb-123", "id": "4507", "label": "4507", "route": "12", "line": "12", "kind": "tram", "color": "#b91c1c", "textColor": "#ffffff",
               "headsign": "Harbour", "trip": "t81", "date": "20261221", "start": "17:05:00", "lat": 51.5, "lon": -0.12,
               "bearing": 90, "delay": 120, "occupancy": 2, "at": "2026-12-21T17:29:50Z"}]}
```

`loading`: the first live data is on its way; an event follows. `feeds` has those with live data here. Vehicles come from the zoom at which their kind's
lines show. `bearing` (degrees from north), `delay` (seconds, negative is early) and `occupancy` (GTFS-Realtime's `OccupancyStatus`, 0 empty to 6
not taking anybody) can be `null`; `label`, `headsign`, `trip`, `date` and `start` can be absent.
`"estimated": true`: the vehicle doesn't report its place. It is worked out from when it is due at the next stop, and can be off by a
stop. Draw it differently, and don't say "seen at".

#### Event `transit`

`{"changed": true, "feeds": {"mdb-123": "2026-12-21T17:30:20Z"}}`, at most every 10 s. Send the view again, and reload the open stop or trip if its feed is named.

#### `GET /api/v1/transit/stop?feed=<id>&stop=<id>`

A stop or station with its next departures (`limit` 1-100, default 20, up to 24 hours ahead). A platform's id leads to its station.

```json
{
  "stop": {"feed": "mdb-123", "id": "S1", "code": "1234", "name": "Central", "lat": 51.5, "lon": -0.12, "wheelchair": true, "platforms": 4},
  "timezone": "Europe/London",
  "routes": [{"feed": "mdb-123", "id": "12", "short": "12", "long": "Harbour line", "kind": "tram", "color": "#b91c1c", "textColor": "#ffffff"}],
  "departures": [{"route": {"…": "as above"}, "headsign": "Harbour", "trip": "t81", "date": "20261221", "start": "17:05:00", "platform": "2",
                  "planned": "2026-12-21T17:31:00Z", "expected": "2026-12-21T17:33:00Z", "delay": 120, "status": "live"}],
  "alerts": [{"title": "Works at the harbour", "text": "…", "url": "https://…", "until": "2026-12-24T12:00:00Z"}],
  "source": {"…": "one of the feeds of GET /transit"},
  "liveAt": "2026-12-21T17:30:00Z"
}
```

- `planned` and `expected` carry the stop's own offset, so their digits are the local time to show. `expected` and `delay` are `null` without live data.
  `delay` alone is `null` when a vehicle is expected but nobody knows which planned run it is: show the time as live, without "late" or "on time".
- `status`: `scheduled`, `live`, `cancelled`, `skipped` (doesn't stop here today) or `added` (not in the timetable; `planned` is then empty).
- `loose: true`: runs every so many minutes; the time is a guess. `number`: a train's number.
- Departures are sorted by `expected`, or else `planned`. `code`, `platform`, `number`, `short`, `long`, `text` and `url` can be absent;
  `wheelchair`, `until` and `liveAt` can be `null`.

#### `GET /api/v1/transit/search?q=&lat=&lon=&limit=`

Lines that fit a text: a number ("26", "504A"), a name ("king streetcar", "lakeshore west"), an agency
with either ("miway 26"), or a kind with few lines ("subway"). `lat` and `lon`: the map centre, to put
the lines around there first. `limit` 1-50, default 8. Every word has to fit, so "26 Example St" finds none.

```json
{"likely": true, "results": [{"feed": "x-1", "id": "26", "short": "26", "long": "Old Mill", "kind": "bus",
  "color": "#ed1c24", "textColor": "#ffffff", "agency": "Example Transit", "distance": 635, "vehicles": 5}]}
```

`likely`: probably a line is meant, so list all of them first and don't call `/places/search/live`. Otherwise
list the first two above the places. Ask from the first character typed. `distance` is in metres to the nearest stop, `null`
without a position; `vehicles` counts those on the road as far as known. Choosing one switches the transit layer on and
opens the route.

#### `GET /api/v1/transit/route?feed=<id>&route=<id>`

`route` as above, `agency`, `agencyUrl`, `url`, `vehicles` (how many are on the road, as far as is known), `alerts`, `source`, and

- `directions`: `[{"headsign": "Harbour", "variants": 2, "stops": [Stop, …]}]`, the most frequent first, each with its usual stops in
  order. `variants` counts other courses with the same headsign.
- `lines`: its courses to draw, each a list of `[lon, lat]`.

#### `GET /api/v1/transit/trip?feed=<id>&trip=<id>&date=<YYYYMMDD>&start=<H:MM:SS>`

One run with its stops. Pass `date` and `start` as a departure or vehicle gave them; both are optional.
`route`, `headsign`, `number`, `timezone`, `status` (`scheduled`, `live` or `cancelled`), `alerts`, `liveAt`, `source`, and `calls`:
`[{"stop": Stop, "platform": "2", "planned": "…", "expected": "…", "delay": 120, "skipped": false, "passed": true}]`.

All three answer 404 when the timetable doesn't have it (any more). Ids can change with a new timetable: keep them only while the screen is open.

Credit while the layer shows: "Transit: the agencies' timetables and live data, found through the Mobility Database", and each feed's `name` with its `licence`.

### `GET /api/v1/places/in-bbox`

Places inside the visible map area, for markers. Call it when the camera stops
moving (debounced), not on a timer.

| Param | Required | Notes |
|---|---|---|
| `bbox` | yes | `minLon,minLat,maxLon,maxLat`, any size within ±180/±90 |
| `category` | no | a kind from `/categories`, or a category name (case-insensitive; matches any of a place's categories) |
| `limit` | no | 1–1000, default 500 |

Ordered by who should win space on a crowded map: the best known of every kind take
turns, so parks, hotels and offices aren't pushed out by restaurants. With `category`,
simply by `prominence`.

```json
{"places": [PlaceSummary, …], "truncated": false}
```

### `GET /api/v1/places/{id}`

One place in full (`Place`). `id` is the integer from a `PlaceSummary`. Ids are up to 2^53:
use a 64-bit integer. The `id` in the answer can differ from the one asked for: when a place
known only from OpenStreetMap turns out to be a listed place, its old id leads to the listed one.
Store the new id then. 404 when a place is gone (for example, deleted in OpenStreetMap).

### `GET /api/v1/categories`

Everyday kinds of places ("Hotels", "Shopping malls"), most wanted first, for quick-filter chips. Each stands
for every category of that kind when used as `category`. Minor places (a playground, a small office)
count in `count` but not for the order.

| Param | Required | Notes |
|---|---|---|
| `limit` | no | 1–100, default 30 |

```json
{"categories": [{"name": "Restaurant", "count": 120}, …]}
```

### `GET /api/v1/meshtastic/nodes`

Meshtastic radio nodes in an area, from public data. Call it when the camera stops and only
while the user has the layer on: the server fetches the source only when somebody asks. There
is no push event for it. The first call after a quiet time can take a few seconds.

| Param | Required | Notes |
|---|---|---|
| `bbox` | yes | `minLon,minLat,maxLon,maxLat`, any size; within ±180 and ±90 |
| `limit` | no | 1–1000, default 500 |

```json
{"nodes": [{"id": "a1b2c3d4", "name": "Springfield Hill", "shortName": "SPRH", "lat": 51.511296,
            "lon": -0.131072, "kind": "router", "status": "online", "lastHeard": "2026-12-21T17:30:00Z"}],
 "truncated": false}
```

- Order: routers first, then the most recently heard. Where markers would overlap, the earlier one wins.
- `kind`: `router` (routers and repeaters) or `client`. Give them their own shapes, unlike places.
- `status`: `online` (heard in the last 2 hours), `recent` (2–4) or `stale` (4–8). Older nodes are not sent.
- Positions are rounded, so **several nodes often have exactly the same `lat`/`lon`**. Draw one
  marker for them ("SPRH +2") and let the user pick from a list.
- `name` and `shortName` are typed by strangers and may contain emoji: show them as plain text.
- 503 with an `error` message: the source can't be reached and there is no list yet. Try again on
  the next camera move, not on a timer.
- While the layer shows, credit it on the map: "Mesh nodes: MeshMap.net, Meshtastic public MQTT",
  linking to `https://meshmap.net/` and `https://meshtastic.org/`.
- Don't store nodes on the device: they must disappear when their owners stop publishing them.

### `GET /api/v1/meshtastic/nodes/{id}`

One node. `id` is the 8 hex digits from the list (Meshtastic writes it as `!a1b2c3d4`). 400 for a
malformed id, 404 when the node isn't there or wasn't heard for 8 hours, 503 as above.

```json
{"id": "a1b2c3d4", "name": "Springfield Hill", "shortName": "SPRH", "lat": 51.511296, "lon": -0.131072,
 "kind": "router", "status": "online", "lastHeard": "2026-12-21T17:30:00Z",
 "role": "ROUTER", "hardware": "RAK4631", "firmware": "2.7.0", "region": "EU_868", "modemPreset": "LONG_FAST",
 "channels": ["LongFast"], "altitude": 120, "precisionBits": 13, "precisionMeters": 2918,
 "batteryLevel": 87, "externalPower": false, "voltage": 4.05, "uptimeSeconds": 86400, "onlineLocalNodes": 12,
 "links": [{"id": "0a0b0c0d", "name": "Old Town", "lat": 51.505, "lon": -0.12, "direction": "via",
            "lastHeard": "2026-12-21T17:20:00Z"}]}
```

- `hardware`, `firmware`, `region`, `modemPreset`, `altitude` (metres), `batteryLevel` (percent),
  `voltage`, `uptimeSeconds` and `onlineLocalNodes` may be `null`; `channels` and `links` may be empty.
- `externalPower: true` means plugged in; `batteryLevel` is then `null`.
- `precisionMeters`: draw a circle with this radius around the selected node and say that the
  position is rounded on purpose. Always present.
- `links`: draw them for the selected node only. `via`: that node passed this one's packets on to
  the internet; `from`: this node passed that one's on. There may be several radio hops between
  them. At most 50 of each, newest first.

## Addresses

Only when `config.addresses` is not `null`; otherwise both answer 503.

### `GET /api/v1/geocode`

Finds house numbers, streets, crossings, postcodes, towns and neighbourhoods by text. Ask it next to
`/places/search`, not instead of it.

| Param | Required | Notes |
|---|---|---|
| `q` | yes | 1–200 chars, as typed. The last word may be unfinished; a space or comma at the end says that it is complete |
| `lat`, `lon` | no | the middle of the map: nearer results first, and `distance` is from there |
| `limit` | no | 1–20, default 5 |

It is meant for every pause in typing: wait 200 ms after a key, cancel the request before, and start at 3
characters.

```json
{"likely": true,
 "results": [{
   "match": "near", "accuracy": "between", "closest": ["86", "90"],
   "name": "1204-88 Harbour St", "detail": "Oldtown, EX AB1 2CD", "label": "1204-88 Harbour St, Oldtown, EX AB1 2CD",
   "number": "88", "unit": "1204", "street": "Harbour St", "locality": "Oldtown", "city": "Springfield",
   "region": "EX", "postcode": "AB1 2CD",
   "lat": 51.5034, "lon": -0.1276, "distance": 350, "source": "City of Springfield"
 }]}
```

- **`likely`**: the text reads like an address. Then show these results above the places, and don't send the text to
  `/places/search/live`: somebody's address is nobody else's business. Otherwise show the first one or two
  below the places. With `likely`, Enter means the first result.
- **`match`**, the best first:

  | | |
  |---|---|
  | `exact` | this very house |
  | `near` | that number is not in the lists. **Say so**: with two numbers in `closest` the position is between them, with one it is that house |
  | `crossing` | of `street` and `crossStreet` |
  | `street` | no number asked, or none like it there. Position: its middle; `bbox`: all of it |
  | `postcode` | the middle of a postcode, or of all that begin like this. Has `bbox` |
  | `area` | a town or neighbourhood |

- **`accuracy`** of the position: `building`; `block` (say that the pin shows only the block); `between` two neighbours; `center` of a
  street, postcode or area.
- `name` is the first line, `detail` the second, `label` both in one, for copying.
- `unit` is what was typed; nobody checked that it exists. `locality` is what people call the town, `city` the municipality.
- `distance` in metres, `null` without `lat` and `lon`. All other fields except `match`, `accuracy`, `name`, `detail`,
  `label`, `lat` and `lon` are absent when unknown.
- Zoom to `bbox` when there is one, else to about 17 for houses and crossings and 13 for areas.

### `GET /api/v1/reverse?lat=51.5034&lon=-0.1276`

The address of a spot: for a long press on the map, "my location", and stops of a trip that are points.

`{"result": {…}}` with a result as above, or `{"result": null}` when there is none within 3 km. `match` is `exact` when the spot
is at the house (within 40 m), else `near`, without `closest`: write "Near 88 Harbour St" and use `distance`. The position is the
house's; keep the spot's own for the pin and for directions.

### Showing addresses

- **Credit.** Show the `credit` of every entry in `config.addresses.credits`, linked to its `url`, on the page of an address, and their
  `name`s under a list of addresses.
- **Directions.** An address is a point: send its `lat` and `lon` to `/directions`, and show its `name`.
- **Sharing.** `<server>/map?at=<lat>,<lon>#17/<lat>/<lon>` opens the web map with a pin there. The app can open such links too.
- **Privacy.** Don't log searches or send them elsewhere, and keep recent ones, if at all, on the phone.

## Directions

### `POST /api/v1/directions`

```json
{"points": [{"placeId": 17}, {"lat": 51.51, "lon": -0.1}, {"lat": 51.52, "lon": -0.09}],
 "mode": "car", "avoid": ["tolls", "ferries"], "units": "km", "language": "en-GB", "alternatives": 2}
```

| Field | Required | Notes |
|---|---|---|
| `points` | yes | 2–10 stops in order, each with `placeId` or with `lat` and `lon` |
| `mode` | yes | one of `config.directions.modes`. Offer exactly those |
| `avoid` | no | any of `tolls`, `highways`, `ferries`. A strong wish; see `has` in the answer |
| `hills` | no | `avoid` or `welcome`, for bikes |
| `units` | no | `km` (default) or `mi`, for the distances inside texts |
| `language` | no | language tag for the texts; the closest one there is, else English |
| `alternatives` | no | 0–2 more routes, default 2. Only between two points; often there are fewer |

Limits as the crow flies, all stretches together: car 2500 km, bike 300 km, walk 100 km. Send the request when the
user has chosen or changed something, never on a timer. Usually it takes 0.1 s, a few seconds after a quiet
time (closures are fetched first), at most 30 s.

```json
{"mode": "car", "language": "en-GB", "credits": ["© OpenStreetMap contributors", "Example Roads"],
 "points": [{"lat": 51.5034, "lon": -0.1276, "name": "Example Café"}, {"lat": 51.51, "lon": -0.1}, …],
 "routes": [{
   "distance": 2750, "duration": 540, "traffic": "none",
   "bbox": [-0.1276, 51.5034, -0.09, 51.52],
   "has": {"tolls": false, "highways": false, "ferries": false},
   "avoidedClosures": [Closure, …], "crossedClosures": [],
   "elevation": null,
   "legs": [{
     "mode": "car", "distance": 1400, "duration": 260, "line": "_izlaB~fdA…",
     "steps": [{
       "kind": "right", "text": "Turn right onto Example Street.",
       "spoken": {"early": "Turn right onto Example Street.", "before": "Turn right onto Example Street.", "after": "Continue for 300 metres."},
       "streets": ["Example Street"], "signs": [], "distance": 300, "duration": 40,
       "at": 12, "lat": 51.5061, "lon": -0.1204, "bearing": 92,
       "lanes": [{"directions": ["straight"], "allowed": false, "recommended": false},
                 {"directions": ["straight", "right"], "allowed": true, "recommended": true}]
     }, …]
   }, …]
 }, …]}
```

- The best route comes first. Distances are metres, durations seconds, whatever `units` says.
- **`traffic`: `"none"` means the duration ignores traffic. Say so next to every car time** ("without
  traffic"). Other values may come later; show no such label for those.
- `legs`: one per stretch between two points. Take the mode from the leg, not from the request:
  a trip by public transit has walking legs, and more legs than stretches.
- `line`: an encoded polyline with **6** decimals (MapLibre and Google helpers often assume 5).
- `at`: index in the leg's `line` where the step begins; it reaches to the next step's `at`. `bearing`: direction
  after the step, degrees from north; may be absent.
- `kind`: `start`, `arrive`, `arrive-left`, `arrive-right`, `continue`, `slight-left`, `left`, `sharp-left`, `u-turn-left` (all
  four also `-right`), `ramp-straight`, `ramp-left`, `ramp-right`, `exit-left`, `exit-right`, `keep-straight`, `keep-left`, `keep-right`, `merge`, `merge-left`,
  `merge-right`, `roundabout` (with `exit`, the number of the exit), `roundabout-exit`, `ferry`, `ferry-exit`, `elevator`, `steps`, `escalator`,
  `enter-building`, `leave-building`. Treat unknown ones as `continue`.
- `spoken`, for voice guidance: `early` well before the step, `before` right before it, `after` once it is done. It, or
  parts of it, may be missing. `signs`: exit number and where the exit leads.
- `lanes`, from left to right; absent when unknown.
- `elevation`, for bike and walk: `{"interval": 60, "heights": [81.5, …], "climb": 152, "descent": 66}`, heights in metres at equal
  distances of `interval` metres along the whole route. `null` when unknown.
- `avoidedClosures`, first route only: the reason for a detour ("Avoids the closure on …"). `crossedClosures`: the
  route runs through them all the same: a start or end inside one, or a mode other than car, for which closures don't count.
  Warn about these.
- The line starts at the nearest road, up to 3 km from the point. Join the two with a dotted line.
- Show `credits` with the route.

Errors: 400 bad request; 422 no route, with an `error` to show; 429 (more than 30 at once, then 1 per
second); 503 no router right now.

**To another app.** To hand a trip to Google Maps, open
`https://www.google.com/maps/dir/?api=1&origin=51.5,-0.12&destination=51.52,-0.09&travelmode=driving` (`driving`,
`bicycling`, `walking` or `transit`; stops as `waypoints=lat,lon|lat,lon`, URL-encoded). Only when the user taps it.

#### Mode `transit`

Exactly two `points`, at most 1000 km apart. `avoid`, `hills`, `alternatives` and `language` have no effect (texts are English). More fields:

| Field | Notes |
|---|---|
| `time` | when to leave, or to arrive with `arriveBy`. RFC 3339, or without an offset (`2026-12-31T08:30`): the clock where the trip starts. Without it: now |
| `arriveBy` | `true`: be there by `time` |
| `prefer` | `changes` or `walking`: less of them |
| `wheelchair` | step-free, as far as known. Show the `notes` of the answer |
| `bikeToStop` | go to the first stop by bike and leave it there. Not together with `wheelchair` |
| `page` | `earlier` or `later` from an answer, with everything else as in that request: more trips to add before or after |

```json
{"mode": "transit", "timezone": "Europe/London", "liveAt": "2026-12-21T17:30:02Z", "best": 1, "notes": [],
 "earlier": "EARLIER|1797899580", "later": "LATER|1797901440", "credits": ["© OpenStreetMap contributors", "Timetable: Springfield Transit"],
 "points": […], "language": "en-US",
 "routes": [{
   "departs": "2026-12-21T17:32:00Z", "arrives": "2026-12-21T18:01:00Z", "duration": 1740, "distance": 8240, "changes": 0, "walking": 420,
   "bbox": […], "has": {…}, "traffic": "none", "avoidedClosures": [], "crossedClosures": [], "elevation": null,
   "legs": [
     {"mode": "walk", "distance": 280, "duration": 240, "departs": "…", "arrives": "…", "line": "…", "steps": [Step, …]},
     {"mode": "transit", "distance": 7820, "duration": 1320, "departs": "…", "arrives": "…", "line": "…", "steps": [],
      "ride": {
        "route": {"feed": "mdb-123", "id": "12", "short": "12", "long": "Harbour line", "kind": "tram", "color": "#b91c1c", "textColor": "#ffffff"},
        "agency": "Springfield Transit", "headsign": "Harbour", "trip": "t81", "date": "20261221", "start": "17:05:00", "live": true,
        "from": {"stop": Stop, "platform": "2", "planned": "2026-12-21T17:34:00Z", "expected": "2026-12-21T17:36:00Z", "delay": 120},
        "to": {…}, "between": [{…}, …], "alerts": [{"title": "…", "text": "…", "url": "…", "until": null}]}},
     {"mode": "walk", …}]
 }, …]}
```

- `routes` are in order of departure, not of merit: select `best`. There can be none for a `page`. They can include walking all the way.
- `departs`, `arrives`, `planned` and `expected` carry the offset of the place, so their digits are the local time to show. `departs` and `arrives`
  include delays. `expected` and `delay` (seconds) are `null` without live data.
- `ride` is there when the leg's mode is `transit`. `Stop`, `route` and `alerts` are those of [Public transit](#public-transit): open a
  stop with its `feed` and `id`, and the run with `trip`, `date` and `start`. `"stay": true`: no change, the vehicle goes on as this line.
- `liveAt` is `null` when only planned times were used. Say which it is, and offer to look again; there is no event for it.
- `earlier` and `later` can be `null`. `walking` is in metres. Leave out walks of a few metres between platforms.
- 422 with a sentence to show: no stop near one end, no timetable for that day (it names the one that ended), nothing around
  that time. 400 for more than two points. 503 when there is no planner right now.
- An answer takes about a second, up to 10 s after a quiet time.

### `GET /api/v1/closures`

Closed roads and road works in an area, for a map layer. Call it when the camera stops and only while the
layer is on, and again on the event `closures`.

| Param | Required | Notes |
|---|---|---|
| `bbox` | yes | `minLon,minLat,maxLon,maxLat` |
| `limit` | no | 1–2000, default 1000. Closed roads first, then works; those in force before the others |

```json
{"closures": [{
   "id": "9079bea543e751e3", "kind": "closed", "road": "Example St", "from": "First Ave", "to": "Second Ave",
   "description": "Water main replacement", "directions": "both",
   "start": "2026-12-01T05:00:00Z", "end": "2027-01-10T04:59:00Z", "hours": "Mon-Fri 07:00-17:00",
   "inForce": true, "routing": "closed", "line": [[-0.1276, 51.5072], [-0.1276, 51.5082]],
   "source": "Example Roads", "updatedAt": "2026-12-04T15:00:00Z"}],
 "truncated": false, "credits": ["Example Roads"], "updatedAt": "2026-12-21T17:30:00Z"}
```

- `kind`: `closed` or `works`. `inForce`: right now; draw the others faintly. `hours` are in the road's own time zone.
- `routing`: `closed`, car directions lead around it while in force; `avoided`, only where there is a good
  other way; `no`, only shown.
- `line` can be a single point. `end`, `updatedAt`, `from`, `to` and `description` can be `null` or absent. All texts are plain
  text by others.
- The outer `updatedAt` is `null` while an authority can't be reached.

### `GET /api/v1/traffic-colors/{z}/{x}/{y}`

Traffic as a transparent PNG for a raster layer (tile size 512, zoom 8–17), with the `Authorization` header like every
request. Each one costs the server's owner part of a monthly allowance, so: load only while the
layer is on; don't refresh on a timer; when the camera stops and the pictures are over 3 minutes old, load
them again under a new `?at=<number>`; keep them no longer than `Cache-Control` says, and never offline.
Show `attribution` on the map and link `terms`. Legend: green flowing, yellow heavy, red queuing, red dashes blocked.
Say that directions don't know this traffic. 503: this month's allowance is used up; 502: not available right now.

## Lists

Everybody keeps lists of places for themselves. Only their owner can see them: others, admins
included, get a 404. Four are there from the start, by `kind`: `home` (Homes), `work` (Work places),
`want` (Want to go) and `been` (Been there). They can be renamed but not deleted; all others are `custom`.

What is on a list is a place, or a point with an address, as most homes are.

| Request | Answer |
|---|---|
| `GET /api/v1/lists` | `{"lists": [List, …]}`: all of them with everything on them; the four first, then by name |
| `POST /api/v1/lists` with `{"name": "Summer trip", "icon": "🏖️"}` | 201 and the `List`. `name` is 1-60 characters and used once per person (409); `icon` is one emoji, ⭐ if left out. At most 100 lists (409) |
| `PATCH /api/v1/lists/{id}` with `name`, `icon` or both | 204 |
| `DELETE /api/v1/lists/{id}` | 204, with everything on it. 409 for the four that everybody has |
| `POST /api/v1/lists/{id}/items` with `{"placeId": 17}` or `{"lat": 51.5034, "lon": -0.1276, "address": "88 Harbour St, Springfield"}` | 201 and the `Item`. Both can have `name` (up to 120 characters), `note` (1000) and `date`; a point needs a `name` or an `address`. 409 when it is on that list already, or with 5000 items on all lists |
| `PATCH /api/v1/list-items/{id}` with any of `name`, `note`, `date`, `listId` | the `Item`. `listId` moves it to another list. `""` removes a date or note, and gives a place its own name back |
| `DELETE /api/v1/list-items/{id}` | 204 |

A 404 from `GET /lists` itself means that the server is older than this feature: leave it out.

```json
{
  "id": 3, "kind": "want", "name": "Want to go", "icon": "🚩", "createdAt": "2026-12-22T17:30:00Z",
  "items": [
    {"id": 9, "listId": 3, "placeId": 17, "placeName": "Example Café", "name": "Example Café", "category": "Cafe",
     "address": "1 Example St", "lat": 51.5, "lon": -0.12, "note": "Try the cake", "date": null, "addedAt": "2026-12-22T17:30:00Z"}
  ]
}
```

- Items come newest first. `name` is what to show: the owner's name for it, else the place's.
- `placeName` is `null` for a point. `placeId` is `null` for a point, and while the server has no record of the place:
  show both from what the item says.
- `date` is a day such as `"2026-12-20"`, or `null`: when somebody went, or wants to go.
- Whether a place is on a list, what to mark on the map and what fits a search text, clients work out from this one
  answer. Load it at the start and after `event: lists`.
- A home address is private: don't log it, and keep any copy in the app's own storage only.

## Notes, photos and videos

People add these to places. Each is for `"everyone"` on the server (the default) or for `"me"`,
its author, only: others, admins included, get a 404 for it. They are not part of `Place` or of
a region's download; fetch them per place.

| Request | Answer |
|---|---|
| `GET /api/v1/places/{id}/contributions` | `Contributions` the user may see, newest first |
| `GET /api/v1/contributions` | `Contributions`: all of the user's own, on any place |
| `GET /api/v1/contributions/in-bbox?bbox=…` | `{"places": [{"id", "name", "lat", "lon", "notes", "media"}, …]}`: places with something to see, and how many (at most 1000, box at most 2° × 2°) |
| `POST /api/v1/places/{id}/notes` with `{"text": "…", "visibility": "everyone"}` | 201 and the `Note`. Text is 1-2000 characters, plain |
| `PATCH /api/v1/notes/{id}` with `text`, `visibility` or both | the `Note`. Own notes only. Its photos and videos follow its visibility |
| `DELETE /api/v1/notes/{id}` | 204. Its photos and videos go too |
| `GET /api/v1/media/{id}` | the photo or video, with its `Content-Type`; supports `Range` and `If-None-Match` |
| `GET /api/v1/media/{id}/thumb` | a small JPEG (up to 480 px for a photo, 960 px for a video); 404 if `hasThumb` is false |
| `PUT /api/v1/media/{id}/thumb` | sets the preview picture of the user's own video, see below. The `Media` |
| `DELETE /api/v1/media/{id}` | 204 |

Someone else's note, photo or video answers 404 to `PATCH`, `PUT` and `DELETE`. One person can
have 100 notes, and 100 photos and videos, on one place (409 beyond that).

`Contributions`:

```json
{
  "notes": [{
    "id": 5, "placeId": 17, "placeName": "Example Café", "author": "alice", "mine": true,
    "visibility": "everyone", "text": "Best table is by the window",
    "createdAt": "2026-12-21T17:30:00Z", "updatedAt": "2026-12-21T17:30:00Z",
    "media": [Media, …]
  }],
  "media": [Media, …],
  "admin": false
}
```

The outer `media` are those on no note. `admin` is always false for a device token: admins
delete other people's items on the web map. `Media`:

```json
{
  "id": "0f8c2f0e5b7d4a3c9e1d6b2a48c7f013", "placeId": 17, "placeName": "Example Café",
  "author": "alice", "mine": true, "visibility": "everyone", "noteId": 5,
  "type": "image/jpeg", "width": 1920, "height": 2560, "hasThumb": true, "size": 148876,
  "createdAt": "2026-12-21T17:30:00Z"
}
```

`type` is `image/jpeg`, `video/mp4`, `video/quicktime` or `video/webm`. `noteId` is null without a
note, `width` and `height` are null for videos, and `placeId` is null while the server has no
record of the place (only in the user's own list). Load files with the token in the
`Authorization` header, as for every request; never put it in a URL.

### Uploading

A file goes up in pieces, one after the other. A piece is stored whole or not at all, so a lost
connection costs one piece, and an upload can go on after hours, or after the app was closed.

1. `POST /api/v1/places/{id}/uploads` with `{"size": 48211034, "visibility": "everyone", "noteId": null}`.
   `size` is the exact number of bytes. With `noteId` (one of the user's notes on this place) the
   file belongs to that note and takes its visibility. Answer: 201 and

   ```json
   {"id": "0f8c…", "placeId": 17, "noteId": null, "visibility": "everyone",
    "size": 48211034, "offset": 0, "chunkSize": 1048576}
   ```

   Keep `id` on the phone until step 3 is done.
2. `PUT /api/v1/uploads/{id}?offset=0` with the raw bytes from `offset` on as the body: at most
   `chunkSize`, any `Content-Type`, no form or multipart. The answer is the same object with the
   new `offset`; send the next piece from there until `offset` equals `size`. Pieces may be
   smaller: on a poor link 256 KiB loses less when it breaks. The server waits up to 10 minutes for one.
3. `POST /api/v1/uploads/{id}/finish`, no body. The server checks and cleans the file and answers
   201 with the `Media`, which has the upload's `id`. Allow a minute. Asking again is safe: it
   answers 200 with the same `Media`.

When something goes wrong:

| Status | What to do |
|---|---|
| no answer, 502, 504 | wait (1 s, doubling up to a minute), ask `GET /api/v1/uploads/{id}` for the `offset`, go on from there. After `finish`: call `finish` again |
| 409 on `PUT` or `finish` | the body has the right `offset`; go on from there |
| 409 on step 1 | 20 unfinished uploads, or the limit for this place; `error` says which |
| 429, 503 | wait `Retry-After` seconds and repeat |
| 404 | the upload was finished (see `finish`), cancelled, or got no data for 24 hours: start again |
| 413 | the file is over the server's limit (step 1), or the piece is over `chunkSize` |
| 415 on `finish` | the file can't be used, and is deleted; show `error` |
| 507 | the person's or the server's storage is full; show `error` |

`DELETE /api/v1/uploads/{id}` (204) cancels one.

**What is accepted:** JPEG, PNG and WebP up to 60 MB and 25 megapixels (ordinary, not progressive,
JPEGs up to 110), and MP4, MOV and WebM. The server looks at the content; names and types don't
count. HEIC photos must be turned into JPEG on the phone. Videos need H.264, HEVC, VP8, VP9 or
AV1 pictures, and sound in AAC, Opus, ALAC, AC-3 or MP3 (WebM: Opus) if there is any; fragmented
MP4 isn't accepted.

**Save data:** the server keeps photos at 2560 px and never enlarges, so on a slow link scale
them to that and send JPEG at quality 85. Videos are kept as they come, so offer to make them
smaller first (H.264, 720p). Upload in a job that survives the app being closed.

**Metadata:** the server stores photos anew from their pixels, and rewrites videos without
location, dates, device names and extra tracks. Removing the location on the phone as well means it is never sent.

**Preview of a video:** the server can't decode video. After `finish`, take a frame on the phone
and send it with `PUT /api/v1/media/{id}/thumb` (raw JPEG, PNG or WebP, at most 1 MiB; 960 px is enough). Until then
`hasThumb` is false.

## Objects

### PlaceSummary

```json
{
  "id": 17,
  "name": "Example Café",
  "category": "Cafe",
  "lat": 51.5034,
  "lon": -0.1276,
  "address": "12 Example Street, Springfield AB1 2CD",
  "rating": 4.6,
  "reviewCount": 1505,
  "priceRange": null,
  "thumbnail": "https://…",
  "prominence": 1505,
  "sources": ["google", "osm"],
  "osmPlaceId": 1000000000492
}
```

`prominence` says how well known a place is, on the scale of review counts. It is
`reviewCount`, or more for places OpenStreetMap knows to be large or important: a big park,
lake or town hall ranks with places that have thousands of reviews. Rank markers by it,
offline too; by `reviewCount`, parks and town halls would come last.

`sources` says who knows the place: `["google"]`, `["google", "osm"]` (confirmed by
OpenStreetMap) or `["osm"]` (only there: no rating, reviews or photos). `osmPlaceId` is
`null` unless both know it; it is the id under which the place was listed while only
OpenStreetMap had it. A client that holds a place with that id should replace it.

`category`, `address`, `rating`, `priceRange` and `thumbnail` may be `null`; `reviewCount` is 0 when unknown.

### Place

Everything in PlaceSummary, plus:

```json
{
  "categories": ["Cafe", "Coffee shop"],
  "phone": "+44 20 7946 0000",
  "website": "https://example.com/",
  "plusCode": "GV2X+CR Springfield",
  "timezone": "Europe/London",
  "status": "Simple coffee shop with a garden deck",
  "description": "…",
  "hours": [{"day": "Monday", "hours": ["10:30 a.m.–5 p.m."]}],
  "completeAddress": {"street": "…", "city": "Springfield", "postalCode": "AB1 2CD",
                      "state": "Exampleshire", "country": "GB", "borough": "Old Town"},
  "about": [{"id": "accessibility", "name": "Accessibility",
             "options": [{"name": "Wheelchair accessible seating", "enabled": false}]}],
  "reviewsPerRating": {"1": 22, "2": 24, "3": 67, "4": 328, "5": 1064},
  "reviews": [{"author": "…", "authorPhoto": "https://…", "authorUrl": "https://…",
               "rating": 5, "when": "5 months ago", "publishedAt": "2026-07-09T01:28:47Z",
               "text": "…", "images": ["https://…"]}],
  "images": [{"title": "…", "url": "https://…"}],
  "links": {
    "source": "https://www.google.com/maps/place/…",
    "menu": "https://…",
    "reservations": [{"source": "example.com", "url": "https://…"}],
    "orderOnline": [{"source": "example.com", "url": "https://…"}]
  },
  "owner": {"name": "…", "url": "https://…"},
  "updatedAt": "2026-12-21T17:30:00Z",
  "osm": {
    "id": "way/123",
    "url": "https://www.openstreetmap.org/way/123",
    "name": "Example Café",
    "otherNames": ["Café Exemple"],
    "updatedAt": "2025-03-02T10:00:00Z",
    "checkedAt": "2025-03-01",
    "distance": 12,
    "openingHours": "Mo-Su 10:30-17:00",
    "area": null,
    "filled": ["website", "about.accessibility"],
    "differs": [{"field": "phone", "value": "+44 20 7946 0001"}]
  }
}
```

- `osm` is `null` when OpenStreetMap does not know the place. Otherwise:
  - `filled` lists the fields of this answer that the listing lacked and OpenStreetMap
    supplied: `address`, `phone`, `website`, `description`, `emails`, `hours`, and
    `about.<group id>`. Empty when the whole place comes from OpenStreetMap.
  - `differs` lists what OpenStreetMap says differently (`name`, `address`, `phone`, `website`,
    `hours`). The place keeps the listing's value; show both. `hours` is in the
    [opening_hours](https://wiki.openstreetmap.org/wiki/Key:opening_hours) notation.
  - `updatedAt` is its last edit there, `checkedAt` (or `null`) the day somebody checked it on site.
  - `distance` in metres between the two positions, `null` for places only in OpenStreetMap.
  - `openingHours` is the original text, also when it was too special to fill `hours`.
  - `area` in m² for parks, lakes and the like, else `null`.
  - **Attribution is required** wherever `osm` data shows, offline too: "© OpenStreetMap
    contributors", linked to `https://www.openstreetmap.org/copyright`, and `url` as the source.
- For places only in OpenStreetMap, `updatedAt` is the last edit there and `links.source` is `null`.
- `hours` is ordered Monday → Sunday and lists only the days the source gave.
  Hour strings are shown as given (they may contain narrow no-break spaces).
- `status` is a free-text line from the source (often a short tagline, sometimes
  "Open · Closes 9 p.m." at scrape time); do not treat it as live open/closed state.
- `reviewsPerRating`, `completeAddress`, `owner`, `links.menu` may be `null`.
- Image URLs point at the original host; clients load them directly.
