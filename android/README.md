# OpenPlaces for Android

A free, open-source maps app. The map is drawn with [MapLibre Native](https://maplibre.org/);
places, search, details and reviews come from **your own OpenPlaces server** (see
`../docs/API.md`). The app ships with no server address: each person connects it to a server
they or a friend run.

## Features

- Full-screen vector map (MapLibre). The style comes from the server's `/api/v1/config`;
  before a server is connected the app uses OpenFreeMap's public "liberty" style. Map
  credits are behind the ⓘ button on the map.
- Places in view load when the camera stops moving (debounced, never on a timer) and are
  drawn as clustered markers. Tap a cluster to zoom in, tap a marker for details. Zoomed out
  past the server's 2° × 2° limit, the app shows "Zoom in to see places" instead of asking.
- Search (biased towards the map centre), with a results list that flies the map to the
  place you pick.
- Category chips from the server; picking one filters the markers.
- Place details sheet: rating and review count, address, status line, description, hours,
  phone (opens the dialer), website, menu / reservation / ordering links, amenities, rating
  histogram, reviews, photos. **Directions** hands a `geo:` link to whatever maps or
  navigation app you use (built-in routing is planned for later). **Share** sends the name,
  address and a `geo:` link. **View source listing** opens the original listing.
- My-location button. Location permission is asked only when you tap it.
- Settings: server address and device token, *Test connection*, *Sign out*.
- Connect links: the server's web portal ("Connect a phone") shows an
  `openplaces://connect?server=…&token=…` link and QR code. Opening it on the phone asks
  you to confirm the server's host before anything is saved.
- Updates from your server: when the server offers a newer APK than the installed one, a
  banner offers to download it. The app checks the file's SHA-256 against the server's
  `/config` before handing it to Android's installer.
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
- Permissions: `INTERNET`, `ACCESS_FINE_LOCATION`, `ACCESS_COARSE_LOCATION`,
  `REQUEST_INSTALL_PACKAGES`, nothing else. MapLibre's own network-state and Wi-Fi-state
  permissions are removed from the merged manifest, and the build fails if the APK asks for
  anything else. AndroidX also declares an app-private permission
  (`app.openplaces.DYNAMIC_RECEIVER_NOT_EXPORTED_PERMISSION`) that no other app can hold.

## Building

Only Docker is needed. `build.sh` builds a throwaway image (`docker/Dockerfile`: JDK 17,
Android SDK 35, Gradle 8.11.1) and runs Gradle in it. The Gradle cache lives in
`~/.cache/openplaces-gradle`.

```sh
./build.sh                 # lint, unit tests, signed release APK in dist/
./build.sh --publish DIR   # the same, then copy it to DIR/openplaces.apk + DIR/info.json
./build.sh --debug         # lint, unit tests, debug APK; needs no signing key (for CI)
```

A release build:

1. runs `lintRelease testReleaseUnitTest assembleRelease` (R8 minify and resource
   shrinking are on);
2. copies the APK to `dist/OpenPlaces-<versionName>.apk`;
3. checks that it is signed (`apksigner`) and aligned, and that it asks for exactly the
   four permissions above;
4. writes `dist/info.json`:
   `{"app","versionName","versionCode","size","sha256","certSha256","builtAt"}`.

`--publish DIR` writes both files through a temporary name and `mv`, so a server reading
`DIR` never sees a half-written APK.

Toolchain: AGP 8.7.3, Kotlin 2.0.21 (with the Compose and serialization compiler plugins),
compile/target SDK 35, min SDK 26.

You can also open the folder in Android Studio; it uses its own Gradle and SDK. There is
no Gradle wrapper in the repo.

## Signing key

The first release build makes a signing key in `$OPENPLACES_KEY_DIR` (default
`~/.config/openplaces/keystore`, folder mode 700, files mode 600), **outside the repo**:

- `release.jks`: the key (RSA 3072, valid about 27 years)
- `keystore.properties`: its random password

**Back that folder up.** Android installs an update only if it is signed with the same
key. Lose the key and every phone has to uninstall the app (and lose its settings) to
install a new build. `dist/info.json` records the certificate's SHA-256 so you can check
which key signed a build.

`build.sh --debug` and plain `gradle assembleRelease` without `keystore.properties` never
need the key: the debug build uses a throwaway debug key, and the release build comes out
unsigned.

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
  data/Geo.kt             bbox maths, GeoJSON for the map, geo: links and share text
  data/SettingsStore.kt   app-private SharedPreferences
  ui/MainViewModel.kt     app state; debounced place loading; update download
  ui/PlacesMap.kt         MapLibre MapView in Compose: clustered layers, taps, location
  ui/MainScreen.kt        search bar, chips, results, banners, empty and error states
  ui/PlaceSheet.kt        place details bottom sheet
  ui/SettingsScreen.kt    server, token, test connection, sign out
app/src/test/             JVM unit tests; fixtures in resources/fixtures/ follow docs/API.md
```
