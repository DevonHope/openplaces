# Map layers plan

What people can switch on and off, where the data comes from, and in what order it gets built.

## What the user sees

One **Layers** button on the web map and in the app:

- **Base map** (pick one): Plain · Detailed · Dark · Satellite
- **On top** (any number): Transit · Terrain · Bike lanes · Shared bikes and scooters · Road closures and works · Traffic · Meshtastic nodes · Photos and notes

Places always draw on top, each with its own marker and name; the better known one wins where
they would overlap, and from zoom 17 every known place has a marker. Choices are remembered per
device.

## Sources

| Layer | Source | Terms to respect |
|---|---|---|
| Plain, Detailed, Dark | OpenFreeMap styles `positron`, `liberty`, `dark` | OSM attribution; no key |
| Terrain | hillshade and contours from open elevation tiles: Mapterhorn, or the AWS Terrarium set as the alternative | attribution |
| Satellite | to decide: free global imagery is coarse (Sentinel-2) or non-commercial; sharp imagery needs a key the server owner supplies | per provider |
| Transit lines and stops | GTFS feeds agencies publish, found through the Mobility Database catalogue | per agency, shown in the attribution |
| Transit, where there is no GTFS | rail and stops already in the base map; route relations from OSM | ODbL |
| Live vehicles, delays | GTFS-Realtime feeds | per agency; often needs a key |
| Meshtastic nodes | [MeshMap.net](https://meshmap.net/)'s node list, built from Meshtastic's public MQTT server | no data licence stated; credited on the map; see below |
| Bike lanes | OSM cycleway tags and signed routes, read from the same extract as the places | ODbL |
| Shared bikes and scooters | operators' GBFS feeds, found through MobilityData's `systems.csv` | per operator, linked in its details |
| Road closures and works | feeds of road authorities the server's owner names ([ROUTING.md](ROUTING.md#road-closures)) | per authority |
| Traffic | HERE's traffic pictures, with the owner's key ([ROUTING.md](ROUTING.md#traffic-colours)) | credit; one request per viewer, no copies on the server |
| Where a shared system roughly is | GeoNames `cities1000` | CC BY 4.0 |

## Transit, step by step

1. **Import.** `openplaces transit add <feed URL>` downloads a GTFS zip, checks it, and stores
   routes, shapes, stops, and which routes serve which stop. The catalogue suggests feeds whose
   area overlaps the server's places. Feeds are refreshed by the server once a day at most.
2. **Lines.** Shapes are simplified and served as vector tiles (`/tiles/transit/{z}/{x}/{y}`):
   rail and subway from zoom 8, trams from 11, buses from 13, in the agency's route colours.
   Lines that share a street are offset side by side.
3. **Stops.** Markers from zoom 14, stations from 11. Tapping one lists its routes and the next
   departures from the timetable, in the stop's own time zone, including after-midnight trips.
4. **Live.** The server fetches GTFS-Realtime while someone has the layer on, and pushes
   positions and delays to them over `/events`. Agencies offer these feeds only for polling, so
   the server polls once for everyone, at the feed's own interval, and stops when nobody looks.
5. **Trip planning** will use MOTIS beside the router for car, bike and walking ([DIRECTIONS.md](DIRECTIONS.md)), as
   the mode `transit` of `/directions`.

## Meshtastic nodes

**Source.** MeshMap.net publishes one file, rebuilt every minute, that caches and conditional
requests work with. It holds only nodes whose position was heard in the last 8 hours. We chose it over:

- *Meshtastic's public MQTT server*, the only one that pushes. We would have to stay connected
  all day, receive everybody's packets (text messages too) and decrypt them, to rebuild the same
  list, and it would start out empty. The project also stopped subscriptions to all topics in
  2024 because third-party maps were tracking people's positions.
- *meshtastic.liamcottle.net*: its list is over five times the size, made fresh for each request,
  and keeps nodes for days. Many have no position or say it is exact.

**Load.** No timer. The server fetches the list when somebody with the layer on moves the map and
its copy is over 10 minutes old: one conditional request for everybody. Failures back off from a
minute to an hour while the last list stays up.

**Privacy.** Many nodes stand in people's homes, so the owner's settings decide:

- *OK to MQTT* off (the firmware's default): gateways on the public server don't pass on that
  node's packets, so it never reaches the source. The source doesn't carry the flag itself.
- *Map reporting* needs the owner's explicit consent in current firmware.
- Positions are shown as rounded by the owner, with a circle for how rough they are. A position
  finer than 16 bits (about ±360 m), the public server's own limit, is rounded to that. Nodes
  that don't state a precision, or have the `CLIENT_HIDDEN` role, are left out.
- The list lives in memory only and each one replaces the last: no history, and a node that
  leaves the source is gone at the next refresh. Nodes unheard for 8 hours are hidden.

Links show which gateway passed on a node's packets. Neighbour reports are not in the source,
because the public server filters them out.
## Shared bikes and scooters

- **Finding systems.** The catalogue names a country and a town, not coordinates. When the layer is
  first used the server downloads it (then weekly, still only when used) and looks the towns up in
  GeoNames. Only systems whose town is within some 20-40 km of a view are asked for their feeds;
  where their stations, vehicles or zones really are is then remembered as map tiles of zoom 10, so
  systems with scattered areas don't claim what lies between. Systems listed under a region or a
  whole country are asked when somebody first looks at that country. Systems that need a key are
  skipped, and so are cars.
- **Live numbers.** GBFS offers nothing but polling. One loop per system asks for all viewers, only
  while its area is in someone's view, no faster than the feed's `ttl` or 30 s, and backs off
  after errors. Changes are announced over `/events`; nothing live is written to disk.
- **Safety.** Feed addresses come from strangers: https only, public addresses only (checked on the
  resolved address of every connection, redirects included), with limits on size and time.

## Bike lanes

OpenStreetMap was chosen over cities' own data because one import works in any town, with one
set of classes and one licence. City datasets differ in format, classes and terms, and many towns have none.

- **Import.** `openplaces osm-import` and `osm-refresh` collect them in the same pass over the
  extract as the places. A new set is written next to the old one and shown at once when complete.
- **Classes.** *Protected*, *painted*, *trail*, *shared* and *path*. A road takes the class of its better
  side. Ways on a signed bicycle route (OSM route relations) are at least *shared*, or a *trail* away from
  roads. *Path* is the lowest: footpaths tagged as allowing bikes, and smooth ones
  mapped as `path`, which OSM means to be open to bikes. Ordinary footways and pavements are left out.
- **Tiles** are drawn on request: lines that continue each other are joined, simplified to half a
  pixel and cut to the tile; minor classes appear as you zoom in.

## Order

1. Layer switch on web and app, base map choice, terrain. *(small)*
2. Transit import, lines and stops. *(large)*
3. Departures. 4. Live vehicles. 5. Satellite.

## Rules for layer code

- Web: one module per layer in `server/internal/web/static/layers/`, registered in `index.js`,
  which documents the interface. Everything is re-added when the base style changes.
- Areas, lines and rings go under the places (`ctx.before`). Markers of a layer somebody switched
  on go on top without `icon-ignore-placement`, so place names make room for them. Map layer ids start with the layer's id. A click where
  `ctx.placesAt` finds a place belongs to the place.
- Live data comes over the page's one event stream (`ctx.on`), never by a timer or a second stream.
- `contributions.js` (Notes and photos) is a small complete example.
- Load by visible area when the camera stops, and only while the layer is on. No timers.
- Browsers and phones talk to our server, not to the data's source, so a source sees one server
  instead of every user. Map tiles are the exception.
- Each source is credited on the map while its layer shows.
- Places from OpenStreetMap are part of the places, not a layer: see [OSM.md](OSM.md).
- Data stays separate from Google-sourced places in the database, with its source recorded, so
  licences (such as ODbL) stay clear.
