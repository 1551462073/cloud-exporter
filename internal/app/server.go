package app

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/1551462073/cloud-exporter/internal/outputs/prometheus"
	"github.com/1551462073/cloud-exporter/internal/webui"
)

func (a *App) Run(ctx context.Context, hup <-chan os.Signal, adminAddress string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	l, e := net.Listen("tcp", a.active.Load().cfg.Listen)
	if e != nil {
		return e
	}
	defer l.Close()
	var admin *http.Server
	var local net.Listener
	if adminAddress != "" {
		local, e = webui.LocalListener(adminAddress)
		if e != nil {
			return e
		}
		defer local.Close()
		dir := a.adminDir()
		key, e := webui.AccessKey(dir)
		if e != nil {
			return e
		}
		admin = &http.Server{Handler: webui.NewHandler(a, key), BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
		log.Printf("管理页面 http://%s/，本机口令文件 %s", local.Addr(), filepath.Join(dir, "access-token"))
	}
	srv := &http.Server{Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
	var wg sync.WaitGroup
	for _, f := range []func(context.Context){a.collectLoop, a.dispatchLoop} {
		wg.Add(1)
		go func() { defer wg.Done(); f(ctx) }()
	}
	srvErr := make(chan error, 2)
	if admin != nil {
		go func() { srvErr <- admin.Serve(local) }()
	}
	go func() { srvErr <- srv.Serve(l) }()
	reload := time.NewTicker(2 * time.Second)
	defer reload.Stop()
	clean := time.NewTicker(time.Minute)
	defer clean.Stop()
	log.Printf("listening on %s", l.Addr())
	if e = a.store.Clean(a.active.Load().cfg.Storage, time.Now().Unix()); e != nil {
		log.Printf("cleanup: %v", e)
	}
loop:
	for {
		select {
		case <-ctx.Done():
			e = nil
			break loop
		case e = <-srvErr:
			break loop
		case <-reload.C:
			if re := a.Reload(); re != nil {
				log.Printf("reload rejected: %v", re)
			}
		case <-hup:
			if re := a.Reload(); re != nil {
				log.Printf("reload rejected: %v", re)
			}
		case <-clean.C:
			if re := a.store.Clean(a.active.Load().cfg.Storage, time.Now().Unix()); re != nil {
				log.Printf("cleanup: %v", re)
			}
		}
	}
	cancel()
	end, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if admin != nil {
		if err := admin.Shutdown(end); err != nil {
			admin.Close()
		}
	}
	if shutdownErr := srv.Shutdown(end); shutdownErr != nil {
		srv.Close()
	}
	wg.Wait()
	return e
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		if e := prometheus.Scrape(w, r, a.store, a.active.Load().cfg, a.selfMetrics); e != nil {
			log.Printf("scrape: %v", e)
		}
	})
	return mux
}

func (a *App) selfMetrics() []prometheus.Gauge {
	return []prometheus.Gauge{
		{Name: "collection_in_progress", Value: a.inProgress.Load()}, {Name: "last_run_errors", Value: a.runErrors.Load()},
		{Name: "last_success_timestamp_seconds", Value: a.lastSuccess.Load()}, {Name: "last_run_timestamp_seconds", Value: a.lastRun.Load()},
		{Name: "last_reload_timestamp_seconds", Value: a.lastReload.Load()}, {Name: "config_reload_errors_total", Value: a.reloadErrors.Load()},
	}
}
