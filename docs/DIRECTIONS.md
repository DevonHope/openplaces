# Directions: research and recommendation

Researched and tried out in December 2026. Phases 1, 2 and 5 are built, and traffic colours too: [ROUTING.md](ROUTING.md)
says how to run them.

## Decision

| Question | Recommendation |
|---|---|
| Car, bike and walking routes | **Valhalla**, in its own container |
| Public transport | **MOTIS**, in a second, optional container, once GTFS import exists |
| Offline on the phone | **Yes, later:** the same Valhalla, through the `valhalla-mobile` library, with map data made by our server |
| Traffic that works today | **Closures** from the road authority's open data, written into Valhalla while it runs |
| Next step for traffic | **Typical speeds by time of day**, then live speeds where an authority publishes them, then opt-in speeds from our own users |
| Google | **Not as a data source.** A travel time can be read from the public page, but the terms forbid this use and it costs a full page load per route. Offer a button that opens the trip in Google Maps instead |

**What we can't match: arrival times in heavy traffic.** For the city we tested we found no open
source of live speeds. On a Monday at 17:15, Google's page said 43 and 48 minutes for two
cross-city drives. Valhalla, which assumes free-flowing roads, said 26 and 30. The routes are
sensible; the rush-hour times are not. Until we have speeds, the app must say "without traffic".

## Routing engines

Release and commit figures are from each repository on 21 December 2026. All are active. Every
one has images for amd64 and arm64, except pgRouting, whose usual image listed one platform only.

| Engine | Good at | Live speeds and closures | Offline Android | Licence | Latest release; commits in 12 months |
|---|---|---|---|---|---|
| **Valhalla** | car, bike, walk, wheelchair, truck; can also do transit | **Yes, instantly.** A shared file holds one number per road piece | **Yes:** `valhalla-mobile` (MIT, release Nov 2026) | MIT | 3.9.3, Nov 2026; 328 |
| **MOTIS** | transit with walking, cycling and shared vehicles; live delays | Transit delays yes; found none for roads | none found | MIT | 2.11.4, Oct 2026; 444 |
| GraphHopper | car, bike, walk; flexible rules | Not ready-made in the open version; its sample project dates from 2021 | "No longer officially supported" | Apache-2.0 | 11.1, Sep 2026; 326 |
| OSRM | very fast car routes | Yes, but a processing step after each change | none found | BSD-2-Clause | 26.11, Nov 2026; 409 |
| BRouter | bike routes with climbs | none found | Yes, as its own app | MIT | 1.7.11, Dec 2026; 177 |
| openrouteservice | many profiles, reachability areas | none found that is instant | none found | GPL-3.0 | 10.2, Dec 2026; 796 |
| OpenTripPlanner | transit, very complete | Transit delays yes | none found | LGPL-3.0 | 2.10, Sep 2026; 5008 |
| pgRouting | custom analysis inside PostgreSQL | whatever we build ourselves | no | GPL-2.0 | 4.0.3, Nov 2026; 646 |

We would run each engine as a separate program and talk to it over HTTP, so none of these licences
is a problem for our AGPL code. Nothing newer looked mature enough: the new engines we found have
22 stars or fewer.

**Why Valhalla.** It is the only one with all of: changes without a rebuild or restart, matching
of GPS traces and road-authority lines to roads, one data set for all our modes, and a
maintained Android library. It also returns:

- turn instructions, lanes, and spoken and banner text, in over 30 languages, in the format
  navigation libraries such as Ferrostar read;
- alternative routes; ways to avoid tolls, ferries or motorways; hill preference for bikes.

**Why MOTIS and not OpenTripPlanner.** It needs far less memory. OpenTripPlanner's own
documentation speaks of over 10 GB for Finland. We didn't run OpenTripPlanner. Valhalla's own
transit mode can't yet plan by arrival time.

