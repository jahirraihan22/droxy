// Package agent implements a secure, authenticated Docker management agent.
package agent

import (
	"os"
	"path/filepath"
	"strings"
)

// Settings holds runtime configuration, read from environment variables.
type Settings struct {
	Listen      string   // DROXY_LISTEN, default :8443
	DataDir     string   // DROXY_DATA_DIR, holds TLS cert/key and token hash
	ReadOnly    bool     // DROXY_READ_ONLY: refuse every mutating request
	AllowBinds  bool     // DROXY_ALLOW_BINDS: allow host-path bind mounts on create
	MTLS        bool     // DROXY_MTLS: require a client certificate issued by this agent
	AllowExec   bool     // DROXY_ALLOW_EXEC: allow interactive shells inside containers (off by default)
	ExtraSANs   []string // DROXY_TLS_SANS: extra DNS names / IPs for the certificate
	ProxyAddr   string   // DROXY_PROXY_ADDR: optional subdomain reverse proxy, empty = off
	RotateToken bool     // DROXY_ROTATE_TOKEN: issue a new token at startup
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func flag(k string) bool {
	v := strings.ToLower(os.Getenv(k))
	return v == "1" || v == "true" || v == "yes"
}

func LoadSettings() Settings {
	home, _ := os.UserHomeDir()
	s := Settings{
		Listen:      env("DROXY_LISTEN", ":8443"),
		DataDir:     env("DROXY_DATA_DIR", filepath.Join(home, ".droxy")),
		ReadOnly:    flag("DROXY_READ_ONLY"),
		AllowBinds:  flag("DROXY_ALLOW_BINDS"),
		AllowExec:   flag("DROXY_ALLOW_EXEC"),
		MTLS:        flag("DROXY_MTLS"),
		ProxyAddr:   os.Getenv("DROXY_PROXY_ADDR"),
		RotateToken: flag("DROXY_ROTATE_TOKEN"),
	}
	for _, h := range strings.Split(os.Getenv("DROXY_TLS_SANS"), ",") {
		if h = strings.TrimSpace(h); h != "" {
			s.ExtraSANs = append(s.ExtraSANs, h)
		}
	}
	return s
}
