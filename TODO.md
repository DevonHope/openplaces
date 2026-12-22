# TODO

See [docs/PLAN.md](docs/PLAN.md) for the why. Tick items as they land.

## Phase 1: MVP

### Server
- [x] Import google-maps-scraper JSONL and fast-mode JSON arrays; merge re-scrapes by place id
- [x] SQLite + FTS5 search (stemmed, accent-insensitive), distance and popularity ranking
- [x] `/api/v1`: config, search, in-bbox, place, categories, me, app download
- [x] Per-device bearer tokens (hashed), per-token rate limit
- [x] Portal behind oauth2-proxy: download page, connect-a-phone (QR + deep link), revoke
- [x] Web map (MapLibre GL JS, vendored), search, details panel
- [x] CSP and security headers; same-origin check on forms; URL sanitising on import
- [x] Tests: importer, store, HTTP auth/CSRF/rate limit
- [x] Distroless non-root image, read-only root filesystem

### Android app
- [x] Map with clustered places from the server, category chips, search
- [x] Place details sheet: hours, phone, website, menu/booking links, amenities, reviews, photos
- [x] Directions handed to the phone's navigation app (`geo:`), share, my location
- [x] Settings + `openplaces://connect` deep link; https-only servers
- [x] In-app update from the server (sha256 checked)
- [x] Docker build script, signing key outside the repo, permission check
- [ ] Try it on a real phone (no emulator on the build host)

### Deploy and repo
- [x] compose.yaml with oauth2-proxy sidecar and on-demand scraper (optional VPN network)
- [x] Authelia client registration script
- [x] Leak checks: gitleaks + private patterns + built-in IP/path/e-mail rules, hooks and CI
- [x] CI (server tests, image build, Android debug build), image release to GHCR on tags
- [ ] Create the GitHub repo and turn on its security settings ([REPO_SETUP.md](docs/REPO_SETUP.md))
- [ ] `scripts/release-app.sh`: first GitHub release with the signed APK
- [ ] Screenshots in the README

## Phase 2: daily use
- [x] Collector container: live search, the area on screen, regions, slow whole-city background runs
- [x] App: download a chosen region, use it offline
- [ ] Coverage map in the portal
- [ ] Scheduled refresh of the oldest places (on the server, not app timers)
- [ ] Admin page (ADMIN group): all regions, their progress and errors
- [ ] "Facts only" import switch (drop reviews, reviewer names and photo links)
- [ ] Server-side image proxy and cache (no direct Google image requests from phones)
- [x] Notes, photos and videos on places, private or for everyone, without location data
- [ ] Notes, photos and videos in the app ([API](docs/API.md#notes-photos-and-videos))
- [ ] "Open now" from hours + time zone; filter by it
- [x] Lists per user: homes, work places, want to go, been there, and their own ([API](docs/API.md#lists))
- [ ] Merge OpenStreetMap POIs where there are no scraped places
- [ ] Web layers: base map choice, terrain ([plan](docs/LAYERS.md))
- [x] Web layer: public transit with departures and live vehicles ([docs](docs/TRANSIT.md))
- [ ] App: public transit ([API](docs/API.md))
- [x] Web layers: bike lanes, shared bikes and scooters
- [ ] App: bike lanes, shared bikes and scooters ([API](docs/API.md))
- [ ] App: dark map style, recent searches, accessibility pass, translations

## Phase 3: maps-app parity
- [x] Routing container (Valhalla), `/directions`, web map: car, bike, walk ([how](docs/ROUTING.md))
- [x] Road closures on the map and in directions; traffic colours with the owner's key
- [ ] App: directions, closures and traffic colours ([API](docs/API.md#directions))
- [x] Trips by public transit (MOTIS) in `/directions` and on the web map
- [ ] App: trips by public transit ([API](docs/API.md#mode-transit))
- [ ] Typical speeds by time of day
- [ ] Turn-by-turn navigation
- [ ] Self-hosted vector tiles (Planetiler → PMTiles), no third-party tile host
- [ ] F-Droid metadata and reproducible builds
