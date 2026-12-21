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
                                     scripts/scrape.sh ──► google-maps-scraper (on demand,
                                                           optionally via a VPN container)
                                                       └─► openplaces import-dir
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

### Data flow

1. `scripts/scrape.sh queries.txt --geo LAT,LON` runs the scraper container (fast mode by
   default; `--detailed` for reviews and owner info). Output goes to `data/scrapes/*.json`.
2. `openplaces import-dir` imports new or changed files. Records are keyed by Google place
   id, so re-scrapes **update** places and **merge**: a fast re-scrape refreshes ratings and
   hours without wiping reviews from an earlier detailed scrape. The raw record is kept, so a
   future version can re-normalise without scraping again.
3. The app asks `/api/v1/places/in-bbox` when the map stops moving and
   `/api/v1/places/search` for text search. See [API.md](API.md).

### Live updates without polling

Nothing polls. The map fetches places when the camera stops moving; the app checks for an
update once per launch. If data later needs to reach open screens live (e.g. "a new scrape
just landed"), add Server-Sent Events on the server rather than timers in clients.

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
- Coverage tooling: grid scraping of a whole city (`-grid-bbox`), scheduled refreshes of old
  places, an admin page to start scrapes and imports from the portal.
- Image proxy and cache on the server, so phones don't fetch photos from Google directly
  (privacy) and photos survive link expiry.
- Offline: download a region (places as a SQLite pack + PMTiles map) for use without signal.
- Favourites and lists, synced per user.
- "Open now" computed from hours and the place's time zone.
- Merge OpenStreetMap POIs (ODbL) so areas without scrapes still have places.

### Phase 3: maps-app parity
- Routing: self-hosted Valhalla or GraphHopper container; in-app route preview, then
  turn-by-turn.
- Self-hosted tiles (Planetiler → PMTiles) so no third-party tile host is needed.
- Transit (GTFS) and live traffic are out of scope unless an open source exists.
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
