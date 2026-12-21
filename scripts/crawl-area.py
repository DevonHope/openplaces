#!/usr/bin/env python3
"""Slowly collect every place in an area with google-maps-scraper (fast mode).

  scripts/crawl-area.py DIR [--pause 60] [--status] [--max-runs N]

DIR (inside the server's data folder, e.g. data/crawls/my-city) must hold:
  area.geojson   the area's outline (Polygon or MultiPolygon)
  queries.txt    one search per line
Results go to DIR/out/*.json and are imported after every run. Progress is kept
in DIR/state.db, so the crawl can be stopped and started at any time.

One search returns at most ~60 places, so the area is covered with 4 km cells and
a search that comes back full is repeated on the cell's four quarters, down to
500 m. Runs are small, one request at a time, with a random pause in between;
failed or empty runs back off, and the crawl gives up (exit 3) after 10 in a row.

Environment: SCRAPER_NETWORK_MODE (e.g. container:gluetun; default bridge),
OPENPLACES_CONTAINER (default openplaces).
"""
import argparse, json, math, os, random, signal, sqlite3, subprocess, sys, time
from pathlib import Path

IMAGE = "gosom/google-maps-scraper:v1.32.0"
NETWORK = os.environ.get("SCRAPER_NETWORK_MODE", "bridge")
SERVER = os.environ.get("OPENPLACES_CONTAINER", "openplaces")
SCRAPER = "openplaces-crawl"
ZOOM = {4000: 14, 2000: 15, 1000: 16, 500: 17}  # viewport roughly equals the cell
BATCH, DEPTH, FULL = 12, 3, 40  # the distance filter trims a full answer (60) a little


def log(msg):
    print(msg, flush=True)


def rings(geojson):
    g = geojson
    if g["type"] == "FeatureCollection":
        g = g["features"][0]
    g = g.get("geometry", g)
    return [p[0] for p in ([g["coordinates"]] if g["type"] == "Polygon" else g["coordinates"])]


def inside(lat, lon, polys):
    for ring in polys:
        hit = False
        for (x1, y1), (x2, y2) in zip(ring, ring[1:] + ring[:1]):
            if (y1 > lat) != (y2 > lat) and lon < (x2 - x1) * (lat - y1) / (y2 - y1) + x1:
                hit = not hit
        if hit:
            return True
    return False


def half(size, lat):
    """Half a cell's height and width in degrees."""
    return size / 2 / 111320, size / 2 / (111320 * math.cos(math.radians(lat)))


def touches(lat, lon, size, polys):
    dy, dx = half(size, lat)
    if any(inside(lat + i * dy / 4, lon + j * dx / 4, polys) for i in range(-4, 5) for j in range(-4, 5)):
        return True
    return any(abs(y - lat) <= dy and abs(x - lon) <= dx for r in polys for x, y in r)


def open_state(d, polys, queries):
    db = sqlite3.connect(d / "state.db")
    db.execute("""CREATE TABLE IF NOT EXISTS tasks (lat REAL, lon REAL, size INT, query TEXT,
        done INT DEFAULT 0, tries INT DEFAULT 0, found INT, PRIMARY KEY (lat, lon, size, query))""")
    lats = [y for r in polys for _, y in r]
    lons = [x for r in polys for x, _ in r]
    dy, dx = half(4000, sum(lats) / len(lats))
    lat = min(lats) + dy
    while lat - dy < max(lats):
        lon = min(lons) + dx
        while lon - dx < max(lons):
            if touches(lat, lon, 4000, polys):
                db.executemany("INSERT OR IGNORE INTO tasks(lat,lon,size,query) VALUES (?,?,4000,?)",
                               [(round(lat, 5), round(lon, 5), q) for q in queries])
            lon += 2 * dx
        lat += 2 * dy
    db.commit()
    return db


def status(db):
    done, total, found = db.execute("SELECT sum(done), count(*), sum(found) FROM tasks").fetchone()
    return f"{done}/{total} searches done ({100 * done / total:.1f}%; grows as busy cells split), {found or 0} results"


