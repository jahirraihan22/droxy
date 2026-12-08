package main

import (
	"droxy/agent"
	"droxy/config"
	"droxy/core/_http/service"
	route "droxy/routes"
	"log"
	"os"

	"github.com/labstack/echo/v4"
)

func main() {
	// Management subcommands: fingerprint, issue-client, list-clients, revoke-client.
	if agent.RunCLI(os.Args[1:]) {
		return
	}

	s := agent.LoadSettings()
	if err := config.InitiateClientSet(); err != nil {
		log.Printf("[Warn] Docker client unavailable at startup: %v (agent will start; Docker endpoints return 503 until Docker is accessible)", err)
	}

	// Optional subdomain reverse proxy (disabled unless DROXY_PROXY_ADDR is set).
	if s.ProxyAddr != "" {
		service.CacheContainer()
		go service.LookUpEvent()
		go func() {
			p := echo.New()
			p.HideBanner = true
			route.InitProxyServer(p)
			log.Fatal(p.Start(s.ProxyAddr))
		}()
	}

	if err := agent.Run(s); err != nil {
		log.Fatal(err)
	}
}