**Closest existing project.** [OpenWebMap](https://github.com/JannikHerter/openwebmap) (AGPL-3.0,
started November 2026) chose the same pair and feeds open traffic data into Valhalla the same way.
Its notes on data quality are worth reading before phase 2.
[OpenConditions](https://github.com/OpenConditions/openconditions) (AGPL-3.0) reads many
authorities' feeds and has an output for Valhalla. It is six months old and mostly one person's work.

## What we tested

Throwaway containers with at most 4 cores and 8 GB of memory, using a city of about 3 million
with its surroundings (103 MB extract) and the whole province around it (1.0 GB).

| | Build time | Peak memory | Result on disk | Memory while serving |
|---|---|---|---|---|
| Valhalla, city, with elevation | 34 s | 2.0 GB | 163 MB + 50 MB elevation | 0.1 GB at start, 0.5 GB after hundreds of routes |
| Valhalla, province, no elevation | 2 min | 4.9 GB | 608 MB | 0.1 GB at start, 0.5 GB after about 100 routes |
| MOTIS, city, 3 transit feeds, 14 days | 25 s | 1.6 GB | 630 MB | 0.3–0.5 GB |
| MOTIS, province streets, same feeds | 48 s | 4.9 GB | 1.0 GB | not measured |
| OSRM, city, car only | 35 s | 1.1 GB | 265 MB | 0.2 GB |
| GraphHopper, city, 3 profiles | 108 s | not measured | 198 MB | 1.9 GB |

Memory while serving includes file cache. We did not build a whole country.

**Speed.** Random city trips in Valhalla: half within 30 ms by car, 52 ms by bike, 28 ms on foot;
95% within 65, 155 and 97 ms. A 1,400 km drive took 94 ms. Bike trips over 500 km are refused by
default. MOTIS answered within 0.8 s.

**Do the routes make sense?** Five of the seven test trips, as distance and time:

| Trip | Valhalla car | OSRM car | GraphHopper car | Valhalla bike | BRouter bike | Valhalla walk | GraphHopper walk |
|---|---|---|---|---|---|---|---|
| Centre → airport | 27.5 km, 26 min | 27.1, 25 | 26.9, 21 | 27.0 km, 95 min | 27.2, 89 | 23.3 km, 281 min | 23.7, 284 |
| Centre → north | 28.4 km, 25 min | 25.5, 27 | 14.5, 22 | 16.0 km, 56 min | 19.8, 70 | 14.2 km, 174 min | 14.3, 171 |
| West park → east side | 12.0 km, 21 min | 12.0, 20 | 12.0, 15 | 11.5 km, 40 min | 10.8, 31 | 9.6 km, 114 min | 9.6, 115 |
| East suburb → university | 24.5 km, 30 min | 24.0, 28 | 21.9, 26 | 23.0 km, 77 min | 23.1, 68 | 21.0 km, 248 min | 20.7, 248 |
| North-west → beach | 33.5 km, 34 min | 28.8, 32 | 22.5, 28 | 22.6 km, 75 min | 22.2, 60 | 20.8 km, 244 min | 20.7, 249 |

- Walking agrees within 2%.
- Car distances differ where a longer motorway trip saves only a minute or two. This is where real
  speeds matter most.
- To an island, Valhalla correctly took the passenger ferry on foot, but found no route by bike.
- Avoiding tolls worked: 47 km with a toll road became 62 km without. Changing the hill preference
  changed nothing on the one bike trip we tried.
- Wheelchair mode gave the same distance as walking, only slower. It depends on how well OSM
  records kerbs and surfaces; don't promise step-free routes.

**Transit.** MOTIS read three public GTFS feeds and one live-delay feed; 2,225 of 2,227 live updates
matched. Centre to airport came out as 44 minutes with the express train, centre to north as 34
minutes by subway. Wheelchair mode changed the stops and walks. It found nothing for the ferry
trip, and no wheelchair trip for one pair.

**Changing traffic in a running Valhalla.** We wrote into its traffic file while it served; no restart:

| Centre → airport, leaving now | Route |
|---|---|
| Normal | motorway, 26.8 min |
| Motorway at 60 km/h | motorway, 30.1 min |
| Motorway at 15 km/h | parallel road, 38.6 min |
| Motorway closed | a different motorway, 46 km, 39.5 min |
| Reset | as at first |

The request must say "leave now". Without a departure time, Valhalla ignores this file.

**The city's real closures.** Of 163 full closures listed, 147 matched a road with the same name in
OSM, 9 matched a road with another name or none, 6 had no usable line and 1 matched nothing. At that moment 112 were in
force, on 465 road pieces. Writing them took under a millisecond. We then routed straight across 64
of them: 40 routes changed. We checked again with the finished code: of 89 trips, 55 were led around the
closure, 34 would not have used that road anyway, and none ran through a closure. The one destination we tried inside a closed street stayed reachable.

## Live traffic: the sources

"Into the router" means a speed or closure per road. "Map only" means coloured lines to look at.

| Source | Covers | Fresh | May we use it? | Into the router? |
|---|---|---|---|---|
| **City road restrictions** (tested) | the live area's city streets | newest change 9 min old | Yes. No key; other data in that city's catalogue is under its open licence, confirm this feed's | **Closures yes, speeds no** |
| **Provincial 511** | highways in the live area: events, works, road conditions, cameras | not tested | Needs a free account and key; 10 calls a minute. Check its terms | Closures and events. No speeds documented |
| **US work zones (WZDx)** | US roads; the federal list has 45 feeds, 29 without a key | varies | per state | Closures |
| **National open data** | Netherlands: 20,770 sites. Finland: 520 stations. Also Flanders, France, Norway, Sweden | about a minute in the two we tried | Yes, open licences; some need a free key | **Speeds yes** |
| **German motorways** | works and closures: 14 closures on one motorway when tried | not checked | No key, but no clear licence | Closures |
| **US city speed feeds** | New York (125 road links), Chicago | **stale:** 10 days and 8 months old | open data | Not at present |
| **TomTom, owner's key** | worldwide speeds and incidents | "real-time" | 200,000 tiles and 20,000 road queries free a month. No caching to serve several users, no derived data. Only for apps with "asset management", and not for navigation | No |
| **HERE, owner's key** | worldwide speeds and incidents | not checked | 30,000 free pictures or 5,000 free speed requests a month. The terms of November 2026 allow combining it with other data, for display and for routes, with credit; one request may not serve several users | **Map** (built). Speeds: open question, since one answer would serve everybody |
| **Mapbox** | worldwide speeds | last 15 minutes | Speed data needs a sales contract. 100,000 free direction requests a month | No |
| **Azure Maps** | worldwide | not checked | 1,000 free requests a month: too few. Terms not checked | No |
| **Bing Maps** | – | – | Free accounts ended June 2025 | No |
| **Waze for Cities** | speeds, jams, reports | every 2 minutes | Only public agencies and road operators | No |
| **Waze live map** | the same | live | Blocked for programs. Libraries get in by posing as a browser, and keep breaking | No |
| **Google** | the best everywhere | live | **No**, see below | No |
| **OpenTraffic** | – | – | Abandoned: last changes in 2018 and 2022 | No |
| **Transit vehicles** | main roads with buses: 1,726 vehicles, typically 30 s old | live | Same feed we need for transit | An experiment: buses stop a lot, and half reported 0 km/h |
| **Traffic cameras** | selected spots | about 2 min | per authority | Map only |
| **Our own users** | where they drive | live | Yes, with consent | Yes, but too few drivers for real live traffic |

**In the live area right now: 0 road segments with open live speeds, 112 full closures in force,**
and 1,085 current entries in all, most of them partial works. The province lists a
highway-speed data set but marks it unavailable. The same city also publishes traffic counts with
average speeds at 14,461 places, 2,487 of them counted since 2023: not live, but useful for typical speeds.

### Google

We opened three ordinary public pages, without signing in, and got no CAPTCHA.

- **Travel times can be read.** The directions page shows time, distance and road names for each
  option, already adjusted for traffic. It has no speed per road, so it can't feed our router.
- **It is heavy and fragile.** One route meant 340–460 requests, 4.5 MB and about 10 seconds in a
  full browser. The scraper we use for places has no directions, and we found no maintained open-source
  project that does. One layout change breaks it.
- **Traffic colours are pictures.** Turning them into speeds would mean guessing from pixels,
  in four rough steps, across many tiles.
- **The terms forbid it, plainly.** The Google Maps terms (January 2026) rule out using Google Maps
  to "create or augment any other mapping-related dataset (including a mapping or navigation
  dataset…)" for a similar service, mass downloading, and using "any part of Google Maps with other
  people's products or services for or in connection with real-time navigation".
