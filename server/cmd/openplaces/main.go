// Command openplaces runs the OpenPlaces server and imports scraper output.
//
//	openplaces serve                 run the web portal and API
//	openplaces import FILE...        import google-maps-scraper JSON/JSONL files
//	openplaces collector             run the scrape worker (in the collector container)
//	openplaces service-key NAME      make a key for another program on this machine (docs/SERVICES.md)
//	openplaces add-region -user U -name N -area FILE.geojson [-details] [-background]
//	                                 queue a whole outline; restart the server afterwards
//	openplaces add-towns -user U -country CC [-only PROVINCE,...] [-dry-run]
//	                                 queue every city, town and village of a country, province by province
//	openplaces osm-import -name N -extract URL|FILE [-bbox W,S,E,N | -area FILE.geojson]
//	                                 add places from an OpenStreetMap extract
//	openplaces osm-refresh           bring those areas up to date
//	openplaces transit list|add|refresh|remove
//	                                 timetables, lines and stops of public transit
//	openplaces addresses add|list|refresh|remove
//	                                 street addresses, for searching and for points on the map
//	openplaces healthcheck           exit 0 if the local server answers /healthz
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"openplaces/internal/collect"
	"openplaces/internal/importer"
	"openplaces/internal/scrape"
	"openplaces/internal/store"
	"openplaces/internal/trips"
	"openplaces/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "import":
		err = importFiles(os.Args[2:])
	case "collector":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err = scrape.Serve(ctx, socketPath(), "google-maps-scraper")
	case "add-towns":
		err = addTowns(os.Args[2:])
	case "service-key":
		err = serviceKey(os.Args[2:])
	case "add-region":
		err = addRegion(os.Args[2:])
	case "osm-import":
		err = osmImport(os.Args[2:])
	case "osm-refresh":
		err = osmRefresh()
	case "transit":
		err = transitCommand(os.Args[2:])
	case "addresses":
		err = addressCommand(os.Args[2:])
	case "healthcheck":
		err = healthcheck()
	default:
		err = fmt.Errorf("unknown command %q (serve, import, collector, service-key, add-region, add-towns, osm-import, osm-refresh, transit, addresses, healthcheck)", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func dataDir() string {
	if d := os.Getenv("DATA_DIR"); d != "" {
		return d
	}
	return "/data"
}

func withStore(f func(*store.Store) error) error {
	if err := os.MkdirAll(dataDir(), 0o750); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(dataDir(), "openplaces.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	return f(st)
}

func importFiles(files []string) error {
	if len(files) == 0 {
		return errors.New("usage: openplaces import FILE...")
	}
	return withStore(func(st *store.Store) error {
		for _, f := range files {
			info, err := os.Stat(f)
			if err != nil {
				return err
			}
			res, err := importer.ImportFile(context.Background(), st, f)
			if err != nil {
				return err
			}
			if err := st.RecordImport(f, info.Size(), info.ModTime().Unix(), res.Places); err != nil {
				return err
			}
			log.Printf("%s: %d places (%d skipped)", filepath.Base(f), res.Places, res.Skipped)
		}
		return nil
	})
}

func listenAddr() string {
	if a := os.Getenv("LISTEN"); a != "" {
		return a
	}
	return ":8080"
}

func serve() error {
	cfg, err := web.ConfigFromEnv()
	if err != nil {
		return err
	}
	return withStore(func(st *store.Store) error {
		col := collect.New(st, scrape.NewClient(socketPath()))
		srv, err := web.New(cfg, st, col)
		if err != nil {
			return err
		}
		hs := &http.Server{
			Addr: listenAddr(), Handler: srv.Handler(),
			ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
			WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10,
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		col.Start(ctx)
		srv.Start(ctx)
		// Event streams never end by themselves; tie them to ctx so shutdown is quick.
		hs.BaseContext = func(net.Listener) context.Context { return ctx }
		go func() {
			<-ctx.Done()
			shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hs.Shutdown(shut)
		}()
		go func() { // for the trip planner, on a port that isn't published
			live := &http.Server{Addr: ":" + trips.Port, Handler: srv.LiveFeeds(), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 8 << 10, BaseContext: hs.BaseContext}
			go func() { <-ctx.Done(); live.Close() }()
			if err := live.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				log.Printf("no live data for the trip planner: %v", err)
			}
		}()
		if a := os.Getenv("SERVICE_LISTEN"); a != "" { // for other programs on this machine
			sv := &http.Server{Addr: a, Handler: srv.ServiceHandler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
				WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 16 << 10, BaseContext: hs.BaseContext}
			go func() { <-ctx.Done(); sv.Close() }()
			go func() {
				if err := sv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
					log.Printf("the port for other services: %v", err)
				}
			}()
		}
		log.Printf("OpenPlaces listening on %s (public URL %s)", hs.Addr, cfg.PublicURL)
		if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
}

func socketPath() string {
	if p := os.Getenv("COLLECTOR_SOCKET"); p != "" {
		return p
	}
	return "/run/openplaces/collector.sock"
}

func serviceKey(args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return errors.New("say which service it is for: openplaces service-key NAME")
	}
	return withStore(func(st *store.Store) error {
		key, err := st.CreateServiceKey(context.Background(), strings.TrimSpace(args[0]))
		if err == nil {
			fmt.Println(key)
		}
		return err
	})
}

func addRegion(args []string) error {
	fs := flag.NewFlagSet("add-region", flag.ExitOnError)
	user := fs.String("user", "", "owner's sign-in name")
	name := fs.String("name", "", "region name")
	area := fs.String("area", "", "GeoJSON file with a Polygon or MultiPolygon")
	details := fs.Bool("details", false, "also open every place for its reviews (slow)")
	background := fs.Bool("background", false, "work slowly, after everything else")
	fs.Parse(args)
	if *user == "" || *name == "" || *area == "" {
		return errors.New("-user, -name and -area are required")
	}
	b, err := os.ReadFile(*area)
	if err != nil {
		return err
	}
	rings, err := collect.ParseOutline(b)
	if err != nil {
		return err
	}
	box := [4]float64{180, 90, -180, -90}
	for _, r := range rings {
		for _, p := range r {
			box = [4]float64{min(box[0], p[0]), min(box[1], p[1]), max(box[2], p[0]), max(box[3], p[1])}
		}
	}
	return withStore(func(st *store.Store) error {
		id, err := collect.QueueRegion(context.Background(), st, store.Region{User: *user, Name: *name, BBox: box,
			Outline: rings, Details: *details, Background: *background})
		if err == nil {
			log.Printf("queued region %d; restart the server to begin", id)
		}
		return err
	})
}

func healthcheck() error {
	addr := listenAddr()
	if addr[0] == ':' {
		addr = "127.0.0.1" + addr
	}
	c := http.Client{Timeout: 3 * time.Second}
	r, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz: %s", r.Status)
	}
	return nil
}
