package agent

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/labstack/echo/v4"
)

// Run starts the TLS-only management API and blocks until interrupted.
func Run(s Settings) error {
	cert, fp, err := LoadOrCreateCert(s)
	if err != nil {
		return err
	}
	auth, token, err := LoadOrCreateAuth(s)
	if err != nil {
		return err
	}

	e := echo.New()
	e.HideBanner, e.HidePort = true, true
	e.Use(secureHeaders, Audit)
	g := e.Group("/api/v1", auth.Middleware, ReadOnly(s.ReadOnly))
	NewAPI(s).Register(g)

	srv := &http.Server{
		Addr:              s.Listen,
		Handler:           e,
		TLSConfig:         tlsConfig(cert),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 16,
	}

	log.Printf("[Agent] listening on https://%s (TLS 1.3 only)", s.Listen)
	log.Printf("[Agent] certificate SHA-256 fingerprint: %s", fp)
	if token != "" {
		log.Printf("[Agent] NEW ACCESS TOKEN (shown once, store it safely): %s", token)
	}
	if s.ReadOnly {
		log.Printf("[Agent] read-only mode is ON")
	}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServeTLS("", "") }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-errCh:
		return err
	case <-sig:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(ctx)
	}
}

func secureHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("Strict-Transport-Security", "max-age=63072000")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		return next(c)
	}
}