- **The paid API doesn't solve it.** Its terms forbid use "with or near a non-Google Map" and
  rebuilding Google Maps features. Traffic-aware routes also cost money beyond a free allowance.

This goes further than collecting places, which already breaches Google's terms (see the README).
It names our exact use, would send where people travel to Google from the server, and could
get the address blocked that place collection depends on. This is our reading, not legal advice.

**Instead:** an "Open in Google Maps" button passes the trip to the user's own app or browser.

## How it would fit in

```
web map / app ──► openplaces ──► openplaces-routing  (Valhalla)
                      │      └─► openplaces-transit  (MOTIS, optional)
                      └─ traffic: open feeds ─► match to roads ─► shared traffic file
```

**Containers.** Both are optional Compose profiles with pinned images. They have no published port
and only `openplaces` can reach them. Suggested limits for one city: 1 GB each while serving; for a
province, builds need up to 6 GB for a few minutes. Without the routing container, the
Directions button hands over to the phone's navigation app, as today.

**Building the data.** From the same extract as `osm-import` (branch `feature-osm`):

1. That command deletes the extract after import; it would keep it for the routing build instead.
2. A one-off build container writes a new folder. A few fixed test routes must work.
3. The router switches to the new folder and restarts, which takes seconds. The old one is deleted.
4. The monthly `osm-refresh` starts this when the extract has changed.

