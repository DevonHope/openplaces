# Host your own OpenPlaces

You need Docker with Compose, an OIDC provider, and a reverse proxy with HTTPS.

```bash
git clone https://github.com/DevonHope/openplaces && cd openplaces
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
   - **Cities, towns and regions,** by name: *Settings → Regions*, on the web and in the app, with
     reviews if you want. The app also saves the map of a finished region for offline use.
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
   [docs/OSM.md](OSM.md):

   ```bash
   docker compose exec openplaces openplaces osm-import -name "My city" \
     -extract https://download.bbbike.org/osm/bbbike/London/London.osm.pbf
   ```
   The *Shared bikes and scooters* layer needs no setup: the server finds the operators for the area on
   screen in a public catalogue. See [docs/LAYERS.md](LAYERS.md).
6. **Directions, road closures, traffic** (optional): your own router for car, bike and walking, trips by public transit, closures from
   your road authority, traffic colours with a HERE key. See [docs/ROUTING.md](ROUTING.md).
7. **Public transit** (optional). Lines, stops, departures and live vehicles from the timetables you
   choose. See [docs/TRANSIT.md](TRANSIT.md):

   ```bash
   docker compose exec openplaces openplaces transit list
   docker compose exec openplaces openplaces transit add <id> <id>
   ```
8. **Street addresses** (optional, recommended). For finding "88 Harbour St" or "Mill Lane and Harbour St",
   and the address of any spot on the map. See [docs/ADDRESSES.md](ADDRESSES.md):

   ```bash
   docker compose exec openplaces openplaces addresses add -osm https://download.geofabrik.de/europe/luxembourg-latest.osm.pbf osm
   ```
9. **A whole country** (optional). This queues every city, town and village of a country, one province or state after the other; for a
   large country it works for months, a little at a time, and leaves the way free for what people look at:

   ```bash
   docker compose exec openplaces openplaces add-towns -user <your sign-in name> -country LU -dry-run
   docker compose exec openplaces openplaces add-towns -user <your sign-in name> -country LU
   docker compose restart openplaces
   ```
10. **Other programs on this machine** (optional) can read the places, regions, addresses and transit data here,
    with keys of their own. See [docs/SERVICES.md](SERVICES.md).
11. **The app.** Build and publish the APK to your portal with
   `android/build.sh --publish ./data/downloads` (Docker only; see [android/README.md](../android/README.md)).
   Then open the portal on your phone, install the app and tap **Connect your phone**.

Prefer prebuilt images? They come with each release of the server. Set `OPENPLACES_IMAGE=ghcr.io/devonhope/openplaces:<version>` and
`OPENPLACES_COLLECTOR_IMAGE=ghcr.io/devonhope/openplaces-collector:<version>` in `.env`, then run
`docker compose pull && docker compose up -d --no-build`.

## Backups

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
