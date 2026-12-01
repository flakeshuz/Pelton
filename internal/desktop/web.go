//go:build !js || !wasm

package desktop

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/peltonapp/Pelton/internal/credentials"
	"github.com/peltonapp/Pelton/internal/logging"
	"github.com/peltonapp/Pelton/internal/storage"
	"github.com/peltonapp/Pelton/internal/webbridge"
)

// RunWeb starts Pelton's browser client and local Go backend on IPv4 loopback.
// It returns when the server stops or the process is interrupted.
func RunWeb(cfg Config) error {
	defer logging.Guard("running the browser app")

	dist, err := fs.Sub(cfg.Assets, "frontend/dist")
	if err != nil {
		return fmt.Errorf("pelton: frontend assets: %w", err)
	}
	port, err := webPortFromEnv()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return fmt.Errorf("pelton: listen for browser app: %w", err)
	}

	credentials.UseService(storage.DataDirName(cfg.Channel))
	app := newApp(cfg.Version, cfg.Channel)
	app.debug = debugForced(os.Args[2:])
	app.licenseManifest = cfg.LicenseManifest
	app.programLicense = cfg.ProgramLicense
	app.demoMode = cfg.DemoMode
	app.webMode = true
	app.webEvents = webbridge.NewHub(app.log)

	invoker, err := newWebInvoker(app)
	if err != nil {
		listener.Close()
		app.logWriter.Disable()
		return fmt.Errorf("pelton: prepare browser bindings: %w", err)
	}
	host := listener.Addr().String()
	codespaceName, hasCodespaceName := os.LookupEnv("CODESPACE_NAME")
	forwardingDomain, hasForwardingDomain := os.LookupEnv("GITHUB_CODESPACES_PORT_FORWARDING_DOMAIN")
	forwardedOrigin := ""
	if hasCodespaceName || hasForwardingDomain {
		if codespaceName == "" || forwardingDomain == "" {
			listener.Close()
			app.logWriter.Disable()
			return errors.New("pelton: Codespaces forwarding requires both CODESPACE_NAME and GITHUB_CODESPACES_PORT_FORWARDING_DOMAIN")
		}
		forwardedOrigin = fmt.Sprintf("https://%s-%d.%s", codespaceName, port, forwardingDomain)
	}
	handler, err := webbridge.NewWithForwardedOrigin(dist, host, forwardedOrigin, invoker, app.webEvents, app.log)
	if err != nil {
		listener.Close()
		app.logWriter.Disable()
		return fmt.Errorf("pelton: prepare browser bridge: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	app.startup(ctx)
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return ctx
		},
	}
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()
	fmt.Printf("Pelton web: http://%s/\n", host)
	if forwardedOrigin != "" {
		fmt.Printf("Pelton web forwarded: %s/\n", forwardedOrigin)
	}

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := server.Shutdown(shutdownCtx)
		cancel()
		app.shutdown()
		if err != nil {
			_ = server.Close()
			return fmt.Errorf("pelton: stop browser server: %w", err)
		}
		if serveErr := <-serveErr; serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return fmt.Errorf("pelton: browser server: %w", serveErr)
		}
		return nil
	case err := <-serveErr:
		app.shutdown()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("pelton: browser server: %w", err)
	}
}

func webPortFromEnv() (int, error) {
	raw := os.Getenv("PELTON_WEB_PORT")
	if raw == "" {
		return 8080, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("pelton: PELTON_WEB_PORT must be a port from 1 to 65535, got %q", raw)
	}
	return port, nil
}