Road ids change with every build, so closures must be matched again right after. Several
overlapping extracts must be merged first. MOTIS is rebuilt when a transit feed changes, at most daily.

**Closures and speeds.** A `traffic` package in our server reads each feed, keeps what is in force
now, matches it to roads with Valhalla, and writes the shared file. Rules:

- Close a road only when the entry says fully closed, the time fits **and** the road name agrees. Anything
  else is only drawn on the map.
- Close both directions only when the feed says so. Closures over a year old count as "avoid", not "closed".
- These authorities offer nothing but polling. So the server asks once for everybody, only while somebody uses
  directions or the layer, no faster than the feed changes, and backs off on errors. Changes
  go to clients over `/events`.
- When a feed stops updating, its closures are removed after a set time.
- Each feed is a small reader for one format, so other self-hosters can add theirs.

**API**, under `/api/v1` and `/web/api/v1`:

| Request | Answer |
|---|---|
| `POST /directions` with start, end, stops, `mode` (car, bike, walk, transit), leave or arrive time, what to avoid, language | up to 3 routes: line, distance, time, steps, lanes, climbs, closures avoided, and whether the time includes traffic |
| `GET /traffic/closures?bbox=` | closures and works to draw |
| event `traffic` on `/events` | what changed, and where |

Trips are sent in the request body, limited in length and number, and never logged or stored.

**Web:** a Directions button on a place and in search, start and end fields, four mode tabs, up to
three routes on the map, a step list, avoid options, and a closures layer. No voice navigation.

