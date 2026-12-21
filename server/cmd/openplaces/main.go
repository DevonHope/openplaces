// Command openplaces runs the OpenPlaces server and imports scraper output.
//
//	openplaces serve                 run the web portal and API
//	openplaces import FILE...        import google-maps-scraper JSON/JSONL files
//	openplaces import-dir [DIR]      import new or changed files in DIR (default $DATA_DIR/scrapes)
//	openplaces healthcheck           exit 0 if the local server answers /healthz
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"openplaces/internal/importer"
	"openplaces/internal/store"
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
	case "import-dir":
		dir := filepath.Join(dataDir(), "scrapes")
		if len(os.Args) > 2 {
			dir = os.Args[2]
		}
		err = withStore(func(st *store.Store) error {
			return importer.ImportDir(context.Background(), st, dir, func(s string) { log.Print(s) })
		})
	case "healthcheck":
		err = healthcheck()
	default:
		err = fmt.Errorf("unknown command %q (serve, import, import-dir, healthcheck)", cmd)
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
		srv, err := web.New(cfg, st)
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
		go func() {
			<-ctx.Done()
			shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hs.Shutdown(shut)
		}()
		log.Printf("OpenPlaces listening on %s (public URL %s)", hs.Addr, cfg.PublicURL)
		if err := hs.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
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
