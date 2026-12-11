package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"romy/internal/app"
	"romy/internal/config"
	"romy/internal/httpapi"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	configPath := strings.TrimSpace(os.Getenv("ROMY_CONFIG_FILE"))
	if configPath == "" {
		configPath = config.DefaultConfigDir() + string(os.PathSeparator) + "config.json"
	}
	jobsPath := strings.TrimSpace(os.Getenv("ROMY_JOBS_FILE"))
	if jobsPath == "" {
		jobsPath = config.DefaultStateDir() + string(os.PathSeparator) + "jobs.json"
	}

	service, err := app.NewService(configPath, jobsPath)
	if err != nil {
		logger.Error("initialize Romy core", "error", err)
		os.Exit(1)
	}

	confFile := strings.TrimSpace(os.Getenv("ROMY_CONF_FILE"))
	if confFile == "" {
		confFile = config.DefaultSystemConfFile
	}
	confDir := strings.TrimSpace(os.Getenv("ROMY_CONF_DIR"))
	if confDir == "" {
		confDir = config.DefaultSystemConfDir
	}
	confHierarchy, confListenAddr, err := service.Config.ApplyConfHierarchy(confFile, confDir)
	if err != nil {
		logger.Error("load Romy .conf hierarchy", "base", confFile, "drop_in_dir", confDir, "error", err)
		os.Exit(1)
	}
	if len(confHierarchy.FilesRead) > 0 {
		logger.Info("loaded Romy configuration hierarchy", "files", confHierarchy.FilesRead)
	}
	if err := service.ReloadMemoryEngine(); err != nil {
		logger.Warn("reload 5-layer memory engine after .conf hierarchy", "error", err)
	}

	addr := strings.TrimSpace(os.Getenv("ROMY_LISTEN_ADDR"))
	if addr == "" {
		addr = confListenAddr
	}
	if addr == "" {
		addr = "127.0.0.1:8092"
	} // temporary side-by-side port while the legacy UI is retained
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "localhost" && !isLoopback(host) && os.Getenv("ROMY_ALLOW_REMOTE") != "1" {
		logger.Error("refusing non-loopback bind without ROMY_ALLOW_REMOTE=1", "address", addr)
		os.Exit(2)
	}

	srv := &http.Server{
		Addr: addr, Handler: httpapi.New(service, logger),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	service.StartMemoryBackground(ctx)
	for _, runtimeErr := range service.AutoStartRuntimes(ctx) {
		logger.Warn("provider auto-start failed", "error", runtimeErr)
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := service.Close(shutdown); err != nil {
			logger.Warn("stop managed providers during shutdown", "error", err)
		}
	}()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	logger.Info("Romy core starting", "address", addr, "ui_url", "http://"+addr+"/", "config", configPath, "jobs", jobsPath)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("Romy core stopped", "error", err)
		os.Exit(1)
	}
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
