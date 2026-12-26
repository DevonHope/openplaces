# Data for other services

Other programs on the same machine (a home automation, a dashboard, a script) can read what this server knows:
places and businesses of every kind, parks, cities and regions, street addresses, transit, bike lanes, road closures.
They use a port of its own, separate from the website and the app:

- **Only from this machine.** The port is bound to `127.0.0.1`, and the sign-in proxy doesn't know it, so nothing
  from outside gets there.
- **Read only**, with a key for each service.
- **Nothing personal.** People's lists, notes and photos are not in it. Collected places can contain public reviews
  with the names of their authors.

## Get a key

*Admin → Other services on this machine* on the website, or:

```bash
docker compose exec openplaces openplaces service-key "My dashboard"
```

It is shown once. Keep it like a password; removing it on the Admin page ends the access at once.

## Where to call

| From | Address |
|---|---|
| the machine itself | `http://127.0.0.1:6221/v1` |
| a container | put it on this project's network and use `http://openplaces:8082/v1`, see below |

```yaml
services:
  dashboard:
    networks: [default, openplaces]
networks:
  openplaces:
    name: openplaces_default   # <project>_default; the project is the folder's name unless you set one
    external: true
```

A container that can't join it reaches the port when `SERVICE_BIND` in `.env` is the address of Docker's own bridge
(`docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}'`); use that address, then. Don't bind it to the
address of the local network.

Send the key as `Authorization: Bearer ops_…` or `X-Api-Key: ops_…`. Up to 50 requests a second for each key; 429 says
when to go on (`Retry-After`). Errors are `{"error": "in words"}`.

## Examples

```bash
API=http://127.0.0.1:6221/v1; KEY="X-Api-Key: ops_…"

curl -H "$KEY" "$API/places/search?q=coffee&lat=51.5&lon=-0.12"                    # like the search in the app
curl -H "$KEY" "$API/places?in=Springfield&category=parks"                         # every park in a town
curl -H "$KEY" "$API/places?near=51.5,-0.12&radius_km=0.5&category=pharmacies"     # the nearest first
curl -H "$KEY" "$API/places/17"                                                    # one place, everything known
curl -H "$KEY" "$API/areas?q=spring"                                               # cities, towns, regions with their box
curl -H "$KEY" "$API/geocode?q=88+harbour+st"                                      # an address to a point
curl -H "$KEY" "$API/reverse?lat=51.5&lon=-0.12"                                   # and back
```

**For AI agents and in a hurry:** `curl http://127.0.0.1:6221/v1/guide` prints a complete guide, with the right address
in every example ([its source](../server/internal/web/agents.md)). It needs no key.

`/v1/openapi.json` describes all of it for code generators and API clients; it needs no key.

## Lists that are complete

`/places` leaves nothing out, unlike `/places/search`, which returns the best matches. Say where with **one** of
`in` (a name), `bbox` (`west,south,east,north`) or `near` (`lat,lon` with `radius_km` up to 50), or leave it out for
everywhere. Add `category`, `min_rating` or `since` as needed. Each place comes in full.

```python
import json, urllib.parse, urllib.request

def places(**query):
    after = 0
    while after is not None:
        url = "http://127.0.0.1:6221/v1/places?" + urllib.parse.urlencode({**query, "limit": 1000, "after": after})
        with urllib.request.urlopen(urllib.request.Request(url, headers={"X-Api-Key": KEY})) as r:
            page = json.load(r)
        yield from page["places"]
        after = page["after"]

for p in places(**{"in": "Springfield", "category": "parks"}):
    print(p["name"], p["lat"], p["lon"])
```

- `in` uses the best match for the name, returned as `area`; check it when a name is common, and write "Springfield,
  Exampleshire" to be exact. An area is a box, so places just outside a town's border can be among them.
- `near` returns the nearest up to `limit`, with `distanceKm`, and has no further pages.
- `category` takes the everyday kinds from `/categories` or a category as places carry it.
- To keep a copy of everything up to date, use [`/sync`](API.md#get-apiv1syncafterlimit) instead of asking for all of it again.

The other endpoints (`/categories`, `/regions`, `/directions`, `/closures`, `/transit…`, `/bike-lanes…`,
`/meshtastic/nodes`, `/sync`) answer as described in [API.md](API.md), without `/api` in front.

Show the credit from `/stats` where people see the data. The [note on the data](../README.md#where-the-places-come-from) applies to
your services too: don't publish it.
