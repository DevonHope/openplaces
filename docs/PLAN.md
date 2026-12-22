# OpenPlaces plan

OpenPlaces is a free, open-source alternative to Google Maps for Android. The map is
OpenStreetMap; the **places layer** (names, hours, phone numbers, ratings, reviews) comes
from public Google Maps listings that each server owner collects for themselves with
[google-maps-scraper](https://github.com/gosom/google-maps-scraper). The repository
ships code only, never scraped data.

## Goals

1. A native Android app that feels like a maps app: fast map, search, place details,
   directions, my location.
2. A small self-hosted server that holds the places, answers the app, and doubles as a
   private download portal for the app.
3. One `docker compose up` for anyone to self-host, with sign-in through their own
   OpenID Connect provider.
4. A public repository that never leaks the owner's private details or secrets.

## Non-goals (for now)

- A public, anonymous service. Every instance is private: people sign in to the portal,
  and each phone has its own revocable key.
- Turn-by-turn navigation inside the app (phase 3 at the earliest).
- Redistributing scraped data in the repository or in release files.

## Architecture

```
            ┌───────────── this repo ─────────────┐
 Android app ──HTTPS──► reverse proxy ──► openplaces-auth ──► openplaces (Go)
 (Kotlin,            (NPM, Caddy, …)    (oauth2-proxy,       ├─ /api/v1/*  device tokens
  MapLibre)                              OIDC sign-in)        ├─ portal     signed-in users
     │                                        │              ├─ /map       web map
     │ map tiles                              └─ OIDC ──► Authelia / Authentik / …
     ▼                                                        └─ SQLite (FTS5) in ./data
 OpenFreeMap (or your own tiles)
                                     openplaces ──Unix socket──► openplaces-collector
                                     (queue, coverage)           (google-maps-scraper,
                                                                  optionally on a VPN network)
```

| Part | Choice | Why |
|---|---|---|
| Server | Go 1.27, one static binary, distroless image (~30 MB) | Same language as the scraper, tiny attack surface, no runtime deps |
| Storage | SQLite (pure-Go modernc driver) + FTS5 with Porter stemming | One file to back up; "cafes" finds "Cafe"; fast enough for millions of rows |
| Sign-in | oauth2-proxy sidecar + any OIDC provider | No auth code of our own; the app only trusts the sidecar's address |
| Phone auth | Per-device bearer tokens made in the portal (QR / deep link) | Phones can't do browser SSO cookies well; tokens are revocable one by one |
| Map | MapLibre (Android SDK + GL JS), OpenFreeMap style by default | Open source, vector tiles, no API key; any MapLibre style URL works |
| App | Kotlin, Jetpack Compose, OkHttp, kotlinx.serialization, Coil | Standard modern Android stack |
| Scraper | gosom/google-maps-scraper (MIT), pinned image, run on demand | Maintained, JSON output, fast mode (HTTP) and detailed mode (browser) |

### Collecting places

The server decides what to fetch; the collector container only runs the scraper and hands
back its output. It gets no database and no Docker access, just a socket on a shared volume.

1. **Live search:** one quick request around the map centre, answered in seconds. When it finds
   nothing, the search may fit a single place, which only a browser is led to: a second, slower try.
2. **The area on screen** (web map): collected while someone looks at it; what is left when they
   move on stays on the backlog.
3. **Regions** users picked, optionally opening every place for its reviews.
4. **The backlog:** every area somebody looked at or searched in is remembered and finished
   when nothing above is waiting.
5. **Background regions,** such as a whole city, in turns with the backlog, with long pauses.

Areas are map tiles (zoom 13, about 3.5 km). Each of ~180 searches runs per tile, and one that
comes back full is repeated on the tile's quarters, down to zoom 16. What was searched where is
kept for 30 days and shared by all of the above. Failed or empty runs back off, up to 2 hours.

Records are keyed by Google place id: collecting again **updates** and **merges**, so a quick
look refreshes ratings and hours without wiping reviews from a detailed one. The raw record is
kept, so a later version can re-normalise without fetching again.

### Live updates without polling

Nothing polls. The server pushes new places and progress over Server-Sent Events
(`/events`); maps fetch when the camera stops or such an event arrives; the app checks for an
update once per launch.

## Phases

### Phase 1: MVP (this commit)
- Server: importer, search, bbox, place details, categories, device tokens, rate limit,
  portal (download + connect a phone + token list), web map, security headers, tests.
- App: map with clustered places, search, category chips, details sheet, directions via
  the phone's navigation app, my location, settings, `openplaces://connect` deep link,
  in-app update from the server.
- Deploy: compose with oauth2-proxy sidecar, scraper profile with optional VPN network,
  Authelia client registration script.
- Repo hygiene: leak-check hooks (gitleaks + private patterns), CI, Dependabot, pinned
  actions, security policy.

### Phase 2: daily use
- Scheduled refreshes of old places; an admin page showing all regions and their progress.
- Image proxy and cache on the server, so phones don't fetch photos from Google directly
  (privacy) and photos survive link expiry.
- Favourites and lists, synced per user.
- "Open now" computed from hours and the place's time zone.
- Merge OpenStreetMap POIs (ODbL) so areas without scrapes still have places.

### Phase 3: maps-app parity
- Routing: self-hosted Valhalla (on the web map since December 2026); in-app route preview, then
  turn-by-turn.
- Self-hosted tiles (Planetiler → PMTiles) so no third-party tile host is needed.
- Transit (GTFS). Live traffic only where an open source exists ([DIRECTIONS.md](DIRECTIONS.md)).
- F-Droid listing (reproducible build, no proprietary deps).

## Risks and decisions

- **Terms of service.** Scraping Google Maps breaches Google's Terms of Service, and
  listing content (reviews, photos) is copyrighted and includes personal data (reviewer
  names and photos). This project ships no data and keeps every instance private behind
  sign-in. Each operator decides what to collect and is responsible for it. The importer
  keeps everything the scraper returns, including reviews; operators who want less can
  delete it after import (a "facts only" import switch is on the TODO list).
- **Blocking.** Google rate-limits heavy scraping. Fast mode is light (one HTTP request per
  ~20 places). `SCRAPER_NETWORK_MODE=container:<vpn>` sends scraper traffic through a VPN
  container such as gluetun.
- **Scraper changes.** The scraper image is pinned; Dependabot proposes updates; the
  importer tolerates both JSONL and the array-per-line format fast mode writes.
- **Signing key.** Losing the Android signing key means users must uninstall to update.
  It lives outside the repo (`~/.config/openplaces/keystore`); back it up.
- **Public repo.** Private details live only in git-ignored files (`.env`,
  `compose.override.yaml`, `LOCAL.md`, `.private-patterns`). Hooks and CI refuse commits
  that contain secrets, private addresses, home paths or real e-mail addresses.
