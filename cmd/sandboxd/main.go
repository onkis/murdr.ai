// sandboxd is the daemon inside every agent sandbox. The server uses it to run
// commands and to read and write files there; see pkg/sandboxd.
//
// It is the sandbox container's main process (infra/agent-base.entrypoint.sh),
// so the processes it started end with it.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tiga-bot/pkg/sandboxd"
	"tiga-bot/pkg/sandboxd/api"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func main() {
	addr := flag.String("addr", envOr("SANDBOXD_ADDR", ":"+api.Port), "address to listen on")
	logDir := flag.String("log-dir", envOr("SANDBOXD_LOG_DIR", "/var/log/sandboxd"), "directory for process output; emptied at start")
	flag.Parse()

	srv, err := sandboxd.New(sandboxd.Options{LogDir: *logDir, Version: version})
	if err != nil {
		log.Fatalf("sandboxd: %v", err)
	}
	// No read or write timeout: an output stream stays open for as long as its
	// process runs, which can be hours.
	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(ctx)
	}()

	log.Printf("sandboxd %s (api %d) listening on %s", version, api.APIVersion, *addr)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("sandboxd: %v", err)
	}
	srv.Close()
}
