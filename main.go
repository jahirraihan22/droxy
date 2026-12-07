package main

import (
	"droxy/agent"
	"droxy/config"
	"droxy/core/_http/service"
	route "droxy/routes"
	"fmt"
	"log"
	"os"

	"github.com/labstack/echo/v4"
)

func main() {
	// `droxy fingerprint` prints the agent's certificate fingerprint (run it over SSH
	// and compare with what the desktop app shows when you add the agent).
	if len(os.Args) > 1 && os.Args[1] == "fingerprint" {
		_, fp, err := agent.LoadOrCreateCert(agent.LoadSettings())
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(fp)
		return
	}
	if err := config.InitiateClientSet(); err != nil {
		log.Fatal("Error initiating docker client: ", err)
	}
	s := agent.LoadSettings()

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
