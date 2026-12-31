package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ojuny-project/nix-connect/internal/consent"
	"github.com/ojuny-project/nix-connect/internal/httpapi"
	"github.com/ojuny-project/nix-connect/internal/vpn"
	"github.com/ojuny-project/nix-connect/internal/web"
)

type pamAuth struct {
	gate *consent.Gate
}

func (a pamAuth) Authenticate(ctx context.Context, username, password string) (bool, error) {
	return a.gate.PAMAuthenticate(ctx, username, password)
}

func main() {
	if err := run(); err != nil {
		slog.Error("nix-connect web UI failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		socket        = flag.String("socket", "/run/nix-connect/control.sock", "daemon local control socket")
		vpnSocket     = flag.String("vpn-socket", "/run/nix-connect/vpn.sock", "VPN local API socket")
		listen        = flag.String("listen", "127.0.0.1:8788", "HTTP listen address")
		authMode      = flag.String("auth", "header", "authentication mode: header or pam")
		authHeader    = flag.String("auth-header", "X-Home-Server-User", "trusted home-server user header")
		trustLoopback = flag.Bool("trust-header-loopback", true, "accept the auth header only from loopback")
		pamService    = flag.String("pam-service", "nixconnect", "PAM service for form login")
		themeFile     = flag.String("theme-file", "/etc/nix-connect/theme.css", "stylix-generated theme CSS file")
	)
	flag.Parse()

	daemon := httpapi.NewLocal(*socket)
	vpnClient := vpn.NewClient(*vpnSocket)
	var auth web.Authenticator
	var headers *web.HeaderAuthenticator
	switch *authMode {
	case "header":
		headers = &web.HeaderAuthenticator{Header: *authHeader, RequireLoopback: *trustLoopback}
	case "pam":
		auth = pamAuth{gate: consent.New(*pamService)}
	default:
		return errors.New("nixconnect-web: --auth must be header or pam")
	}
	handler := web.NewHandler(daemon, vpnClient, auth, headers)
	handler.ThemeFile = *themeFile
	server := &http.Server{
		Addr:              *listen,
		Handler:           handler.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
