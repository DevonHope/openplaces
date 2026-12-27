<div align="center">

<img src="server/internal/web/static/icon.svg" width="88" alt="">

# OpenPlaces

**A maps app that answers to you.**<br>
Free and open source, for Android and the web, with a server you host yourself.

[![CI](https://github.com/DevonHope/openplaces/actions/workflows/ci.yml/badge.svg)](https://github.com/DevonHope/openplaces/actions/workflows/ci.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-0f766e)](LICENSE)
![Android 8.0+](https://img.shields.io/badge/Android-8.0%2B-0f766e)
![Self-hosted with Docker](https://img.shields.io/badge/self--hosted-Docker-0f766e)

[Features](#features) · [Get started](#get-started) · [Documentation](#documentation) · [Contributing](#contributing)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/web-dark.webp">
  <img src="docs/images/web-light.webp" width="900" alt="The web map: the British Museum with its address, phone number and opening hours, and the places around it">
</picture>

<br><br>

</div>

Search for a café, look up its hours, save it to a list, get directions: the things you use a maps app
for, without ads or tracking. The map is [OpenStreetMap](https://www.openstreetmap.org), and the places
live in a database on your own server.

## Features

<table>
<tr>
<td width="50%" valign="top">

**🔎 Find things**

- Names, kinds ("coffee"), addresses and transit lines in one search
- Results on the map, the nearest first
- Hours, phone, website, ratings, reviews and photos

</td>
<td width="50%" valign="top">

**📴 Works offline**

- The app copies your server's places over Wi-Fi, then only what changed
- Search, pins and details without a connection
- Maps of whole regions saved on the phone

</td>
</tr>
<tr>
<td valign="top">

**🧭 Get there**

- Car, bike, walking and public transit, on your own router
- Routes avoid closed roads
- Stops, departures and live vehicles
- Bike lanes, shared bikes and scooters

</td>
<td valign="top">

**📌 Make it yours**

- Your own lists: homes, work, favourites, anything
- Notes, photos and videos on places, shared or private
- Light, dark, terrain and satellite looks, colour themes, high contrast

</td>
</tr>
<tr>
<td valign="top">

**🔒 Private**

- No ads, no analytics
- Sign-in through your own OpenID Connect provider
- A key for each phone, which you can revoke at any time

</td>
<td valign="top">

**🧩 Open**

- A [documented API](docs/API.md)
- A read-only [API for other programs](docs/SERVICES.md) on the same machine, with a guide for AI agents
- Copyleft: AGPL-3.0

</td>
</tr>
</table>

<p align="center">
  <img src="docs/images/app-map.webp" width="32%" alt="The Android app: a map full of places">
  <img src="docs/images/app-place.webp" width="32%" alt="The Android app: a coffee shop with its address, phone number and website">
  <img src="docs/images/app-dark.webp" width="32%" alt="The Android app in dark colours, showing coffee shops">
</p>

<p align="center"><sub>The pictures show OpenStreetMap data only, © <a href="https://www.openstreetmap.org/copyright">OpenStreetMap contributors</a>; map by <a href="https://openfreemap.org">OpenFreeMap</a> © OpenMapTiles.</sub></p>

## Get started

You need Docker with Compose, an OpenID Connect provider (Authelia, Authentik, Keycloak, …) and a reverse
proxy with HTTPS.

```bash
git clone https://github.com/DevonHope/openplaces && cd openplaces
cp .env.example .env && chmod 600 .env && mkdir -p data
# fill in PUBLIC_URL, OIDC_ISSUER_URL, OIDC_CLIENT_SECRET, COOKIE_SECRET, WHITELIST_DOMAINS
docker compose up -d --build
```

Then give it some places. This imports OpenStreetMap's for a city:

```bash
docker compose exec openplaces openplaces osm-import -name "My city" \
  -extract https://download.bbbike.org/osm/bbbike/London/London.osm.pbf
```

**→ [The full guide](docs/SELF_HOSTING.md)** has sign-in, the reverse proxy, the Android app, addresses,
directions, transit and backups.

## Where the places come from

| Source | What it brings |
|---|---|
| [OpenStreetMap](docs/OSM.md) | shops, parks, public buildings and bike lanes, in one import |
| Public Google Maps listings | hours, ratings and reviews, collected by **your** server with [google-maps-scraper](https://github.com/gosom/google-maps-scraper) |
| [Open address lists](docs/ADDRESSES.md) | street addresses, from cities and national registers |
| [Transit agencies](docs/TRANSIT.md) | timetables and live vehicles |

> [!IMPORTANT]
> This repository holds code, no data. Scraping Google Maps is against Google's Terms of Service, and
> listings (reviews, photos) are copyrighted and include personal data such as reviewers' names. What you
> collect, and who you share your server with, is your responsibility. Keep your server private (that is why
> sign-in is required) and don't publish scraped data. To leave this source out, start with
> `docker compose up -d --build --scale openplaces-collector=0`.

## How it fits together

```mermaid
flowchart LR
  phone["📱 Android app"] --> proxy["Your reverse proxy"]
  web["💻 Web map"] --> proxy
  proxy --> auth["openplaces-auth<br>sign-in"]
  auth --> server["<b>openplaces</b><br>Go + SQLite"]
  server --> collector["openplaces-collector<br>optional"]
  server --> routing["Routing and transit<br>optional"]
  other["Other services<br>on the machine"] --> server
```

## Documentation

| | |
|---|---|
| **Set up** | [Self-hosting](docs/SELF_HOSTING.md) · [OpenStreetMap places](docs/OSM.md) · [Addresses](docs/ADDRESSES.md) · [Directions and traffic](docs/ROUTING.md) · [Public transit](docs/TRANSIT.md) · [Map layers](docs/LAYERS.md) |
| **Build on it** | [API](docs/API.md) · [API for other services](docs/SERVICES.md) |
| **Inside** | [Design](docs/DESIGN.md) · [Plan](docs/PLAN.md) · [Android app](android/README.md) · [To do](TODO.md) |

## Contributing

OpenPlaces is young: it works end to end, and there are rough edges. Bug reports, ideas and pull requests
are welcome.

| Part | Where | Test |
|---|---|---|
| Server (Go) | `server/` | `cd server && go test ./...` (or run it in `golang:1.27-alpine`) |
| Android app | `android/` | `android/build.sh --debug` (Docker, no SDK needed) |
| Leak checks | `scripts/check-leaks.sh` | runs as git hooks and in CI |

Never commit site details or data: keep them in `.env`, `compose.override.yaml` or `LOCAL.md`. Maintainers set up
hooks and GitHub as in [docs/REPO_SETUP.md](docs/REPO_SETUP.md).

## License and credits

[GNU AGPL-3.0](LICENSE). If you run a modified server for other people, offer them its source
(set `SOURCE_URL`). The scraper is a separate MIT-licensed project, run as its own container.
Address lists come from the publishers you choose, each credited where it shows.
Transit timetables come from the agencies, found through the [Mobility Database](https://mobilitydatabase.org/).
Map data and places from OpenStreetMap © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright),
available under the Open Database License; default tiles by [OpenFreeMap](https://openfreemap.org).
Mesh node data from [MeshMap.net](https://meshmap.net/), via [Meshtastic](https://meshtastic.org/)'s public MQTT server.
Shared bike systems come from [MobilityData's catalogue](https://github.com/MobilityData/gbfs) and the
operators' own feeds, located with [GeoNames](https://www.geonames.org) (CC BY 4.0), which also lists the towns
of a country. Regions are found by name with [Photon](https://photon.komoot.io), on OpenStreetMap data.
