// Command bergamot runs a chan-style message board from an instance directory.
//
//	bergamot [--logfile FILE] [--loglevel LEVEL] [--templates DIR] [--static DIR]
//	         [--bind ip:port] [--admin-bind ip:port] INSTANCE_DIR
//	bergamot --init INSTANCE_DIR
//	bergamot --hash-password
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/crypto/bcrypt"

	"github.com/indrora/bergamot/admin"
	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/server"
	"github.com/indrora/bergamot/store"
	"github.com/indrora/bergamot/ui"
	"github.com/indrora/bergamot/upload"
)

func main() {
	var (
		logFile    = flag.String("logfile", "", "write logs to FILE instead of stderr")
		logLevel   = flag.String("loglevel", "info", "log level: debug, info, warn, error")
		tmplDir    = flag.String("templates", "", "override embedded templates with DIR")
		staticDir  = flag.String("static", "", "override embedded static files with DIR")
		bind       = flag.String("bind", "127.0.0.1:8080", "public listen address")
		adminBind  = flag.String("admin-bind", "", "serve the admin UI on its own address instead of /admin/")
		doInit     = flag.Bool("init", false, "create INSTANCE_DIR with a default config and exit")
		doHashPass = flag.Bool("hash-password", false, "read a password from stdin, print a bcrypt hash, exit")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: bergamot [flags] INSTANCE_DIR\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *doHashPass {
		os.Exit(hashPassword())
	}
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	dir := flag.Arg(0)
	if *doInit {
		os.Exit(initInstance(dir))
	}
	os.Exit(run(dir, *logFile, *logLevel, *tmplDir, *staticDir, *bind, *adminBind))
}

func hashPassword() int {
	fmt.Fprint(os.Stderr, "password: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		fmt.Fprintln(os.Stderr, "read:", err)
		return 1
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		fmt.Fprintln(os.Stderr, "empty password")
		return 1
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		fmt.Fprintln(os.Stderr, "hash:", err)
		return 1
	}
	fmt.Println(string(h))
	return 0
}

func initInstance(dir string) int {
	for _, sub := range []string{"", "db", "uploads"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		fmt.Fprintln(os.Stderr, "random:", err)
		return 1
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := config.WriteDefault(cfgPath, hex.EncodeToString(b[:])); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println("wrote", cfgPath)
	fmt.Println("add moderators under `moderators:` using `bergamot --hash-password`")
	return 0
}

func newLogger(path, level string) (*slog.Logger, func(), error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		return nil, nil, fmt.Errorf("bad log level %q", level)
	}
	var w io.Writer = os.Stderr
	closer := func() {}
	if path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, nil, err
		}
		w = f
		closer = func() { _ = f.Close() }
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: lvl})), closer, nil
}

// badgerLogger adapts slog to badger's logger interface.
type badgerLogger struct{ l *slog.Logger }

func (b badgerLogger) Errorf(f string, a ...any)   { b.l.Error(fmt.Sprintf(strings.TrimSpace(f), a...)) }
func (b badgerLogger) Warningf(f string, a ...any) { b.l.Warn(fmt.Sprintf(strings.TrimSpace(f), a...)) }
func (b badgerLogger) Infof(f string, a ...any)    { b.l.Debug(fmt.Sprintf(strings.TrimSpace(f), a...)) }
func (b badgerLogger) Debugf(f string, a ...any)   { b.l.Debug(fmt.Sprintf(strings.TrimSpace(f), a...)) }

func run(dir, logFile, logLevel, tmplDir, staticDir, bind, adminBind string) int {
	log, closeLog, err := newLogger(logFile, logLevel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer closeLog()

	cfgPath := filepath.Join(dir, "config.yaml")
	cfg, err := config.Open(cfgPath)
	if err != nil {
		log.Error("config", "err", err)
		return 1
	}
	cfg.Logf = func(f string, a ...any) { log.Info(fmt.Sprintf(f, a...)) }

	st, err := store.Open(filepath.Join(dir, "db"), badgerLogger{log})
	if err != nil {
		log.Error("store", "err", err)
		return 1
	}
	defer st.Close()

	engine, err := ui.Engine(tmplDir)
	if err != nil {
		log.Error("templates", "err", err)
		return 1
	}
	static, err := server.NewStatic(staticDir, filepath.Join(dir, "static"))
	if err != nil {
		log.Error("static", "err", err)
		return 1
	}

	srv := &server.Server{
		Cfg:   cfg,
		Store: st,
		Uploads: &upload.Pipeline{
			Dir:    filepath.Join(dir, "uploads"),
			Blocks: st,
			Logf:   func(f string, a ...any) { log.Warn(fmt.Sprintf(f, a...)) },
		},
		Log: log,
	}
	adm := &admin.Admin{Server: srv}
	if adminBind == "" {
		srv.AdminBase = "/admin"
		adm.Base = "/admin"
	}

	adminApp := adm.NewApp(engine, static)
	var mounted *fiber.App
	if adminBind == "" {
		mounted = adminApp
	}
	app := srv.NewApp(engine, static, mounted)

	done := make(chan struct{})
	go cfg.Watch(5*time.Second, done)
	go srv.RunPruner(time.Minute, done)

	errc := make(chan error, 2)
	go func() {
		log.Info("listening", "addr", bind, "instance", dir)
		errc <- app.Listen(bind, fiber.ListenConfig{DisableStartupMessage: true})
	}()
	if adminBind != "" {
		go func() {
			log.Info("admin listening", "addr", adminBind)
			errc <- adminApp.Listen(adminBind, fiber.ListenConfig{DisableStartupMessage: true})
		}()
	}

	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, os.Interrupt, syscall.SIGTERM)
	code := 0
	select {
	case err := <-errc:
		if err != nil {
			log.Error("listen", "err", err)
			code = 1
		}
	case sig := <-sigc:
		log.Info("shutting down", "signal", sig.String())
	}
	close(done)
	_ = app.ShutdownWithTimeout(5 * time.Second)
	if adminBind != "" {
		_ = adminApp.ShutdownWithTimeout(5 * time.Second)
	}
	return code
}