def scrape(d, lat, lon, size, queries):
    """Returns {query: [places]} or None if the run failed."""
    qfile, name = d / "batch.txt", f"{int(time.time())}-{size}"
    qfile.write_text("".join(f"{q} #!#{i}\n" for i, q in enumerate(queries)))
    cmd = ["docker", "run", "--rm", "--name", SCRAPER, "--network", NETWORK, "-v", f"{qfile}:/q.txt:ro", IMAGE,
           "-input", "/q.txt", "-json", "-fast-mode", "-geo", f"{lat},{lon}", "-zoom", str(ZOOM[size]),
           "-radius", str(size * 2), "-depth", str(DEPTH), "-c", "1", "-lang", "en", "-exit-on-inactivity", "1m"]
    try:
        r = subprocess.run(cmd, capture_output=True, text=True, timeout=600)
        if r.returncode:
            log(f"scraper exit {r.returncode}: {r.stderr.strip()[-300:]}")
            return None
        rows = []
        for line in r.stdout.splitlines():
            if line.strip():
                v = json.loads(line)
                rows += v if isinstance(v, list) else [v] if v else []
    except (subprocess.TimeoutExpired, json.JSONDecodeError) as e:
        log(f"scraper failed: {type(e).__name__}")
        return None
    finally:
        subprocess.run(["docker", "rm", "-f", SCRAPER], capture_output=True)
    if not rows:
        return None
    tmp = d / "out" / f"{name}.part"
    tmp.write_text(json.dumps(rows, ensure_ascii=False) + "\n")
    tmp.rename(tmp.with_suffix(".json"))
    by = {q: [] for q in queries}
    for p in rows:
        i = str(p.get("input_id", ""))
        if i.isdigit() and int(i) < len(queries):
            by[queries[int(i)]].append(p)
    return by


def import_new(d):
    r = subprocess.run(["docker", "exec", SERVER, "openplaces", "import-dir", f"/data/crawls/{d.name}/out"],
                       capture_output=True, text=True)
    if r.returncode:  # files stay in out/ and are picked up by the next import
        log(f"import failed, will retry: {r.stderr.strip()[-300:]}")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("dir", type=Path)
    ap.add_argument("--pause", type=float, default=60, help="average seconds between runs")
    ap.add_argument("--max-runs", type=int, default=0)
    ap.add_argument("--status", action="store_true")
    a = ap.parse_args()
    d = a.dir.resolve()
    if a.status:
        print(status(sqlite3.connect(f"file:{d}/state.db?mode=ro", uri=True)))
        return
    (d / "out").mkdir(exist_ok=True)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    polys = rings(json.loads((d / "area.geojson").read_text()))
    queries = list(dict.fromkeys(q.strip() for q in (d / "queries.txt").read_text().splitlines() if q.strip()))
    db = open_state(d, polys, queries)
    log(f"start: {status(db)}")
    failures = runs = 0
    while not a.max_runs or runs < a.max_runs:
        # Coarse cells first, so the whole area gets basic coverage early.
        cell = db.execute("SELECT lat,lon,size FROM tasks WHERE done=0 ORDER BY size DESC, tries, lat, lon LIMIT 1").fetchone()
        if not cell:
            log(f"finished: {status(db)}")
            return
        lat, lon, size = cell
        batch = [q for q, in db.execute("SELECT query FROM tasks WHERE done=0 AND lat=? AND lon=? AND size=? ORDER BY tries, rowid LIMIT ?",
                                        (*cell, BATCH))]
        got = scrape(d, lat, lon, size, batch)
        runs += 1
        if got is None:
            failures += 1
            db.executemany("UPDATE tasks SET tries=tries+1 WHERE lat=? AND lon=? AND size=? AND query=?", [(*cell, q) for q in batch])
            db.commit()
            if failures >= 10:
                log("10 failed or empty runs in a row: probably blocked. Stopping; start again later to continue.")
                sys.exit(3)
            wait = min(7200, 300 * 2 ** (failures - 1))
            log(f"failed or empty run {failures}; waiting {wait} s")
            time.sleep(wait)
            continue
        failures = 0
        dy, dx = half(size, lat)
        for q, places in got.items():
            here = sum(abs(p.get("latitude", 0) - lat) <= dy and abs(p.get("longitude", 0) - lon) <= dx for p in places)
            # Full, and not just spilling over from outside the cell: probably more here, so look closer.
            if len(places) >= FULL and here >= 0.25 * len(places) and size // 2 in ZOOM:
                for sy in (-1, 1):
                    for sx in (-1, 1):
                        c = (round(lat + sy * dy / 2, 5), round(lon + sx * dx / 2, 5), size // 2)
                        if touches(*c, polys):
                            db.execute("INSERT OR IGNORE INTO tasks(lat,lon,size,query) VALUES (?,?,?,?)", (*c, q))
            db.execute("UPDATE tasks SET done=1, found=? WHERE lat=? AND lon=? AND size=? AND query=?", (len(places), *cell, q))
        db.commit()
        import_new(d)
        log(f"{size} m cell {lat},{lon}: {sum(map(len, got.values()))} results from {len(batch)} searches; {status(db)}")
        time.sleep(random.uniform(0.5, 1.5) * a.pause)


if __name__ == "__main__":
    main()
