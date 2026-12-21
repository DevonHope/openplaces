// Package meshtastic keeps a copy, in memory only, of the public Meshtastic node
// list that MeshMap.net builds from Meshtastic's public MQTT server.
//
// Privacy: what counts is what each node's owner publishes. Whether a node may
// appear at all is decided by its radio settings, enforced before the data gets
// here: gateways don't pass on other people's packets without "OK to MQTT", and map
// reports need an explicit opt-in. On top of that this package
//   - keeps only the newest list: no history, nothing on disk, and a node that
//     leaves the source leaves the map with the next list;
//   - hides nodes unheard for HideAfter, also when the source can't be reached;
//   - leaves out nodes that don't say how exact their position is, and nodes in the
//     CLIENT_HIDDEN role;
//   - rounds any position finer than maxPrecision to the limit Meshtastic's public
//     server sets for positions.
package meshtastic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	SourceURL = "https://meshmap.net/nodes.json"

	OnlineFor = 2 * time.Hour // Meshtastic's own limit for "online"
	RecentFor = 4 * time.Hour
	HideAfter = 8 * time.Hour // MeshMap drops nodes at the same age

	refreshAfter = 10 * time.Minute // nodes report every 15 minutes to an hour, or less often
	fetchTimeout = 60 * time.Second
	maxBackoff   = time.Hour
	maxBytes     = 32 << 20
	maxNodes     = 100_000
	maxPrecision = 16 // bits, about ±360 m
	maxLinks     = 50 // each way
)

