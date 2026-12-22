package osm

import (
	"cmp"
	"slices"
	"strings"
	"sync"
)

// StreetData is what an extract knows about finding addresses.
type StreetData struct {
	Address  func(Address)
	Street   func(name string, lat, lon float64)       // a few points along each piece
	Crossing func(a, b string, lat, lon float64)       // where two streets meet
	Place    func(name, kind string, lat, lon float64) // town, neighbourhood...
}

// Address is one house number in OpenStreetMap.
type Address struct {
	Number, Street, City, Postcode string
	Lat, Lon                       float64
}

var addressKeys = map[string]bool{"addr:housenumber": true, "highway": true, "place": true}

var streetKinds = map[string]bool{"motorway": true, "trunk": true, "primary": true, "secondary": true, "tertiary": true, "unclassified": true, "residential": true,
	"living_street": true, "pedestrian": true, "road": true} // "service" is mostly car parks and drive-throughs

var placeKinds = map[string]bool{"city": true, "town": true, "village": true, "hamlet": true, "suburb": true, "borough": true, "quarter": true, "neighbourhood": true}

type nodeUse struct {
	node   int64
	street uint32
}

// ReadStreets passes an extract's addresses, streets and crossings to out, one at a
// time. Like Read, it goes over the file several times rather than hold it.
func ReadStreets(path string, box *Box, out StreetData) error {
	inside := func(lat, lon float64) bool { return box == nil || box.contains(lat, lon) }
	address := func(t map[string]string, lat, lon float64) {
		if t["addr:housenumber"] == "" || !inside(lat, lon) {
			return
		}
		street := t["addr:street"]
		if street == "" {
			street = t["addr:place"]
		}
		if street != "" {
			out.Address(Address{t["addr:housenumber"], street, t["addr:city"], t["addr:postcode"], lat, lon})
		}
	}
	var mu sync.Mutex

	// 1. Addresses and towns that are points.
	if _, err := scan(path, readNodes, addressKeys, func(b *block) {
		mu.Lock()
		defer mu.Unlock()
		for i := range b.nodes {
			n := &b.nodes[i]
			if n.tags == nil {
				continue
			}
			address(n.tags, n.lat, n.lon)
			if k := n.tags["place"]; placeKinds[k] && n.tags["name"] != "" && inside(n.lat, n.lon) {
				out.Place(n.tags["name"], k, n.lat, n.lon)
			}
		}
	}); err != nil {
		return err
	}

	// 2. Buildings with an address, and which street uses which node.
	type building struct {
		tags map[string]string
		a, b int64 // two opposite corners; their middle is close enough to the building's
	}
	var buildings []building
	var uses []nodeUse
	names, index := []string{}, map[string]uint32{}
	var points []nodeUse // some points of each street
	if _, err := scan(path, readWays, addressKeys, func(b *block) {
		mu.Lock()
		defer mu.Unlock()
		for i := range b.ways {
			w := &b.ways[i]
			if w.tags == nil || len(w.refs) < 2 {
				continue
			}
			if w.tags["addr:housenumber"] != "" {
				keep := map[string]string{}
				for _, k := range []string{"addr:housenumber", "addr:street", "addr:place", "addr:city", "addr:postcode"} {
					if v := w.tags[k]; v != "" {
						keep[k] = v
					}
				}
				buildings = append(buildings, building{keep, w.refs[0], w.refs[(len(w.refs)-1)/2]})
			}
			name := strings.TrimSpace(w.tags["name"])
			if name == "" || !streetKinds[w.tags["highway"]] {
				continue
			}
			id, ok := index[name]
			if !ok {
				id = uint32(len(names))
				names = append(names, name)
				index[name] = id
			}
			for _, r := range w.refs {
				uses = append(uses, nodeUse{r, id})
			}
			for i := len(w.refs) / 2; i < len(w.refs); i += 40 {
				points = append(points, nodeUse{w.refs[i], id})
			}
		}
	}); err != nil {
		return err
	}

	// 3. Nodes that streets of different names share are crossings.
	order := func(a, b nodeUse) int { return cmp.Or(cmp.Compare(a.node, b.node), cmp.Compare(a.street, b.street)) }
	slices.SortFunc(uses, order)
	uses = slices.Compact(uses)
	crossings := uses[:0]
	for i := 0; i < len(uses); {
		n := i + 1
		for n < len(uses) && uses[n].node == uses[i].node {
			n++
		}
		if n-i > 1 {
			crossings = append(crossings, uses[i:n]...)
		}
		i = n
	}
	need := make([]int64, 0, len(crossings)+len(points)+2*len(buildings))
	for _, l := range [][]nodeUse{crossings, points} {
		for _, u := range l {
			need = append(need, u.node)
		}
	}
	for _, b := range buildings {
		need = append(need, b.a, b.b)
	}
	slices.Sort(need)
	need = slices.Compact(need)

	// 4. Where all those nodes are.
	var found [][]located
	if _, err := scan(path, readNodes, map[string]bool{}, func(b *block) {
		if len(b.nodes) == 0 {
			return
		}
		var got []located
		for i := range b.nodes {
			if _, ok := slices.BinarySearch(need, b.nodes[i].id); ok {
				got = append(got, point{}.locate(b.nodes[i]))
			}
		}
		mu.Lock()
		found = append(found, got)
		mu.Unlock()
	}); err != nil {
		return err
	}
	at := newCoords(found, point{})
	for _, b := range buildings {
		p, ok1 := at.get(b.a)
		q, ok2 := at.get(b.b)
		if ok1 && ok2 {
			address(b.tags, (p.lat+q.lat)/2, (p.lon+q.lon)/2)
		}
	}
	for _, u := range points {
		if p, ok := at.get(u.node); ok && inside(p.lat, p.lon) {
			out.Street(names[u.street], p.lat, p.lon)
		}
	}
	for i := 0; i < len(crossings); {
		n := i + 1
		for n < len(crossings) && crossings[n].node == crossings[i].node {
			n++
		}
		if p, ok := at.get(crossings[i].node); ok && inside(p.lat, p.lon) {
			for j := i; j < n; j++ {
				for k := j + 1; k < n; k++ {
					out.Crossing(names[crossings[j].street], names[crossings[k].street], p.lat, p.lon)
				}
			}
		}
		i = n
	}
	return nil
}
