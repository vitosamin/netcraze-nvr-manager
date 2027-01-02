package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/api"
	"github.com/vitosamin/netcraze-nvr-manager/internal/app"
	"github.com/vitosamin/netcraze-nvr-manager/internal/auth"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/storage"
)

var (
	version   = "0.1.4"
	commit    = "dev"
	buildDate = "unknown"
)

const defaultConfigDir = "/opt/etc/netcraze-nvr"
const defaultStateDir = "/opt/var/netcraze-nvr"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-version":
			fmt.Printf("netcraze-nvr %s (%s, %s)\n", version, commit, buildDate)
			return
		case "reset-admin":
			if err := resetAdmin(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "ошибка:", err)
				os.Exit(1)
			}
			return
		case "storage-init":
			if err := storageInit(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "ошибка:", err)
				os.Exit(1)
			}
			return
		case "storage-root":
			if err := storageRoot(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "ошибка:", err)
				os.Exit(1)
			}
			return
		case "serve":
			runServe(os.Args[2:])
			return
		}
	}
	runServe(os.Args[1:])
}

func storageRoot(args []string) error {
	fs := flag.NewFlagSet("storage-root", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir, "каталог конфигурации")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := config.Open(*configDir)
	if err != nil {
		return err
	}
	fmt.Println(store.Config().Storage.Root)
	return nil
}

// storageInit validates an external mount, writes the safety marker and saves
// the archive root. It is intended for the installer and for root on the
// router; it never selects a filesystem on its own.
func storageInit(args []string) error {
	fs := flag.NewFlagSet("storage-init", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir, "каталог конфигурации")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("использование: netcraze-nvr storage-init [-config-dir DIR] <точка-монтирования>")
	}
	root := fs.Arg(0)
	store, err := config.Open(*configDir)
	if err != nil {
		return fmt.Errorf("конфигурация: %w", err)
	}
	if err := storage.Initialize(root); err != nil {
		return err
	}
	cfg := store.Config()
	cfg.Storage.Root = root
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := store.SetConfig(cfg); err != nil {
		return err
	}
	fmt.Printf("Хранилище инициализировано: %s\nМаркер %s создан, путь сохранён в конфигурации.\n", root, storage.MarkerName)
	fmt.Println("Если служба уже запущена, перезапустите её, чтобы применить настройку.")
	return nil
}

func resetAdmin(args []string) error {
	fs := flag.NewFlagSet("reset-admin", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir, "каталог конфигурации")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Ensure the directories exist, then open the user store directly. The
	// config store is opened first so a missing NVR installation does not end
	// up with a rogue users.json in an unrelated directory.
	if _, err := config.Open(*configDir); err != nil {
		return fmt.Errorf("конфигурация: %w", err)
	}
	users, err := auth.OpenStore(*configDir)
	if err != nil {
		return err
	}
	path, err := users.ResetAdmin()
	if err != nil {
		return err
	}
	fmt.Printf("Пароль администратора admin сброшен.\nОдноразовый пароль записан в файл (только root): %s\n", path)
	fmt.Println("Прочитайте его по SSH, войдите в веб-интерфейс и сразу смените пароль. В журнал пароль не пишется.")
	return nil
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir, "каталог конфигурации")
	stateDir := fs.String("state-dir", defaultStateDir, "каталог состояния и журналов")
	runtimeDir := fs.String("runtime-dir", "", "каталог временных файлов (по умолчанию системный /tmp)")
	listen := fs.String("listen", "", "переопределить адрес HTTP-сервера (например 127.0.0.1:18088)")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *runtimeDir == "" {
		*runtimeDir = filepath.Join(os.TempDir(), "netcraze-nvr")
	}
	a, err := app.New(app.Options{
		ConfigDir: *configDir, StateDir: *stateDir, RuntimeDir: *runtimeDir, Version: version,
		Commit: commit, BuildDate: buildDate,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "не удалось запустить Netcraze NVR Manager:", err)
		os.Exit(1)
	}
	apiSrv, err := api.New(a)
	if err != nil {
		fmt.Fprintln(os.Stderr, "не удалось создать HTTP-сервер:", err)
		a.Logger.Close()
		os.Exit(1)
	}
	cfg := a.Config()
	addr := cfg.Server.Listen
	if *listen != "" {
		addr = *listen
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a.Start(rootCtx)

	srv := &http.Server{
		Addr:              addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	errCh := make(chan error, 1)
	go func() {
		var err error
		if cfg.Server.TLSCert != "" {
			err = srv.ListenAndServeTLS(cfg.Server.TLSCert, cfg.Server.TLSKey)
		} else {
			err = srv.ListenAndServe()
		}
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()
	a.Logger.Info("HTTP-сервер слушает %s (TLS: %v)", addr, cfg.Server.TLSCert != "")
	scheme := "http"
	if cfg.Server.TLSCert != "" {
		scheme = "https"
	}
	fmt.Printf("Netcraze NVR Manager %s: %s://%s\n", version, scheme, addr)

	select {
	case <-rootCtx.Done():
	case err := <-errCh:
		if err != nil {
			fmt.Fprintln(os.Stderr, "HTTP-сервер остановлен с ошибкой:", err)
			a.Logger.Error("HTTP-сервер: %v", err)
		}
		stop()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	_ = srv.Shutdown(shutdownCtx)
	cancel()
	a.Stop()
	a.Logger.Info("Netcraze NVR Manager остановлен")
	a.Logger.Close()
}
