# Street addresses

With address lists imported, the search finds house numbers, streets, crossings ("Mill Lane and Harbour
St"), postcodes and towns, directions start and end at addresses, and a click on an empty spot of the
map shows its address. Everything is answered by this server.

## Import

Two commands give a good result: an official list for the house numbers, and an OpenStreetMap extract
for streets, crossings, neighbourhoods and what the list lacks. Take the area your directions cover.

```bash
docker compose exec openplaces openplaces addresses add -osm https://download.geofabrik.de/europe/luxembourg-latest.osm.pbf osm
docker compose exec openplaces openplaces addresses add -list <URL or file> -format <format> <ID>
docker compose exec openplaces openplaces addresses list
```

The last word is a short name of your own; adding the same one again replaces the source. `list` shows
what each source contributed, and how many addresses each municipality has. The running server moves
to the new addresses by itself. Files go into the data folder, with their path in the container (`/data/list.csv`).

| Option | Meaning |
|---|---|
| `-bbox W,S,E,N` | only this rectangle |
| `-format csv` | any table with one address per row, plain or in a `.gz` or `.zip`. Needs `-columns`, `-name` and `-credit` |
| `-format openaddresses` | the CSV or GeoJSON files of [OpenAddresses](https://openaddresses.io). Needs `-name` and `-credit` |
| `-format nar` | the National Address Register of Statistics Canada, as one file |
| `-columns` | which column holds what, see below |
| `-where COLUMN=VALUE` | only these rows, for example one province of a country |
| `-city`, `-region` | for a list that doesn't say them. The region is a short code, such as `EX` |
| `-name`, `-credit`, `-licence URL` | who the list is from, and the credit its licence asks for. Shown with every address |

### Columns of a CSV

```bash
openplaces addresses add -list https://data.example.org/address-points.csv \
  -columns "number=LO_NUM,suffix=LO_SUF,numberto=HI_NUM,street=STREET+TYPE+DIR,locality=TOWN,lat=Y,lon=X" \
  -city Springfield -region EX -name "City of Springfield" -credit "© City of Springfield, open licence" \
  -licence https://data.example.org/licence city
```

`number`, `street` and a position are needed: `lat` and `lon` in degrees, or `geometry` with a GeoJSON or WKT
point. `street` can be put together from several columns with `+`. The others are `suffix` (the A of 12A),
`numberto` and `suffixto` (the end of a range), `locality` (what people call the town), `city` (the
municipality), `region` and `postcode`.

### Where to find lists

- **Your city's or region's open data portal:** look for "address points". These are the most exact and the freshest.
- **[OpenAddresses](https://openaddresses.io)** collects such lists from the whole world. Its
  [source files](https://github.com/openaddresses/openaddresses/tree/master/sources) link to each publisher and licence.
- **Canada:** the [National Address Register](https://www150.statcan.gc.ca/n1/en/catalogue/46260002) has 17 million
  addresses. OpenAddresses offers it as one file; the current link is `data` in its
  [countrywide.json](https://github.com/openaddresses/openaddresses/blob/master/sources/ca/countrywide.json). Add
  `-format nar -where MAIL_PROV_ABVN=XX` for one province. The zip on the register's own page has it in
  parts, which this command doesn't read.

Read the licence of a list before you add it.

## Refresh

The server does this by itself once a month, at night; the *Admin* page shows it and can start it. By hand:

```bash
docker compose exec openplaces openplaces addresses refresh
```

It asks each publisher whether the file changed, downloads only what did, and then puts the lists together
again. The old addresses answer until the new ones are complete. A list
that shrank to less than half is taken for damaged and not used. A list with a dated address, like the
register's, has to be added again with the new one.

## Size

| | A province: 6.2 million rows of a register, a city's own list, a 1 GB extract | A country: 17 million rows |
|---|---|---|
| Addresses | 4.9 million on 188,000 streets | 11.7 million on 470,000 streets |
| Import after the downloads | 2.5 minutes | 3 minutes |
| Memory for the import | 1 GB | 1.8 GB |
| Disk, with what a refresh needs | 210 MB | 460 MB |
| Memory of the server | 100 MB more | 200 MB more |

A search takes a few milliseconds. While importing, leave room for the downloads and about 1 GB for sorting.

## How the lists are combined

- The smallest official list counts most, as the most local one, then larger ones, then OpenStreetMap.
  Where two know a house, the first one's position and spelling are used and the others fill in what is
  missing, such as the postcode.
- A position known only for the block gives way to one of the building, whoever has it.
- Different spellings are one street: "Example Street West" and "EXAMPLE ST W", "Highway 7" and "7 HWY",
  "Fifth Avenue" and "5th Ave", "rue Principale" and "Principale St".

## What a result means

- **A house that isn't listed** is placed between its neighbours on the same side of the street, or next to the
  nearest one, and the result says so. Without a neighbour in reach, you get the street.
- **Units** are repeated as typed. The lists' units are not kept, so nobody checks that yours exists.
- **"1204-88 Harbour St"** is unit 1204 at number 88, unless only the other reading fits.
- **An exact match far away comes before a near miss close by.** Both are listed.

## Privacy

What people look up is neither stored nor logged by this server, and it is not sent anywhere: a text that
reads like an address is not searched live at the listings' source either. The sign-in proxy in
`compose.yaml` leaves addresses of requests out of its log for the same reason. Your reverse proxy probably
writes them to its access log; turn that off for `/web/api/` and `/api/` if you mind.

## Licences

Every source is credited in the search results and on the panel of an address. OpenStreetMap's part is under the
[ODbL](https://opendatacommons.org/licenses/odbl/): if you pass the address file on, that licence covers it. Keep it to
your server, or build a file without `-osm` for passing on.
