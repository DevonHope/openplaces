package web

import (
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Look is one way to draw the base map. Clients load the style, and lay the relief under
// its roads and names, or the imagery under its names.
type Look struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	StyleURL string  `json:"styleUrl"`
	Dark     bool    `json:"dark"` // needs light text
	Relief   *Tiles  `json:"relief,omitempty"`
	Imagery  []Tiles `json:"imagery,omitempty"` // later ones on top
}

// Tiles is a source of map pictures on somebody else's server.
type Tiles struct {
	URL     string     `json:"tiles"` // with {z}, {x} and {y}
	Size    int        `json:"tileSize"`
	MaxZoom int        `json:"maxZoom"`
	Bounds  *[]float64 `json:"bounds,omitempty"`
	Credit  string     `json:"credit"`
}

const (
	defaultStyle = "https://tiles.openfreemap.org/styles/liberty"
	// Heights as pictures ("terrarium" encoding), worldwide to zoom 12.
	defaultRelief = "https://tiles.mapterhorn.com/{z}/{x}/{y}.webp | © Mapterhorn | 12"
	// The one global edition that may be used for anything (CC BY 4.0). A pixel is 10 m.
	defaultImagery = "https://tiles.maps.eox.at/wmts/1.0.0/s2cloudless_3857/default/g/{z}/{y}/{x}.jpg | Sentinel-2 cloudless 2016 by EOX IT Services GmbH, contains modified Copernicus Sentinel data | 14"
)

func looksFromEnv(c *Config) error {
	relief, err := parseTiles(env("TERRAIN_TILES", defaultRelief), 512)
	if err != nil {
		return fmt.Errorf("TERRAIN_TILES: %w", err)
	}
	imagery, err := parseTiles(env("SATELLITE_TILES", defaultImagery), 256)
	if err != nil {
		return fmt.Errorf("SATELLITE_TILES: %w", err)
	}
	c.Looks = looks(c.MapStyleURL, relief, imagery)
	return nil
}

func looks(style string, relief, imagery []Tiles) []Look {
	out := []Look{{ID: "standard", Name: "Standard", StyleURL: style, Dark: strings.Contains(strings.ToLower(path.Base(style)), "dark")}}
	// OpenFreeMap has sisters of its styles. Elsewhere only the owner's own is known.
	if u, err := url.Parse(style); err == nil && u.Host == "tiles.openfreemap.org" && path.Dir(u.Path) == "/styles" {
		sister := func(name string) string { return u.Scheme + "://" + u.Host + "/styles/" + name }
		out = append(out, Look{ID: "light", Name: "Light", StyleURL: sister("positron")}, Look{ID: "dark", Name: "Dark", StyleURL: sister("dark"), Dark: true})
	}
	if len(relief) > 0 {
		out = append(out, Look{ID: "terrain", Name: "Terrain", StyleURL: style, Dark: out[0].Dark, Relief: &relief[0]})
	}
	if len(imagery) > 0 {
		out = append(out, Look{ID: "satellite", Name: "Satellite", StyleURL: style, Dark: true, Imagery: imagery})
	}
	return out
}

// parseTiles reads "address | credit | highest zoom | west,south,east,north" entries
// separated by semicolons. The last part can be left out; "off" is none.
func parseTiles(s string, size int) (out []Tiles, err error) {
	if strings.TrimSpace(s) == "off" {
		return nil, nil
	}
	for _, entry := range strings.Split(s, ";") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		p := strings.Split(entry, "|")
		for i := range p {
			p[i] = strings.TrimSpace(p[i])
		}
		if len(p) < 3 || len(p) > 4 || !strings.HasPrefix(p[0], "https://") || p[1] == "" {
			return nil, fmt.Errorf("%q must be: https address | credit | highest zoom | west,south,east,north", entry)
		}
		for _, x := range []string{"{z}", "{x}", "{y}"} {
			if !strings.Contains(p[0], x) {
				return nil, fmt.Errorf("%q needs {z}, {x} and {y}", p[0])
			}
		}
		t := Tiles{URL: p[0], Credit: p[1], Size: size}
		if t.MaxZoom, err = strconv.Atoi(p[2]); err != nil || t.MaxZoom < 1 || t.MaxZoom > 24 {
			return nil, fmt.Errorf("%q is not a zoom level", p[2])
		}
		if len(p) == 4 {
			b, err := parseBBox(p[3])
			if err != nil {
				return nil, err
			}
			t.Bounds = &[]float64{b.MinLon, b.MinLat, b.MaxLon, b.MaxLat}
		}
		out = append(out, t)
	}
	return out, nil
}
