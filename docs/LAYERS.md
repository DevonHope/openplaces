# Map layers plan

What people can switch on and off, where the data comes from, and in what order it gets built.

## What the user sees

One **Layers** button on the web map and in the app:

- **Base map** (pick one): Plain · Detailed · Dark · Satellite
- **On top** (any number): Transit · Terrain · Cycling · Meshtastic nodes · Photos and notes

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
| Cycling | OSM cycle routes | ODbL |
| Meshtastic nodes | [MeshMap.net](https://meshmap.net/)'s node list, built from Meshtastic's public MQTT server | no data licence stated; credited on the map; see below |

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
5. **Trip planning** needs a routing engine (MOTIS, OpenTripPlanner or Valhalla) and belongs to phase 3.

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

## Order

1. Layer switch on web and app, base map choice, terrain. *(small)*
2. Transit import, lines and stops. *(large)*
3. Departures. 4. Live vehicles. 5. Cycling, satellite.

## Rules for layer code

- Web: one module per layer in `server/internal/web/static/layers/`, registered in `index.js`,
  which documents the interface. Everything is re-added when the base style changes.
- Map layers go under the places (`ctx.before`); ids start with the layer's id.
- `contributions.js` (Notes and photos) is a small complete example.
- Load by visible area when the camera stops, and only while the layer is on. No timers.
- Browsers and phones talk to our server, not to the data's source, so a source sees one server
  instead of every user. Map tiles are the exception.
- Each source is credited on the map while its layer shows.
- Places from OpenStreetMap are part of the places, not a layer: see [OSM.md](OSM.md).
- Data stays separate from Google-sourced places in the database, with its source recorded, so
  licences (such as ODbL) stay clear.
