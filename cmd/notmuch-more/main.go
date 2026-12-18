// Command notmuch-more serves a read-only web UI for a notmuch mail index.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // TZ works without tzdata in the image

	"github.com/ricardoalcantara/notmuch-more/internal/nm"
	"github.com/ricardoalcantara/notmuch-more/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC)
	cfg := web.LoadConfig()
	srv, err := web.NewServer(cfg, nm.NewClient(nm.NewCLI(cfg.NotmuchBin, 4)))
	if err != nil {
		log.Fatal(err)
	}
	hs := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      150 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = hs.Shutdown(sctx)
	}()
	auth := "off (LAN only)"
	if cfg.User != "" {
		auth = "basic"
	}
	log.Printf("notmuch-more listening on %s (mail root %s, auth %s)", cfg.Addr, cfg.MailRoot, auth)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
