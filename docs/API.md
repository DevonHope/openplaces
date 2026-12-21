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

The web portal (everything outside `/api/v1/` and `/healthz`) sits behind the
server's sign-in proxy and is not part of this API.

## Endpoints

### `GET /api/v1/me`

Checks a token.

```json
{"user": "alice", "tokenName": "Pixel 8"}
```

### `GET /api/v1/config`

What a client needs at start-up. Read it once per launch (no timers).

```json
{
  "name": "OpenPlaces",
  "mapStyleUrl": "https://tiles.openfreemap.org/styles/liberty",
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
  }
}
```

`app` is `null` when the server has no APK published. A client compares
`versionCode` with its own to offer an update. `downloadPath` is always a path on the
same server (never another host); `sha256` is 64 lowercase hex characters. `emails`
(a list) also appears on `Place` when the scraper collected any.

### `GET /api/v1/app/apk`

The latest APK (`application/vnd.android.package-archive`, with `Content-Length`). 404 if none.

### `GET /api/v1/places/search`

Full-text search over name, categories, address and description.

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

Searches the source right now (1-10 s), stores what it finds, and returns it in the
source's order. Show the stored results of `/places/search` first and replace or extend
them when this answers. Repeating a search nearby within a day is answered from the store.

Body: `{"q": "ramen", "lat": 51.5, "lon": -0.12}` (`lat`/`lon`: the map centre, required).
Answer: `{"places": [PlaceSummary, …]}`. 503 when the server has no collector or the
source can't be reached: keep the stored results.

### Regions

A region is a rectangle a user picked to be collected in full. The server works through
it in the background, sharing what is already known, and phones can then save it for
offline use.

| Request | Answer |
|---|---|
| `GET /api/v1/regions` | `{"regions": [Region, …]}`: the user's own, newest first |
| `POST /api/v1/regions` with `{"name": "Old Town", "bbox": [minLon,minLat,maxLon,maxLat], "details": true}` | 201 and the `Region`. 400 if a side is over 50 km or the name is not 1-60 characters; 409 with 10 unfinished regions; 503 without a collector |
| `GET /api/v1/regions/{id}` | `Region` |
| `DELETE /api/v1/regions/{id}` | 204. Stops collecting; places stay on the server |
| `GET /api/v1/regions/{id}/places` | every place in the rectangle as `application/x-ndjson`, one full `Place` per line (gzip if accepted). Works at any time, also before the region is done |

```json
{"id": 3, "name": "Old Town", "bbox": [-0.14, 51.49, -0.10, 51.52], "details": true,
 "status": "collecting", "searchesDone": 40, "searchesTotal": 230,
 "detailsDone": 0, "detailsTotal": 0, "placeCount": 812,
 "createdAt": "2026-12-21T17:30:00Z", "finishedAt": null}
```

A side is measured through the middle of the rectangle, as great-circle distance.
`details: true` also opens every place for its reviews, which is much slower. `status` is
`queued`, `collecting`, `details` or `done`. Totals can grow while collecting, because busy
areas are searched more closely.

### `GET /api/v1/events`

Server-Sent Events. Keep it open only while a screen needs it; reconnect with a backoff.

- `event: region`, data `Region`: progress of one of the user's regions.
- `event: places`, data `{"bbox": [minLon,minLat,maxLon,maxLat]}`: new places were stored
  there; reload if it overlaps the visible map.
- Comment lines (`:`) are keepalives, every 25 s.

### `GET /api/v1/places/in-bbox`

Places inside the visible map area, for markers. Call it when the camera stops
moving (debounced), not on a timer.

| Param | Required | Notes |
|---|---|---|
| `bbox` | yes | `minLon,minLat,maxLon,maxLat`, at most 2° × 2° |
| `category` | no | category name (case-insensitive; matches any of a place's categories) |
| `limit` | no | 1–1000, default 500 |

Ordered by review count, highest first, so a truncated answer still shows the
best-known places.

```json
{"places": [PlaceSummary, …], "truncated": false}
```

### `GET /api/v1/places/{id}`

One place in full (`Place`). `id` is the integer from a `PlaceSummary`.

### `GET /api/v1/categories`

Most common categories, for quick-filter chips.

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
  "thumbnail": "https://…"
}
```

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
  "updatedAt": "2026-12-21T17:30:00Z"
}
```

- `hours` is ordered Monday → Sunday and lists only the days the source gave.
  Hour strings are shown as given (they may contain narrow no-break spaces).
- `status` is a free-text line from the source (often a short tagline, sometimes
  "Open · Closes 9 p.m." at scrape time); do not treat it as live open/closed state.
- `reviewsPerRating`, `completeAddress`, `owner`, `links.menu` may be `null`.
- Image URLs point at the original host; clients load them directly.
