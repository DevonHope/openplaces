# OpenPlaces for Android

A free, open-source maps app. The map is drawn with [MapLibre Native](https://maplibre.org/);
places, search, details and reviews come from **your own OpenPlaces server** (see
`../docs/API.md`). The app ships with no server address: each person connects it to a server
they or a friend run.

## Features

- **Four destinations** (docs/DESIGN.md): *Explore*, *Directions*, *Saved* and *Settings*,
  in a bottom bar on phones and a side rail from 600 dp. The bar hides while a route is
  followed. Tapping the current destination goes back to its start; Back closes what is
  open (details, a list, a sub-screen) before it leaves, with Android's predictive back.
  First start: a short card says what to do in three steps (connect a server by its link or
  in Settings, optionally show your location, search or tap a place).
- **Views of the places.** Explore shows the *Map* or a *List* of the places in view (the
  same places the map shows); from 840 dp a split view puts the list beside the map. The
  list sorts by *Best known*, *Highest rated* or *Nearest*, and a *4+ stars* chip (next to
  the kind chips) filters map and list alike. View, order and filter are remembered. Rows
  carry a round kind icon, no pictures from elsewhere.
- **Details** (place, address, stop, line) open in a sheet at half height that leaves the map
  usable above it (drag the handle for full height, Back or drag down to close). They share
  one header, section titles, and actions in one order with icons: Directions (the one filled
  button), Save, Call, Website, Share, then the rest.
- **Appearance** (Settings): *Theme* Automatic, Light or Dark; *Colour* Wallpaper (Android 12
  and later), Teal, Blue, Violet, Sunset or Graphite, as named swatches; *High contrast*,
  starting from the phone's own setting. Colours come from the generated `ui/Palettes.kt`.
  Touch targets are at least 48 dp, text at least 12 sp, and the screens work at 200% font
  size with TalkBack.
- Full-screen vector map (MapLibre). The looks of the map come from the server's
  `/api/v1/config` (see *Layers*); before a server is connected the app uses OpenFreeMap's
  public "liberty" style. Every
  credit (the base map's own, places, each layer that shows, routes, addresses) is behind
  one small ⓘ button at the bottom left, in a sheet grouped by layer with its links;
  MapLibre's own ⓘ and logo are off (MapLibre is credited in the sheet). Transit agencies
  appear once each, without feed descriptions. Status and navigation bar icons, the search
  bar, the chips and the map buttons follow the base map on the map screen (light over a
  light map, dark over a dark one), with a soft scrim in the map's tone under the status
  bar; sheets and other screens follow the phone's theme. A place or address opened in a
  sheet moves up so its pin stays visible above the sheet. With transit on, places that are
  only a transit stop are left off the map (the stop itself shows).
- Places in view load when the camera stops moving (debounced, never on a timer), at any
  zoom: the server answers with the best-known 1,000 in view (a view across the
  antimeridian is asked as two boxes and merged). When there are more, a quiet "Zoom in to
  see more places" shows. The view also reloads when the app comes back to the front, and
  while the map is open it follows the server's `/events` stream (one connection shared with
  the regions screen): when new places land in view, or after a reconnect, it reloads
  (debounced ~300 ms). Each place is drawn on the map as its own dot, coloured by kind (food,
  shops, health, nature, culture, travel, public, other) with its name beside it. Where names
  would overlap, the better-known place wins (the server's order is the rank), so zooming in
  shows more and more; from zoom 17 every known place has a dot even where names still
  collide. The base map's own shop and POI symbols are hidden (transit stops stay) so places
  don't show twice; labels use a font the style already serves, upright preferred. The open
  place is highlighted. A tap counts places within a finger's width (24 dp); if several sit
  on the same spot (a mall, a market hall) a list lets you pick. Same look and behaviour
  from the phone's copy offline, and the same as the web map.
- **OpenStreetMap data.** Places carry `prominence` (how well known; a big park ranks with
  busy cafés), and markers keep the server's order. The details say "Confirmed by
  OpenStreetMap" or "From OpenStreetMap", what was filled in from there, what OpenStreetMap
  says differently, other names, area, its opening-hours text, the last edit and on-site
  check, a link, and the ODbL credit "© OpenStreetMap contributors" (offline too). A place
  known under an OpenStreetMap-only id is replaced by the listed one (`osmPlaceId`), on the
  map, in search and in saved regions; when `GET /places/{id}` answers with a new id, the app
  keeps the new one.
- **Notes, photos and videos** in the place details: read them, add notes (everyone or only
  me), edit and delete your own, add photos and videos from the system photo picker or the
  camera app (no camera or storage permission: the camera app writes into the app's cache
  through FileProvider). Photos, HEIC included, are scaled to 2560 px and saved as new JPEGs
  on the phone, so no EXIF (location, device) is sent; videos go as they are (the server
  strips their metadata) and get a preview frame from the phone (`PUT /media/{id}/thumb`).
  Uploads go in resumable pieces in a WorkManager job: they survive the app being closed and
  wait for a network, and the list shows progress, failures and Cancel. Only a final
  refusal (too big, a kind the server won't take) deletes the file; otherwise *Try again*
  sends it later. Another token or server, or signing out, drops the queue. A video is only
  copied when the phone keeps 200 MB free afterwards; copies cut short are removed at the next
  start. Photos from the server are never written to the image disk cache, and signing out
  empties the image caches. Photos and videos load
  with the token in a header; videos play in the app (Media3/ExoPlayer, range requests). A
  `contributions` event refreshes the open place. Offline, the section says that notes need a
  connection; only unfinished uploads are queued.
- **Directions** (when the server has a router; everything about it is hidden when
  `config.directions` is null). From a place ("Directions"; handing the trip to another
  navigation app is the secondary "Open in…") or from the map's directions button. From, to
  and stops between (up to the server's limit): search as you type, a typed "lat, lon",
  "My location" (permission asked on tap), or a tap on the map; swap, add, remove and
  reorder. Mode tabs from `config.directions.modes`, each with its time; options (avoid
  tolls, highways or ferries; hills for bikes; km or miles, by default from the phone's
  language). The route and its alternatives are drawn on the map (tap one to choose it),
  with dotted joins to the road and the closures it avoids or crosses; a steps list moves
  the map; bikes and walks show their climbs; car times say "without traffic". "Open in
  Google Maps" uses Google's documented URL, only on tap. Polylines are read with 6
  decimals, and each leg's own mode is used (transit legs will mix modes). A request goes
  out only when something is chosen or changed; offline the panel says that directions need
  a connection, and a route already shown stays.
- **Transit trips** (when the server offers the `transit` mode), between two places: leave
  now, at a time, or arrive by a time (on the clock where the trip starts); prefer fewer
  changes or less walking; step-free; bike to the first stop (the preferences are kept, the
  time is not). Trips come as cards in order of departure with the best one selected:
  departure–arrival, duration, line signs in their colours, changes, walking, live;
  "Earlier" and "Later" add more. The chosen trip lists its legs: walks (with their steps),
  rides with headsign, platform, the stops between, live times and notices, "stay on
  board", and "get off"; a stop opens the transit stop sheet and a line the run's sheet. The
  map draws each ride in its line's colour with its stops and the walks dotted. The answer's
  notes and the reasons for no trip are shown; "Look again" asks once more (there is no
  event for it); times are shown in the offset they come with; credits. Follow mode is not
  offered for transit trips.
- **Following a route (early version).** "Start" follows the phone's position while the app
  is in front (no background location, no new permission): the current step and the
  distance to the next manoeuvre on top, time and distance left below, the screen kept on.
  Clearly off the route (far for several positions over some seconds) it asks for a new
  route from here to the stops still ahead, at most every 20 s, with the wait doubling to
  2 minutes while new routes don't help. Voice, off by default, says the server's texts
  with Android's own text-to-speech. It says plainly that it is an early version and not to
  handle the phone while driving.
- **Addresses** (when the server has address lists; hidden otherwise). Search asks
  `/geocode` beside the places as you type (after a 200 ms pause, from 3 characters, older
  requests cancelled); when the text reads like an address, addresses come first, Enter
  takes the first, and nothing is sent to live search. Each has a pin and two lines and says
  plainly when a number isn't in the lists, the pin shows only the block, or it is the
  middle of a street or area. Choosing one, a long press, or a tap on an empty spot drops a
  pin and opens a small address sheet: the address, how sure it is, Directions, the places
  right there, Share (`geo:` and the web map's `/map?at=` link), Copy, and the address
  lists' credits. In directions, addresses are offered in From/To and sent as points;
  stops set on the map or by "My location" are named by their address. Offline the app says
  addresses need a connection; nothing looked up is kept.
- **Layers** button: the look of the map at the top, as small pictures with names:
  *Automatic* (Standard, or Dark in the dark theme), then each of the server's `looks`
  (for example Standard, Light, Dark, Terrain, Satellite), remembered on the phone. A look
  may add shaded relief (terrarium heights) under the roads, or photos from above under the
  names, each within its own area and zoom; their credits join the ⓘ sheet. A server without
  `looks` offers its map style as Standard. Our lines (routes, transit, bike lanes) lie above
  every road and building of the look, below the names that follow them. Overlay layers (transit, cycling, shared bikes,
  Meshtastic, contributions) plug into `ui/MapOverlays.kt` and appear in the same sheet.
  Lines, areas and rings go under the places; markers of a layer that is on (bike counts,
  mesh nodes) go on top, without ignoring placement, so place names make room for them. A
  place under the finger still wins a tap. Four layers, all off by default:
  - *Bike lanes*: OpenStreetMap lanes as vector tiles from our server, at the address the
    API gives; the token goes along on tile requests to our own server only (an OkHttp
    interceptor MapLibre uses), never to other hosts. Path, shared, painted, trail and
    protected are drawn in that order with the web's styles, under the base map's names; the
    Layers sheet shows the key, or "None imported yet".
  - *Notes and photos*: a ring around places that have some (views up to 2° × 2°).
  - *Meshtastic nodes*: hexagons for routers, diamonds for clients, coloured by how recently
    heard; one marker per shared position ("SPRH +2") with a list; node details; the
    precision circle and links for the selected node only; the source credited on the map
    while it shows. Loaded only when the camera stops with the layer on, and never stored on
    the phone.
  - *Shared bikes and scooters*: the app has a client id per start, opens the shared
    `/events` stream with `?client=`, sends its view when the camera stops, when the stream
    (re)opens and when the server says the numbers changed, and `bbox: null` when the layer
    goes off or the app goes to the background. Pills with counts in the web's colours (3+
    green, 1-2 orange, none red, grey when not renting), scooters and mopeds in their own
    colours, a tap on a group zooms in; a station or vehicle opens a sheet with counts,
    docks, battery and range, prices, "updated x ago", the operator and rental links (the
    app link first, then the web). The Layers sheet shows the key and which operators are
    here.
  - *Road closures and works* (when the server has them): lines and signs, faint when not
    in force, details on tap, reloaded on the `closures` event (which also asks again for a
    car route through the area).
  - *Traffic* (when the server has `trafficColors`): pictures from our server with the token
    (through the same TileAuth), loaded only while on, renewed only when the camera stops
    and they are over 3 minutes old, never on a timer and never offline; the legend says
    directions don't know this traffic.
  - *Public transit* (when the server's owner added timetables): lines from vector tiles,
    side by side by `slot`, with route signs along them; a switch per kind (trains, subway,
    ferries, trams, cable cars, buses) remembered on the phone; stops on top. Live vehicles
    with their route and direction come through `POST /transit/view` and the `transit`
    event on the app's one `/events` stream (the open stop's, route's or trip's feed is
    followed too; `bbox: null` when off or in the background). A stop sheet lists routes,
    notices and the next departures with live times, in the stop's own local time (and says
    so when that differs from the phone's); a route sheet shows its courses and stops (drawn
    on the map); a trip sheet shows a run's stops with passed ones folded. An ended
    timetable, planned-only data and "no live data at the moment" are said plainly. An
    expected time is shown as live even without a delay (then without "late" words).
    Vehicles whose place is estimated from their next stops (`"estimated": true`) get a
    dashed sign and say so instead of "seen at". With transit on, shared-bike pills thin out
    below zoom 14 (the biggest counts stay). Credits
    name the Mobility Database and each timetable with its terms.
  Offline, the layers say that they need a connection; none of them stores anything.
- Search (biased towards the map centre), looked at on the map: Enter shows everything found
  (up to 100 from `/places/search`) as red markers, only those, and moves the map so that they
  fit. A small header at the bottom draws up to the list, the nearest to the user first (see
  [`docs/DESIGN.md`](../docs/DESIGN.md), Search in the app). At the same time
  `/places/search/live` asks the source (up to 30 s, thin progress bar); its places join them.
  If it is unavailable (503), times out or the phone is offline, the stored results stay with a
  quiet note. Typing a new query cancels the search still running. The phone's position is used
  on the phone only, to sort: it is not sent with the search.
- Category chips from the server (everyday kinds such as "Hotels" or "Shopping malls");
  picking one filters the markers. Transit lines are searched too, from the first
  character typed (only when the server has timetables): rows with the line's coloured
  sign, name, kind · agency · how many on the road · how far (over 3 km). When a line is
  probably meant, lines come first and nothing goes to live search; otherwise the first two
  sit below the places. Choosing one switches the transit layer on and opens the route with
  its course; closing it returns to the results. Live search can take about 20 s for a
  place nobody here looked for before; after 4 s the list says so.
- Place details sheet: rating and review count, address, status line, description, hours,
  phone (opens the dialer), website, menu / reservation / ordering links, amenities, rating
  histogram, reviews, photos. **Directions** hands a `geo:` link to whatever maps or
  navigation app you use (built-in routing is planned for later). **Share** sends the name,
  address and a `geo:` link. **View source listing** opens the original listing.
- My-location button. Location permission is asked only when you tap it.
- Settings: server address and device token, *Test connection*, Appearance, *Places on this
  phone*, *Regions*, *Sign out*.
- **Regions.** *Add region* is a search field that finds only cities, towns and regions
  (`/areas`: after a 300 ms pause, from 2 letters, the map's middle first; answers to older
  text are dropped). Rows show the name, kind, what it is in and its size; one too large
  (over 150 km) is shown but can't be added, and says to add its towns one by one. Choosing
  one shows its box on a small map, *Include reviews (slower)* and *Add region*; its name
  and box go to the server as they came. Nothing found, offline, a 503 and a server without
  `areas` each say so in words; the place-name credit is below the results. The *Regions*
  list shows each region's progress live (one `/events` stream while the screen is open,
  shared with the map) and whether its map is saved. A region's map is saved by itself once
  the region is done, over a connection that isn't metered (MapLibre's offline manager,
  zoom 0-14, at most 50,000 tiles across all maps; a map that would pass that, or a `wide`
  region, isn't saved and the list says why). *Remove* deletes the map and, if ticked, the
  region on the server. A map keeps the look it was saved with; offline the map switches to
  a saved look (the Layers sheet says so).
- **Places on this phone.** The app keeps a copy of every place the server knows (`/sync`),
  so the map, search, kinds and details work without a connection, also outside regions.
  It catches up when the app is opened and the connection isn't metered, and when Wi-Fi
  arrives while the app is open (Android's network callback; no timers). It asks for
  answers of 2,000 changes, each kept in one transaction with its `after`, so it goes on
  where it stopped; an answer without its last line is asked for again, a 410 starts again
  from nothing, a place that replaces an OpenStreetMap-only one drops it. It runs in a
  WorkManager job (one at a time, off the main thread; it may go on in the background over
  Wi-Fi) and stops to keep 500 MB free on the phone. Settings shows how many of how many,
  the size, the last update and the progress, the switch *Keep all places on this phone
  (over Wi-Fi)* (on by default), *Update now* (asks first on a metered connection, with an
  estimate) and *Delete from this phone*. Signing out or another server deletes the copy.
- **Offline.** When the server can't be reached (no connection, not an HTTP error), the
  map, search, category chips and place details answer from the copy, with a small
  "Offline: places from this phone" banner; details then say that reviews, photos and
  descriptions need a connection. The map also uses the copy when the server takes longer
  than 4 s.
- **The copy's database** (`offline.db`): places keyed by a grid cell in Z order, so an area
  is a few key ranges; covering indexes on prominence (all, and by kind) for wide views; the
  app reads whichever touches fewer rows by a count per 1/4° cell. Names, kinds and addresses
  are in an FTS4 table (unicode61: accents and case ignored) that reads them from the places
  table, so text is stored once; the last word matches as a beginning; nearest first within
  a pool of 200 found in growing areas around the map's middle. Opening hours stay as the
  server's JSON; ratings are kept × 10 as integers.
- **My lists.** Everybody keeps lists of places for themselves (Homes, Work places, Want to
  go, Been there, and their own). *Save* on a place, or on an address or dropped pin (with an
  optional name such as "Mum's"), opens all lists as toggles, an edit for the note, date and
  own name on each, and *New list* (name and one emoji). *Saved* opens the lists: counts, what is on each (a tap goes to it on the map), edit, move,
  remove with *Undo*, rename and icon, delete (not for the four fixed lists), and *Add an
  address* (address search or the phone's position) on Homes and Work places. On the map,
  saved things wear their first list's emoji on a white badge above the places, with their
  name (switch: *My lists* in Layers). Typing a saved name, a list's name, or "home" / "work"
  (also after renaming) lists those first; the user's own word for a saved point never goes
  to live search. Homes and work places are offered for an empty directions field. Lists
  load at the start, after `event: lists` and after a reconnect, never on a timer. The last
  answer is kept in the app's private storage, so lists read offline (changes need the
  server); it is deleted when the server or token changes, or on sign-out. A server without
  lists (404) shows none of this.
- Connect links: the server's web portal ("Connect a phone") shows an
  `openplaces://connect?server=…&token=…` link and QR code. Opening it on the phone asks
  you to confirm the server's host before anything is saved.
- Updates from your server: when the server offers a newer APK than the installed one, a
  banner offers to download it (*Later* hides it for that version). The download stops at the
  size the server gave; the file must match the SHA-256 from `/config`, be this app, be signed
  with the same key as the installed copy and be newer, before Android's installer opens
  (once, by itself, right after the download). An APK signed by somebody else is reported
  once and not offered again.
- Clear messages for: no server connected, token revoked (401), server unreachable.

## Privacy and security

- The server address and token live only in app-private storage. Backups and device
  transfer are switched off (`allowBackup="false"` and data-extraction rules that exclude
  everything), so the token never leaves the phone.
- The token is sent only to the configured server, never to image hosts or the map style's
  host. The app has no HTTP logging, so the token never reaches logcat.
- Servers must use `https://`. Plain `http://` is allowed only for `localhost`,
  `127.0.0.1` and `10.0.2.2` (the Android emulator's address for your computer), for
  development; the network security config enforces the same rule.
- Links from place data are opened only if they are `http(s)` web links.
- Lists are private: their content is never logged, and the copy for offline use lives in the
  app's no-backup folder (`lists.json`), tied to the server it came from.
- The copy of places and the saved maps live in the app's private database (`offline.db`)
  and MapLibre's offline store, both excluded from backups like everything else.
- Permissions: `INTERNET`, `ACCESS_FINE_LOCATION`, `ACCESS_COARSE_LOCATION`,
  `REQUEST_INSTALL_PACKAGES` and `ACCESS_NETWORK_STATE`, nothing else; the build fails if the
  APK asks for anything more. `ACCESS_NETWORK_STATE` is for WorkManager: uploads wait for a
  network, and JobScheduler requires the permission for that (MapLibre then also retries
  tiles when the connection returns). Removed from the merged manifest, because nothing here
  needs them: MapLibre's `ACCESS_WIFI_STATE`, and WorkManager's `WAKE_LOCK` (only for
  foreground work and Android 5 alarms), `RECEIVE_BOOT_COMPLETED` (its jobs aren't persisted
  across reboots; pending uploads continue when the app next starts) and
  `FOREGROUND_SERVICE` (no foreground work). AndroidX also declares an app-private permission
  (`app.openplaces.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`) that no other app can hold.

## Building

Only Docker is needed. `build.sh` builds a throwaway image (`docker/Dockerfile`: JDK 17,
Android SDK 37.2, Gradle 9.9.4) and runs Gradle in it. The Gradle cache lives in
`~/.cache/openplaces-gradle`.

```sh
./build.sh                 # lint, unit tests, signed release APK in dist/
./build.sh --publish DIR   # the same, then copy it to DIR/openplaces.apk + DIR/info.json
./build.sh --debug         # lint, unit tests, debug APK; needs no signing key (for CI)
./build.sh --checksums     # write the dependency checksums anew
```

A release build:

1. runs `lintRelease testDebugUnitTest assembleRelease` (R8 minify and resource
   shrinking are on);
2. copies the APK to `dist/OpenPlaces-<versionName>.apk`;
3. checks that it is signed (`apksigner`) and aligned, and that it asks for exactly the
   five permissions above;
4. writes `dist/info.json`:
   `{"app","versionName","versionCode","size","sha256","certSha256","builtAt"}`.

`--publish DIR` writes both files through a temporary name and `mv`, so a server reading
`DIR` never sees a half-written APK.

Toolchain: AGP 9.5.3, Kotlin 2.5.0 (with the Compose and serialization compiler plugins),
compile SDK 37.2, target SDK 35, min SDK 26. The unit tests run against the debug build.

You can also open the folder in Android Studio; it uses its own Gradle and SDK. There is
no Gradle wrapper in the repo. The image checks the SHA-256 of the Gradle and SDK tools
downloads, and Gradle checks every dependency against `gradle/verification-metadata.xml`.
After changing a dependency, run `./build.sh --checksums` and look through the new entries.

Dependabot can't write that list, so CI refuses its Android updates until you do. On its branch:

```sh
./build.sh --checksums && ./build.sh --debug
git add gradle/verification-metadata.xml && git commit && git push
```

## Signing key

The first release build makes a signing key in `$OPENPLACES_KEY_DIR` (default
`~/.config/openplaces/keystore`, folder mode 700, files mode 600), **outside the repo**:

- `release.jks`: the key (RSA 3072, valid about 27 years)
- `keystore.properties`: its random password

**Back that folder up.** Android installs an update only if it is signed with the same
key. Lose the key and every phone has to uninstall the app (and lose its settings) to
install a new build. `dist/info.json` records the certificate's SHA-256 so you can check
which key signed a build.

Gradle never sees the key: `gradle assembleRelease` always makes an unsigned APK, and
`build.sh` then aligns and signs it with `apksigner` in a container of its own, with only the
key folder mounted (read-only) and no network. `build.sh --debug` never needs the key: the
debug build uses a throwaway debug key.

## Making a release

1. Raise `versionCode` (by at least 1) and set `versionName` in `app/build.gradle.kts`.
   Phones offer an update only when the server's `versionCode` is higher than theirs.
2. Run `./build.sh --publish <the server's APK folder>` (the folder the server reads
   `openplaces.apk` and `info.json` from; see the server's documentation).
3. The server's `/api/v1/config` then reports the new `app.versionCode` and `sha256`, and
   phones show the update banner the next time the app starts.

## Code layout

```
app/src/main/java/app/openplaces/
  MainActivity.kt         single activity; handles openplaces://connect links
  data/Models.kt          API objects (kotlinx.serialization, unknown keys ignored)
  data/Api.kt             OkHttp client for /api/v1, error mapping, APK download + SHA-256
  data/ServerUrl.kt       server URL rules, token format, connect-link parsing
  data/Geo.kt             bbox maths, region size in km, search merging, GeoJSON, geo: links
  data/Sse.kt             Server-Sent Events parser and /events event types
  data/EventHub.kt        the one shared /events connection and its status
  data/OfflineStore.kt    the copy of all places (Grid keys, full-text search) and saved maps (SQL
                          behind a small SqlDb interface)
  data/AndroidSql.kt      SqlDb on android.database.sqlite (offline.db)
  data/SettingsStore.kt   app-private SharedPreferences
  ui/MainViewModel.kt     app state; debounced place loading; update download
  ui/PlacesMap.kt         MapLibre MapView in Compose: place markers, taps, overlays, location
  ui/MainScreen.kt        Explore: search bar, chips, map or list, Layers, banners
  ui/SearchViews.kt       suggestions while typing, the results sheet under the map
  ui/PlaceSheet.kt        place details
  ui/Design.kt            shared pieces: detail sheet, header, actions, kind icons, swatches
  ui/PlacesList.kt        the list of places in view, its sort and filter chips, view switch
  ui/Theme.kt             themes, colours, high contrast; ui/Palettes.kt is generated
  ui/SettingsScreen.kt    server, token, test connection, appearance, sign out
  ui/RegionsModel.kt      regions list, live progress over /events, maps saved over Wi-Fi, remove
  ui/RegionsScreen.kt     "Regions" list
  ui/AddRegionScreen.kt   find a city, town or region by name and ask the server to collect it
  ui/AreaSearch.kt        the area search while typing (pause, older answers dropped)
  data/PlaceSync.kt       the /sync protocol: answers kept with their `after`, 410, broken-off answers
  sync/PlaceSyncWork.kt   starting the copy (opened, Wi-Fi arrived), the WorkManager job
  ui/MapTiles.kt          MapLibre offline map downloads
  ui/MapOverlays.kt       the interface optional overlay layers implement (docs/LAYERS.md)
  data/PlaceMarkers.kt    marker kinds and colours, ranking, tap selection
  data/Looks.kt           the looks of the map from /config, Automatic, offline choice
  data/Appearance.kt      theme, colour and high-contrast choices
  data/PlaceViews.kt      map / list views, sorting and the 4+ stars filter
  data/OsmText.kt         wording for OpenStreetMap details and its credit
  data/Mesh.kt            Meshtastic grouping, thinning, labels, precision circle
  data/Uploads.kt         the resumable upload (pieces, resume, back-off) and photo sizing
  media/MediaPrep.kt      photos to 2560 px JPEG without EXIF, videos copied, preview frames
  media/UploadQueue.kt    pending uploads (survive restarts) and the WorkManager job
  ui/Contributions.kt     notes, photos and videos in the place details; viewer and player
  data/Bikes.kt           bike lane kinds and tile address, TileAuth, shared-bike markers
  data/Transit.kt         transit answers, departure and time wording, line widths
  data/PlaceMix.kt        the server's "every kind takes turns" order, for saved regions
  data/Addresses.kt       address answers, honest wording, sheets, share links
  data/Lists.kt           lists answers, search matching, icons, map features, the offline copy
  data/Directions.kt      directions answer, polyline6, route words, Google Maps link, route
                          tracking, off-route gate, voice timing
  ui/DirectionsModel.kt   stops, modes, options, routes, following
  ui/DirectionsPanel.kt   the directions panel, follow view, climbs
  ui/TransitTrips.kt      transit options, trip cards and legs
  ui/AddressViews.kt      address rows and the address sheet
  ui/ListsModel.kt        lists: loading, the offline copy, changes and what went wrong
  ui/ListsViews.kt        the Save sheet, entry editor, new list form
  ui/ListsScreen.kt       Saved: the lists and one list's entries; "Add an address"
  ui/Location.kt          one position, or positions while in front
  ui/overlays/            the map layers: the route (unlisted), bike lanes, road closures,
                          traffic, notes-and-photos rings, Meshtastic nodes, shared bikes,
                          public transit, the user's lists
app/src/test/             JVM unit tests; fixtures in resources/fixtures/ follow docs/API.md.
                          The offline store's SQL runs on desktop SQLite (sqlite-jdbc) there.
```