// Summary is a node as a marker on the map.
type Summary struct {
	ID        string    `json:"id"` // eight hex digits, as in Meshtastic's "!a1b2c3d4"
	Name      string    `json:"name"`
	ShortName string    `json:"shortName"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Kind      string    `json:"kind"`   // router or client
	Status    string    `json:"status"` // online, recent or stale
	LastHeard time.Time `json:"lastHeard"`
}

// Node is everything shown about one node. Missing values are null.
type Node struct {
	Summary
	Role             string   `json:"role"`
	Hardware         *string  `json:"hardware"`
	Firmware         *string  `json:"firmware"`
	Region           *string  `json:"region"`
	ModemPreset      *string  `json:"modemPreset"`
	Channels         []string `json:"channels"`
	Altitude         *int     `json:"altitude"`
	PrecisionBits    int      `json:"precisionBits"`
	PrecisionMeters  int      `json:"precisionMeters"` // the real position is about this close
	BatteryLevel     *int     `json:"batteryLevel"`
	ExternalPower    bool     `json:"externalPower"`
	Voltage          *float64 `json:"voltage"`
	UptimeSeconds    *int     `json:"uptimeSeconds"`
	OnlineLocalNodes *int     `json:"onlineLocalNodes"`
	Links            []Link   `json:"links"`

	gateways map[string]time.Time
}

// Link says one node's packets reached the internet through another. It may have
// taken several hops, so it isn't proof of a direct radio link.
type Link struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Direction string    `json:"direction"` // via: that node passed this one on; from: this one passed that one on
	LastHeard time.Time `json:"lastHeard"`
}

// Source serves the list and refreshes it when somebody asks for nodes and the copy
// has aged. There is no timer: MeshMap offers a file and no push channel, so it is
// fetched on use, once for everybody, and not at all while nobody has the layer on.
type Source struct {
	url    string
	client *http.Client
	now    func() time.Time

	mu       sync.Mutex
	nodes    []*Node // most useful first: routers, then the most recently heard
	byID     map[string]*Node
	relays   map[string][]*Node // gateway id -> nodes it passed on
	etag     string
	next     time.Time     // no request before this
	failures int           // in a row
	fetching chan struct{} // closed when the running request ends
}

func New(url string) *Source {
	return &Source{url: url, now: time.Now, client: &http.Client{
		Timeout:       fetchTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// ErrUnavailable means there is no list yet and the source can't be reached.
var ErrUnavailable = errors.New("the Meshtastic node list is not available right now")

// refresh makes sure the list is recent enough. All callers share one request.
func (s *Source) refresh(ctx context.Context) error {
	s.mu.Lock()
	if s.fetching == nil && !s.now().Before(s.next) {
		s.fetching = make(chan struct{})
		// Not tied to the caller: others wait for the same answer.
		go s.fetch(s.etag, s.fetching)
	}
	wait := s.fetching
	s.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Source) fetch(etag string, done chan struct{}) {
	nodes, newTag, err := s.download(etag)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(done)
	s.fetching = nil
	if err != nil {
		// Keep showing the last list; its nodes disappear as they reach HideAfter.
		wait := min(time.Minute<<min(s.failures, 10), maxBackoff)
		s.failures++
		s.next = s.now().Add(wait)
		log.Printf("meshtastic: %v; next try in %s at the earliest", err, wait)
		return
	}
	s.failures, s.next = 0, s.now().Add(refreshAfter)
	if nodes == nil { // not modified
		return
	}
	s.nodes, s.etag = nodes, newTag
	s.byID, s.relays = make(map[string]*Node, len(nodes)), map[string][]*Node{}
	for _, n := range nodes {
		s.byID[n.ID] = n
		for g := range n.gateways {
			s.relays[g] = append(s.relays[g], n)
		}
	}
}

// download returns nil nodes when the list hasn't changed since etag.
func (s *Source) download(etag string) ([]*Node, string, error) {
	req, err := http.NewRequest(http.MethodGet, s.url, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "OpenPlaces/0.x")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified && etag != "" {
		return nil, "", nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("the source answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(b) > maxBytes {
		return nil, "", errors.New("the node list is too large")
	}
	nodes, err := parse(b, s.now())
	return nodes, res.Header.Get("ETag"), err
}

// raw is a node as MeshMap writes it; zero values are left out there.
type raw struct {
	LongName, ShortName, HwModel, Role string
	FwVersion, Region, ModemPreset     string
	OnlineLocalNodes                   int
	LastMapReport, LastDeviceMetrics   int64
	Latitude, Longitude                int32 // 1e-7 degrees
	Altitude, Precision, BatteryLevel  int
	Voltage                            float64
	Uptime                             int
	SeenBy                             map[string]int64 // MQTT topic -> last position
}

var topicRe = regexp.MustCompile(`/2/e/([^/]+)/!([0-9a-f]{1,8})$`)

func parse(b []byte, now time.Time) ([]*Node, error) {
	var list map[string]json.RawMessage
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("unreadable node list: %w", err)
	}
	if len(list) == 0 || len(list) > maxNodes {
		return nil, fmt.Errorf("the node list has %d nodes", len(list))
	}
	nodes := make([]*Node, 0, len(list))
	for num, msg := range list {
		id, err := strconv.ParseUint(num, 10, 32)
		var r raw
		if err != nil || json.Unmarshal(msg, &r) != nil {
			continue
		}
		if n := r.node(fmt.Sprintf("%08x", id), now); n != nil {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		return nil, errors.New("the node list has no usable nodes")
	}
	sort.Slice(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		if a.Kind != b.Kind {
			return a.Kind == "router"
		}
		if !a.LastHeard.Equal(b.LastHeard) {
			return a.LastHeard.After(b.LastHeard)
		}
		return a.ID < b.ID
	})
	return nodes, nil
}

// node returns nil for nodes that must not be shown.
func (r *raw) node(id string, now time.Time) *Node {
	if r.Precision < 1 || r.Precision > 32 || r.Role == "CLIENT_HIDDEN" || (r.Latitude == 0 && r.Longitude == 0) {
		return nil
	}
	bits := min(r.Precision, maxPrecision)
	if r.Precision > maxPrecision {
		r.Latitude, r.Longitude = coarsen(r.Latitude), coarsen(r.Longitude)
	}
	lat, lon := float64(r.Latitude)/1e7, float64(r.Longitude)/1e7
	if math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil
	}
	n := &Node{
		Summary: Summary{ID: id, Name: clean(r.LongName, 40), ShortName: clean(r.ShortName, 8), Lat: lat, Lon: lon, Kind: "client"},
		Role:    clean(r.Role, 40), Hardware: text(r.HwModel), Firmware: text(r.FwVersion), Region: text(r.Region), ModemPreset: text(r.ModemPreset),
		Channels: []string{}, Links: []Link{}, PrecisionBits: bits, PrecisionMeters: int(math.Round(float64(int64(1)<<(31-bits)) * 1e-7 * 111_320)),
		Altitude: number(r.Altitude), UptimeSeconds: number(r.Uptime), OnlineLocalNodes: number(r.OnlineLocalNodes),
		gateways: map[string]time.Time{},
	}
	if n.ShortName == "" {
		n.ShortName = id[4:]
	}
	if n.Name == "" {
		n.Name = "!" + id
	}
	switch r.Role {
	case "ROUTER", "ROUTER_LATE", "ROUTER_CLIENT", "REPEATER":
		n.Kind = "router"
	}
	if r.BatteryLevel > 100 { // how Meshtastic says "plugged in"
		n.ExternalPower = true
	} else if r.BatteryLevel > 0 {
		n.BatteryLevel = &r.BatteryLevel
	}
	if r.Voltage > 0 {
		n.Voltage = &r.Voltage
	}
	last := max(r.LastMapReport, r.LastDeviceMetrics)
	for topic, at := range r.SeenBy {
		last = max(last, at)
		m := topicRe.FindStringSubmatch(topic)
		if m == nil {
			continue // a map report, sent by the node itself
		}
		if c := clean(m[1], 40); c != "" && !slices.Contains(n.Channels, c) {
			n.Channels = append(n.Channels, c)
		}
		if g := fmt.Sprintf("%08s", m[2]); g != id {
			n.gateways[g] = time.Unix(min(at, now.Unix()), 0).UTC()
		}
	}
	slices.Sort(n.Channels)
	n.LastHeard = time.Unix(min(last, now.Unix()), 0).UTC()
	return n
}

// coarsen moves a coordinate to the middle of its maxPrecision cell, as the firmware does.
func coarsen(v int32) int32 {
	const cell = int32(1) << (32 - maxPrecision)
	return v&^(cell-1) + cell/2
}

// clean makes a name typed by a stranger safe to show on one line.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
	if rs := []rune(s); len(rs) > limit {
		s = string(rs[:limit])
	}
	return strings.TrimSpace(s)
}

func text(s string) *string {
	if s = clean(s, 40); s == "" || s == "UNSET" {
		return nil
	}
	return &s
}

func number(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// status is empty for nodes unheard for too long.
func status(age time.Duration) string {
	switch {
	case age <= OnlineFor:
		return "online"
	case age <= RecentFor:
		return "recent"
	case age <= HideAfter:
		return "stale"
	}
	return ""
}

// InBox lists the nodes in an area, routers first, then the most recently heard.
func (s *Source) InBox(ctx context.Context, minLon, minLat, maxLon, maxLat float64, limit int) (out []Summary, truncated bool, err error) {
	if err := s.refresh(ctx); err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out = []Summary{}
	for _, n := range s.nodes {
		st := status(now.Sub(n.LastHeard))
		if st == "" || n.Lat < minLat || n.Lat > maxLat || n.Lon < minLon || n.Lon > maxLon {
			continue
		}
		if len(out) == limit {
			return out, true, nil
		}
		sum := n.Summary
		sum.Status = st
		out = append(out, sum)
	}
	return out, false, nil
}

// Get returns one node with its links; ok is false if it isn't (or no longer) shown.
func (s *Source) Get(ctx context.Context, id string) (node Node, ok bool, err error) {
	if err := s.refresh(ctx); err != nil {
		return Node{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	n := s.byID[id]
	if n == nil || status(now.Sub(n.LastHeard)) == "" {
		return Node{}, false, nil
	}
	node = *n
	node.Status = status(now.Sub(n.LastHeard))
	link := func(o *Node, direction string, at time.Time) (Link, bool) {
		return Link{o.ID, o.Name, o.Lat, o.Lon, direction, at}, status(now.Sub(o.LastHeard)) != "" && status(now.Sub(at)) != ""
	}
	var via, from []Link
	for g, at := range n.gateways {
		if o := s.byID[g]; o != nil {
			if l, ok := link(o, "via", at); ok {
				via = append(via, l)
			}
		}
	}
	for _, o := range s.relays[id] {
		if l, ok := link(o, "from", o.gateways[id]); ok {
			from = append(from, l)
		}
	}
	node.Links = append(newest(via), newest(from)...)
	return node, true, nil
}

func newest(l []Link) []Link {
	sort.Slice(l, func(i, j int) bool {
		if !l[i].LastHeard.Equal(l[j].LastHeard) {
			return l[i].LastHeard.After(l[j].LastHeard)
		}
		return l[i].ID < l[j].ID
	})
	return append([]Link{}, l[:min(len(l), maxLinks)]...)
}
