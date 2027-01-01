# Public transit

The *Public transit* layer shows lines, stops, departures, delays, notices and vehicles on their
way. It needs timetables, which you choose once. Agencies publish them as GTFS zips; the
[Mobility Database](https://mobilitydatabase.org/) lists some 3,000 of them.

## Choose

```bash
docker compose exec openplaces openplaces transit list
```

This lists what the server has, and what the catalogue has for its area (the imported OpenStreetMap areas,
or else where its places are), the most local first. The percentage is how much of a feed's own area
lies in yours, so long-distance buses and trains come last. Then:

```bash
docker compose exec openplaces openplaces transit add mdb-123 mdb-456
```

The running server shows them at once, after a reload of the map. No restart.

| Option of `add` | Meaning |
|---|---|
| `-routes 1,2,4` | only these routes, by number or id. For agencies that publish one timetable with everything and another, with live data, for a part |
| `-routes=-99,-X` | all but these |
| `-gtfs URL|FILE -name NAME ID` | one that is not in the catalogue, or that you got after signing up. Put a file into the data folder and give its path in the container, such as `/data/feed.zip`. ID is a short name of your own |
| `-realtime URL,URL ID` | its GTFS-Realtime addresses, instead of those the catalogue knows. Name all you want: trips, vehicles and notices often have one each, and two sources of notices go together |

Adding a feed again changes its options. `transit remove ID` deletes it. Timetables that need a key can't be added.

## Live data

The catalogue misses some live data. Look on the agency's or the city's open data pages, and give what you find with
`-realtime`. Then see what it is good for:

```bash
docker compose exec openplaces openplaces transit check mdb-123
```

This asks every live address once. "300 trips, 298 of them in the timetable" is good. "0 of them" means that the live data
belongs to another timetable of the agency, or that the timetable here has ended.

**With a key.** Write `{name}` where the key goes, as in `https://example.org/trips?key={example_key}`. The
server puts in the key of that name, which an admin enters on the *Admin* page, each time it asks, so the key is in no command and no log. Without the
key the times are the planned ones; `transit list` says which key is missing.

**Right times under wrong names.** Some metros tell well when each train reaches which platform, but not which planned
trip it makes: `transit check` finds few trips, or trains seem hours early. Put `#by-time` at the end of
that address. The server then

- gives each train the planned trip it is closest to, keeping their order, at most 20 minutes away;
- drops planned trips that no train makes, and adds trains that no trip explains;
- shows the expected times, but not how late a train is, because nobody knows;
- ignores times that have passed, and bridges answers without any trains for up to five minutes;
- estimates where each train is between two stops, from when it is due. Such signs are dashed on the map.

The trip planner gets the same.

## Keep fresh

Timetables end, some after two weeks, so the server looks for new ones every night at 5 (on the clock of `TZ`
in `.env`). The *Admin* page shows how it went and can start it at once; so can
`docker compose exec openplaces openplaces transit refresh`. The trip planner follows by itself.

It asks each publisher at most once a day, and downloads only what changed. A feed that fails stays as it
was, and the command ends with an error; the server tries again after 3 hours, then after 6, 12 and 24. Commands that
change timetables wait for each other. Agencies publish the next period's timetable some days before it
starts; it waits in the feed's folder until its first day, and the running one stays in use. When a
publisher's file is gone, the Mobility Database's copy is used. When a timetable has ended and no new one
is out, its lines stay on the map and its stops say so.

## Size

Nine feeds of a city of six million with its surroundings, 12 million stop times in all, took under
a minute with their downloads, 270 MB of memory, and 43 MB on disk plus 210 MB for the zips. Limits: 1 GB for a zip,
60 million stop times, 3 million trips.

## Files

In the data folder, `transit/<feed>/gtfs.zip` is the timetable as published. The `.db` files next to them are made
from the zips. `trips/` belongs to the trip planner: `input/` says which zips and routes it is to use. No backup needed: `transit refresh -force` makes everything again.

## What it can't do

- Flexible and on-demand services have no fixed stops and are left out.
- `stop_headsign`, transfers and fares are not read.
- Live vehicles whose trip and route the timetable doesn't know are not shown.
- Courses are laid along streets to within some 15 to 20 m, so at the highest zooms a line can run beside its road.

## Licences

Every feed has its publisher's own terms; `transit list` and the layer's *timetables* link to them where the
catalogue knows them. Read them before you add one: some ask for a certain credit. The
catalogue itself is CC0.
