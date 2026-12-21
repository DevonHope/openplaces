# Directions, road closures and traffic colours

Three optional parts. Without them everything else works as before: the map hides what isn't set
up, and *Directions* opens openstreetmap.org. Why these engines and sources:
[DIRECTIONS.md](DIRECTIONS.md).

## Directions

Routes for car, bike and walking come from [Valhalla](https://github.com/valhalla/valhalla) in its
own container. It is on a network without internet access, publishes no port, and only the OpenPlaces server can
reach it. Its log has no addresses or places in it, and no trip is stored.

### Setting up

1. In `.env`, choose where directions should work, and turn the router on:

   ```bash
   ROUTING_EXTRACTS=https://download.geofabrik.de/europe/luxembourg-latest.osm.pbf
   COMPOSE_PROFILES=routing
   ```

   Several addresses, separated by spaces, are joined; routes cross their borders.
   [Geofabrik](https://download.geofabrik.de) has countries and provinces,
   [BBBike](https://download.bbbike.org/osm/bbbike/) cities.
2. Make the folder, build the road data, start:

   ```bash
   mkdir -p data/routing                               # in DATA_PATH, owned by PUID
   docker compose run --rm openplaces-routing-build
   docker compose up -d
   ```

3. Renew it monthly from cron. This does nothing when the extract hasn't changed:

   ```bash
   docker compose run --rm -T openplaces-routing-build
   ```

The new data is built beside the old. The router starts on it next to the running one, and only
then does the server switch over, so no request fails. If a new set is less than half as
large as the last, or doesn't start, the old one stays. To build in any case, add
`/scripts/build.sh -f` to the command.

| | A city of 3 million | A province with a 1 GB extract |
|---|---|---|
| Build, after the download | 45 s | 3-4 minutes |
| Memory for the build (`ROUTING_BUILD_MEMORY`) | 2 GB | 6.5 GB |
| Disk: roads, kept downloads (elevation, time zones) | 0.2 GB + 0.1 GB | 0.65 GB + 0.7 GB |
| Free space needed while building | 0.6 GB | 6 GB |
| Router's memory (limit 2 GB) | 0.3 GB | 0.4 GB |

The build uses at most 4 processors with the lowest priority, and is the first thing Linux stops if memory runs out.

### What to know

- **Times are without traffic,** and the map says so. In rush hour, trips by car take much longer.
- *Avoid tolls, highways, ferries* is a strong wish, not a rule: where there is no other way, the
  route uses them and says so.
- Start and destination are places on this server, coordinates, or points on the map. There is no
  search for street addresses.
- *Open in Google Maps* is an ordinary link. Google learns of a trip only when somebody clicks it.

## Road closures

Name the open feeds of your road authorities in `ROAD_CLOSURE_FEEDS`, separated by semicolons:

```bash
ROAD_CLOSURE_FEEDS=format | https address | who publishes it | time zone
```

| Format | What it is |
|---|---|
| `wzdx` | [Work Zone Data Exchange](https://github.com/usdot-jpo-ode/wzdx) 4, GeoJSON, used by many US states. [List of feeds](https://datahub.transportation.gov/d/69qe-yiui) |
| `restrictions-v3` | JSON of municipal road-restriction systems: a `Closure` list with `geoPolyline`, `startTime`, `scheduleMonday`… |

Check that the feed's licence allows this; the name you give is the credit shown on the map. Another
format is one more function in `server/internal/closures/feeds.go`.

- **On the map:** the layer *Road closures and works*, with details on a click.
- **In directions:** cars are led around roads that are fully closed at this hour. The route says which
  closures it avoids.

**When it counts.** A wrong closure is worse than a missing one. So a road is only closed for directions when the feed
says *fully closed*, the date and hours fit, its line lies on a road of the same name (or on a
ramp, when the entry is about a ramp), and the direction is clear. Everything else is only drawn.
An entry over a year old may have been forgotten: such a road is avoided, not closed.

**Asking the source.** Authorities offer nothing but polling. The server asks once for everybody, only when somebody wants
directions or has the layer on, and not again within 5 minutes; errors back off up to an hour. Changes, and closures
that begin or end by the hour, are pushed to open maps over `/events`. A list that
couldn't be renewed for 12 hours no longer counts.

## Traffic colours

The layer *Traffic* shows live traffic as coloured lines, with your own key from HERE. It is only a
picture: directions don't use it.

1. Sign up for the free Base Plan at [platform.here.com](https://platform.here.com) (*Get started for free*).
2. In the launcher open **Access Manager**, then **Apps** and **Register new app**. On its **Credentials** tab choose
   **API Keys** and **Create API key**.
3. Put the key into `.env` and restart: `HERE_API_KEY=…`, then `docker compose up -d`.

**Cost.** 30,000 pictures a month are free, then about €0.10 per 1,000. The server counts, and stops
at `HERE_TILES_PER_MONTH` (29,000). A full screen is some 6 pictures, and moving the map loads new ones: about
150 screens a day.

**Terms** (HERE Platform Terms of 14 November 2026, read in December 2026; our reading, not legal advice). HERE allows showing its content together with other maps and data,
with credit. One request may not serve several people, so the server passes pictures on and keeps
none; a browser may keep one as long as HERE's headers allow. TomTom was not chosen: its terms
limit the licence to apps with asset management, and exclude turn-by-turn navigation.

The key stays on the server, and HERE sees the server's address, not your users'.