**Android:** the same preview first. Then turn-by-turn with
[Ferrostar](https://github.com/stadiamaps/ferrostar), which reads Valhalla's answers and shows them
on MapLibre: voice, lanes, rerouting. Its licence is BSD, which suits us. Navigation needs background location.

**Offline.** Our server would offer its road data as a download next to a region. The test city is
70 MB compressed (163 MB on the phone), the province 250 MB (608 MB). The library adds about 33 MB
to the app download for modern phones. Phone and server must use matching Valhalla versions. We
have not run it on a phone. Offline routes have no traffic and no transit.

## Phases

| | What | Effort |
|---|---|---|
| 1 | Valhalla container, data build and refresh, `POST /directions`, web preview for car, bike, walk | medium |
| 2 | Closures from the city feed into routes and onto the map; provincial feed once there is a key | medium |
| 3 | Android preview | small to medium |
| 4 | Typical speeds by time of day, from open counts; label them "usual traffic" | medium, result uncertain |
| 5 | Transit with MOTIS and live delays, on top of GTFS import | medium (the import itself is large) |
| 6 | Turn-by-turn on Android | large |
| 7 | Offline routes | medium, after a trial on a real phone |
| 8 | Opt-in speeds from users | large; only worth it with many drivers |

For phase 8: off by default, only while navigating, the first and last few hundred metres cut off,
matched on the phone, sent as "this road, this speed" without a user name, and shown only when several
people agree. On a small server a single driver is still recognisable, so it must say so.

## Risks

- **Wrong arrival times** are the biggest one. Say "without traffic" clearly.
- **A wrong closure** sends people on a detour; a missing one sends them into a barrier. Show the
  source and time of each.
- **Safety:** OSM can lack turn bans, heights or steps. Show a short notice before navigation.
- **Mixed licences:** routes come from OSM, so credit it (ODbL). Credit every feed too.

## For the owner to decide

1. Go ahead with Valhalla first and MOTIS second?
2. Accept car times without live traffic, clearly labelled?
3. Agree that Google is a hand-over button and not a source?
4. Register for the provincial 511 key? It needs an account in the owner's name.
5. Which area should the first build cover: the city, or the whole province?
6. Want live traffic colours on the map? That needs a HERE key. They would not change our routes or times.

Decided in December 2026: yes to 1 to 3 and 6; the whole province; transit next.

## Sources

[Valhalla](https://github.com/valhalla/valhalla) and its
[traffic notes](https://github.com/valhalla/valhalla/blob/master/docs/docs/concepts/historical-traffic.md) ·
[valhalla-mobile](https://github.com/Rallista/valhalla-mobile) ·
[MOTIS](https://github.com/motis-project/motis) ·
[GraphHopper](https://github.com/graphhopper/graphhopper) ·
[OSRM traffic](https://github.com/Project-OSRM/osrm-backend/wiki/Traffic) ·
[BRouter](https://github.com/abrensch/brouter) ·
[openrouteservice](https://github.com/GIScience/openrouteservice) ·
[OpenTripPlanner](https://github.com/opentripplanner/OpenTripPlanner) ·
[pgRouting](https://github.com/pgRouting/pgrouting) ·
[Google Maps terms](https://www.google.com/help/terms_maps/) ·
[Google Maps Platform terms](https://cloud.google.com/maps-platform/terms) ·
[TomTom terms](https://docs.tomtom.com/legal/terms-and-conditions) and [prices](https://docs.tomtom.com/pricing) ·
[HERE terms](https://legal.here.com/terms/here-platform) and [prices](https://www.here.com/get-started/pricing) ·
[Mapbox traffic data](https://docs.mapbox.com/data/traffic/guides/) and [prices](https://www.mapbox.com/pricing) ·
[Azure Maps prices](https://azure.microsoft.com/en-us/pricing/details/azure-maps/) ·
[Waze data feed](https://support.google.com/waze/partners/answer/10618035) ·
[NDW, Netherlands](https://opendata.ndw.nu/) ·
[Digitraffic, Finland](https://www.digitraffic.fi/en/) ·
[WZDx](https://github.com/usdot-jpo-ode/wzdx)
