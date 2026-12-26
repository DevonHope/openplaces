# OpenPlaces

A free, open-source maps app for Android, with a small server you host yourself.

The map is [OpenStreetMap](https://www.openstreetmap.org). The places on it (names, opening
hours, phone numbers, ratings and reviews) come from public Google Maps listings that
**you** collect with [google-maps-scraper](https://github.com/gosom/google-maps-scraper)
and keep on your own server. There are no ads and no tracking, and the
repository holds no data. Photos of places load from the site that lists them.

- **Android app:** map with clustered places, search, category filters, place details
  (hours, phone, website, menu and booking links, amenities, reviews, photos), directions
  through your navigation app, my location, in-app updates.
- **Server:** imports scraper output, full-text search, an API for the app, a web map,
  and a private download portal where signed-in people get the app and connect their phones.
- **Self-hosted:** one `docker compose up`. Sign-in goes through your own OpenID Connect
  provider (Authelia, Authentik, Keycloak and others).

> **Status:** early (0.1). Works end to end; see [TODO.md](TODO.md) for what's next and
> [docs/PLAN.md](docs/PLAN.md) for the design.

## How it fits together

```
phone app ──► your reverse proxy ──► openplaces-auth (oauth2-proxy) ──► openplaces (Go + SQLite)
                                          └── signs people in with your OIDC provider
openplaces ──► openplaces-collector (google-maps-scraper, optionally on a VPN's network)
```

The portal and web map need a signed-in session. Phones use `/api/v1/` with a per-device key
made in the portal, which you can revoke at any time. API details: [docs/API.md](docs/API.md).

## Self-hosting

You need Docker with Compose, an OIDC provider, and a reverse proxy with HTTPS.

```bash
git clone https://github.com/<owner>/openplaces && cd openplaces
cp .env.example .env && chmod 600 .env && mkdir -p data
# if `id -u` isn't 1000: set PUID and PGID to your user and group id
# fill in PUBLIC_URL, OIDC_ISSUER_URL, OIDC_CLIENT_SECRET, COOKIE_SECRET, WHITELIST_DOMAINS
docker compose up -d --build
```

1. **OIDC client.** Register a confidential client with redirect URI
   `https://<your host>/oauth2/callback`, scopes `openid profile email groups`, PKCE S256.
   Authelia users can run `sudo AUTHELIA_CONFIG=/path/to/configuration.yml deploy/register-authelia-client.sh`.
2. **Reverse proxy.** Forward your domain to `HOST_PORT` (default 6220) with HTTPS. Add no
   extra auth there; the sidecar handles sign-in.
3. **Places.** They are collected as you use it, by the `openplaces-collector` container:
   - **Search** (web map and app): saved places show at once, live results follow in a few seconds.
   - **Web map:** the area on screen is collected automatically while you look at it.
   - **App:** *Settings → Download regions* collects a rectangle you choose, with reviews if
     you want, and saves it to the phone for offline use.
   - **A whole city,** slowly, from its GeoJSON outline (put the file in `./data`):

     ```bash
     docker compose exec openplaces openplaces add-region -user <your sign-in name> \
       -name "My city" -area /data/my-city.geojson -background
     docker compose restart openplaces
     ```

   Searched areas are remembered for 30 days, so nothing is fetched twice. To route this
   traffic through a VPN container (e.g. [gluetun](https://github.com/qdm12/gluetun)), set
   `SCRAPER_NETWORK_MODE=container:gluetun`. You can also import files made with the scraper
   yourself: `openplaces import FILE...`.
4. **Notes, photos and videos.** Signed-in people can add them to places, for everyone on the
   server or only for themselves. Location, camera details and other metadata are removed before
   anything is stored for showing. Members of the groups in `ADMIN_GROUPS` can delete anybody's.
   Limits are in `.env`. Your reverse proxy needs no larger request limit: files arrive in
   pieces of at most 1 MiB, which also fits nginx's default (`client_max_body_size 1m`).
5. **OpenStreetMap places** (optional, recommended). They confirm the collected places, fill in
   missing phone numbers, websites and hours, and add what was not found: parks, lakes,
   town halls, public toilets, small shops. They also bring the *Bike lanes* layer. See
   [docs/OSM.md](docs/OSM.md):

   ```bash
   docker compose exec openplaces openplaces osm-import -name "My city" \
     -extract https://download.bbbike.org/osm/bbbike/London/London.osm.pbf
   ```
   The *Shared bikes and scooters* layer needs no setup: the server finds the operators for the area on
   screen in a public catalogue. See [docs/LAYERS.md](docs/LAYERS.md).
6. **Directions, road closures, traffic** (optional): your own router for car, bike and walking, trips by public transit, closures from
   your road authority, traffic colours with a HERE key. See [docs/ROUTING.md](docs/ROUTING.md).
7. **Public transit** (optional). Lines, stops, departures and live vehicles from the timetables you
   choose. See [docs/TRANSIT.md](docs/TRANSIT.md):

   ```bash
   docker compose exec openplaces openplaces transit list
   docker compose exec openplaces openplaces transit add <id> <id>
   ```
8. **Street addresses** (optional, recommended). For finding "88 Harbour St" or "Mill Lane and Harbour St",
   and the address of any spot on the map. See [docs/ADDRESSES.md](docs/ADDRESSES.md):

   ```bash
   docker compose exec openplaces openplaces addresses add -osm https://download.geofabrik.de/europe/luxembourg-latest.osm.pbf osm
   ```
9. **A whole country** (optional). Regions are added by name, on the web under *Settings → Regions* or in the
   app. This queues every city, town and village of a country, one province or state after the other; for a
   large country it works for months, a little at a time, and leaves the way free for what people look at:

   ```bash
   docker compose exec openplaces openplaces add-towns -user <your sign-in name> -country LU -dry-run
   docker compose exec openplaces openplaces add-towns -user <your sign-in name> -country LU
   docker compose restart openplaces
   ```
10. **Other programs on this machine** (optional) can read the places, regions, addresses and transit data here,
    with keys of their own. See [docs/SERVICES.md](docs/SERVICES.md).
11. **The app.** Build and publish the APK to your portal with
   `android/build.sh --publish ./data/downloads` (Docker only; see [android/README.md](android/README.md)).
   Then open the portal on your phone, install the app and tap **Connect your phone**.

Prefer prebuilt images? Set `OPENPLACES_IMAGE=ghcr.io/<owner>/openplaces:<version>` and
`OPENPLACES_COLLECTOR_IMAGE=ghcr.io/<owner>/openplaces-collector:<version>` in `.env`, then run
`docker compose pull && docker compose up -d --no-build`.

### Backups

Everything lives in `DATA_PATH` (default `./data`): `openplaces.db` (places, device keys, and
people's notes), `media/` (their photos and videos) and `downloads/` (the published APK).
Notes, photos and videos can't be collected again, so back up both, the database first:

```bash
sqlite3 data/openplaces.db ".backup '/backup/openplaces.db'"   # safe while the server runs
rsync -a --delete --exclude incoming/ data/media/ /backup/media/
```

In this order, every photo the saved database lists is in the copy, unless it was deleted in
between. `media/incoming/` holds unfinished uploads, whose originals can still contain a location;
leave it out. To restore, stop the server and put both back.
 Back up the Android signing key too (`~/.config/openplaces/keystore`).

## Development

| Part | Where | Test |
|---|---|---|
| Server (Go) | `server/` | `cd server && go test ./...` (or run it in `golang:1.27-alpine`) |
| Android app | `android/` | `android/build.sh --debug` (Docker, no SDK needed) |
| Leak checks | `scripts/check-leaks.sh` | runs as git hooks and in CI |

Maintainers: set up hooks and GitHub as in [docs/REPO_SETUP.md](docs/REPO_SETUP.md).
Never commit site details or data. Keep them in `.env`, `compose.override.yaml` or `LOCAL.md`.

## A note on the data

Scraping Google Maps is against Google's Terms of Service, and listing content (reviews,
photos) is copyrighted and includes personal data such as reviewers' names. OpenPlaces ships
code only. What you collect, and who you share your instance with, is your responsibility.
Keep instances private (that is why sign-in is required) and don't publish scraped data.

## License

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
