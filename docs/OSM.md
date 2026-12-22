# Places from OpenStreetMap

OpenStreetMap (OSM) brings the *Bike lanes* layer ([how they are told apart](LAYERS.md#bike-lanes)),
and does two things for the places on the map:

- **It confirms them.** A listed place that OSM knows too says so, with a link. What the listing
  lacks (website, phone, hours, wheelchair access, cuisine) is filled in from OSM. Where the two
  disagree, the listing's value stays and OSM's is shown next to it.
- **It fills gaps.** Shops, offices, government, health care, schools, parks, playgrounds, lakes,
  rivers, public toilets and more that are only in OSM become places of their own.

## Import

```bash
docker compose exec openplaces openplaces osm-import -name "My city" -extract <URL or file>
```

| Option | Meaning |
|---|---|
| `-name` | what to call the area; importing the same name again replaces it |
| `-extract` | an `.osm.pbf` file, or its `https://` address |
| `-bbox W,S,E,N` | only this rectangle. Default: the whole extract, up to 3° wide and high |
| `-area FILE.geojson` | only inside this outline |

Where to get an extract:

- [BBBike](https://download.bbbike.org/osm/bbbike/) has over 200 cities with their
  surroundings, about 100 MB each, renewed weekly. The simplest choice.
- [Geofabrik](https://download.geofabrik.de) has every country and many provinces, renewed
  daily. Take the smallest one around your city, with `-bbox` or `-area`.

An extract is one download from a server made for it. Asking the public Overpass servers for a
whole city would mean hundreds of heavy queries, against their usage policy.

The server keeps running during an import. A city with 66,000 OSM places takes about 2 minutes
after the download, 1 GB of memory and 70 MB in the database. A downloaded extract is deleted
afterwards; leave room for it in the data folder.

## Refresh

```bash
docker compose exec -T openplaces openplaces osm-refresh
```

This updates the places and bike lanes of every imported area, and does nothing if the extract has not
changed. An area imported before there were bike lanes gets them at the next refresh, in seconds. Once a month
is plenty, and the server does it by itself; the *Admin* page can start it at once. New listed places are compared with OSM the moment they
are collected, no refresh needed.

Only one import or refresh works at a time; a second one waits. An area that fails keeps what it had, the others
go on, and the command ends with an error.

If a new extract has less than half the places of the last import, it is taken for damaged and
nothing changes. An interrupted import is completed by running it again.

## When are two places the same?

A wrong match is worse than none, so all of these must hold:

- they are the same kind of thing (a shop inside a mall is not the mall, an ATM not the bank);
- the names say the same, apart from accents, abbreviations, one-letter slips, words like
  "Restaurant", and an added branch ("Bella" and "Bella Town Centre"). All of a feature's names
  count, so either language of a bilingual name will do;
- they are close: up to 150 m for the same name (250 m with the same phone number), less the
  more the names differ. For parks and buildings the distance counts from their outline;
- each is the other's best match, clearly ahead of the next one.

What looks alike but fails this, such as two branches in one mall, is held back: it is neither linked nor
shown as a second place. The result does not depend on which side came first. An OSM place keeps its
id for good; if a listing for it turns up later, the id leads to that listing.

## Data and licence

OSM data is © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright) under the
[Open Database License](https://opendatacommons.org/licenses/odbl/). It is stored apart, in the
`osm_*` tables: places with object id, tags and date of the last edit, bike lanes with way id, class and shape. Rows in `places` with source
`osm` are derived from there. Scraped records are never changed. If you pass the database on, the OSM part stays under
the ODbL; do not mix scraped data into it, and never copy scraped data into OpenStreetMap.
