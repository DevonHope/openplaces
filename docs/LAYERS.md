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

## Order

1. Layer switch on web and app, base map choice, terrain. *(small)*
2. Transit import, lines and stops. *(large)*
3. Departures. 4. Live vehicles. 5. Cycling, satellite.

## Rules for layer code

- Web: one module per layer in `server/internal/web/static/layers/`, registered in `index.js`,
  which documents the interface. Everything is re-added when the base style changes.
- Map layers go under the places (`ctx.before`); ids start with the layer's id.
- Load by visible area when the camera stops, and only while the layer is on. No timers.
- Browsers and phones talk to our server, not to the data's source, so a source sees one server
  instead of every user. Map tiles are the exception.
- Each source is credited on the map while its layer shows.
- Data stays separate from Google-sourced places in the database, with its source recorded, so
  licences (such as ODbL) stay clear.
