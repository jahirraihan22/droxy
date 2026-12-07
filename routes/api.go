package route

import (
	"droxy/config"
	"droxy/core/_http/service"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/docker/docker/api/types"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

func Init(server *echo.Echo) {
	server.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: []string{"*"}, // Restrict for production use
	}))
	server.GET("/health", func(ctx echo.Context) error {
		return ctx.String(http.StatusOK, "I am alive.........")
	})
	server.POST("/container", func(ctx echo.Context) error {
		cs := new(service.Container)
		if err := ctx.Bind(cs); err != nil {
			log.Println("Binding payload failed ", err)
			return ctx.JSON(http.StatusBadRequest, err.Error())
		}
		if cs.Image == "" {
			return ctx.JSON(http.StatusBadRequest, "Image name required!")
		}
		if cs.Name == "" {
			return ctx.JSON(http.StatusBadRequest, "Container name required!")
		}
		if cs.Tag == "" {
			cs.Tag = "latest"
		}
		go func() {
			if err := cs.CreateContainer(cs.Name, cs.Image, cs.Tag); err != nil {
				log.Println("[Error] create container failed: ", err)
			}
		}()
		return ctx.JSON(http.StatusAccepted, config.Containers())
	})
}

// containerTarget resolves the internal IP and port for a container.
func containerTarget(c types.Container) (ip string, port uint16, ok bool) {
	if c.NetworkSettings != nil {
		if n, found := c.NetworkSettings.Networks[c.HostConfig.NetworkMode]; found && n.IPAddress != "" {
			ip = n.IPAddress
		} else {
			// fall back to any network that has an IP
			names := make([]string, 0, len(c.NetworkSettings.Networks))
			for k := range c.NetworkSettings.Networks {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				if a := c.NetworkSettings.Networks[k].IPAddress; a != "" {
					ip = a
					break
				}
			}
		}
	}
	if ip == "" || len(c.Ports) == 0 {
		return "", 0, false
	}
	port = c.Ports[0].PrivatePort
	return ip, port, true
}

func InitProxyServer(server *echo.Echo) {
	server.GET("/health", func(ctx echo.Context) error {
		return ctx.String(http.StatusOK, "Proxy server is running.........")
	})
	server.Any("/*", func(ctx echo.Context) error {
		host := ctx.Request().Host
		containerName := strings.Split(host, ".")[0]
		c, ok := config.GetContainer(containerName)
		if !ok {
			log.Println("[Error] container does not exist:", host)
			return ctx.JSON(http.StatusForbidden, fmt.Sprintf("Looks like %s does not exist!", host))
		}
		ip, port, ok := containerTarget(c)
		if !ok {
			return ctx.JSON(http.StatusForbidden, fmt.Sprintf("Looks like %s is not alive or exposes no port!", host))
		}
		log.Println("Forwarding Request => ", ip+":"+strconv.Itoa(int(port)))
		h := ReverseProxy(ip, strconv.Itoa(int(port)))
		if h == nil {
			return ctx.JSON(http.StatusBadGateway, "Invalid upstream target")
		}
		return h(ctx)
	})
}

// ReverseProxy forwards HTTP and WebSocket (Upgrade) requests to target:port.
// httputil.ReverseProxy hijacks and tunnels Upgrade requests natively, as
// long as the Upgrade/Connection headers are left untouched.
func ReverseProxy(target string, port string) echo.HandlerFunc {
	u, err := url.Parse("http://" + target + ":" + port)
	if err != nil {
		log.Println("Invalid target URL")
		return nil
	}

	proxy := httputil.NewSingleHostReverseProxy(u)
	director := proxy.Director
	proxy.Director = func(r *http.Request) {
		origHost := r.Host
		director(r)
		r.Host = u.Host
		r.Header.Set("X-Forwarded-Host", origHost)
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Println("[Error] proxy:", err)
		w.WriteHeader(http.StatusBadGateway)
	}

	return func(ctx echo.Context) error {
		r := ctx.Request()
		r.Header.Set("X-Real-IP", ctx.RealIP())
		proxy.ServeHTTP(ctx.Response(), r)
		return nil
	}
}
