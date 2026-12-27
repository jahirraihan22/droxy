package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/docker/docker/client"

	"droxy/config"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/errdefs"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/docker/go-connections/nat"
	"github.com/labstack/echo/v4"
)

var (
	// Docker IDs/refs may include sha256: prefixes, registries, slashes, @digests.
	idRe    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@+=-]{0,512}$`)
	nameRe  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	imageRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@+=-]{0,512}$`)
)

type API struct {
	s Settings
}

func NewAPI(s Settings) *API { return &API{s: s} }

func docker(c echo.Context) (*client.Client, error) {
	_ = c
	dc, err := config.EnsureDockerClient()
	if err != nil {
		return nil, err
	}
	return dc, nil
}

func dockerErr(c echo.Context, err error) error {
	return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "docker unavailable: " + err.Error()})
}

// Register mounts all agent routes under /api/v1. Health is public (used for
// liveness checks); all other endpoints require auth + read-only enforcement.
func (a *API) Register(e *echo.Echo, authMW echo.MiddlewareFunc, roMW echo.MiddlewareFunc) {
	e.GET("/api/v1/health", func(c echo.Context) error {
		return c.JSON(200, map[string]any{"ok": true, "readOnly": a.s.ReadOnly, "mtls": a.s.MTLS})
	})

	g := e.Group("/api/v1", authMW, roMW)
	g.GET("/info", a.info)
	g.GET("/stats", a.allStats) // docker-stats-style table + host totals

	g.GET("/containers", a.listContainers)
	g.POST("/containers", a.createContainer)
	g.GET("/containers/:id", a.inspectContainer)
	g.DELETE("/containers/:id", a.removeContainer)
	g.POST("/containers/:id/:action", a.containerAction)
	g.PATCH("/containers/:id", a.updateContainer)
	g.GET("/containers/:id/logs", a.logs)
	g.GET("/containers/:id/stats", a.stats)
	g.GET("/containers/:id/exec", a.exec) // websocket; needs DROXY_ALLOW_EXEC=true

	g.GET("/images", a.listImages)
	g.POST("/images/pull", a.pullImage)
	g.GET("/images/*", a.inspectImage)
	g.DELETE("/images/*", a.removeImage)

	g.GET("/networks", a.listNetworks)
	g.GET("/networks/:id", a.inspectNetwork)
	g.GET("/volumes", a.listVolumes)
	g.GET("/volumes/:id", a.inspectVolume)
}

func fail(c echo.Context, err error) error {
	code := http.StatusInternalServerError
	switch {
	case errdefs.IsNotFound(err):
		code = http.StatusNotFound
	case errdefs.IsConflict(err):
		code = http.StatusConflict
	case errdefs.IsInvalidParameter(err):
		code = http.StatusBadRequest
	}
	return c.JSON(code, map[string]string{"error": err.Error()})
}

func bad(c echo.Context, msg string) error {
	return c.JSON(http.StatusBadRequest, map[string]string{"error": msg})
}

func validID(c echo.Context) (string, bool) {
	id := c.Param("id")
	if id == "" {
		id = c.Param("*")
	}
	id = strings.TrimPrefix(id, "/")
	if v, err := url.PathUnescape(id); err == nil {
		id = v
	}
	id = strings.TrimSpace(id)
	if !idRe.MatchString(id) {
		_ = bad(c, "invalid id")
		return "", false
	}
	return id, true
}

// ---------- info ----------

func (a *API) info(c echo.Context) error {
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	info, err := dc.Info(c.Request().Context())
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, map[string]any{
		"name": info.Name, "serverVersion": info.ServerVersion, "os": info.OperatingSystem,
		"arch": info.Architecture, "cpus": info.NCPU, "memory": info.MemTotal,
		"containers": info.Containers, "running": info.ContainersRunning,
		"paused": info.ContainersPaused, "stopped": info.ContainersStopped, "images": info.Images,
		"readOnly": a.s.ReadOnly, "execEnabled": a.s.AllowExec && !a.s.ReadOnly,
	})
}

// ---------- containers ----------

func (a *API) listContainers(c echo.Context) error {
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	list, err := dc.ContainerList(c.Request().Context(), container.ListOptions{All: c.QueryParam("all") != "false"})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, list)
}

func (a *API) inspectContainer(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	res, err := dc.ContainerInspect(c.Request().Context(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, res)
}

type PortMap struct {
	HostIP        string `json:"hostIp"` // default 127.0.0.1
	HostPort      string `json:"hostPort"`
	ContainerPort string `json:"containerPort"`
	Proto         string `json:"proto"` // tcp (default) | udp
}

type CreateRequest struct {
	Name     string            `json:"name"`
	Image    string            `json:"image"`
	Tag      string            `json:"tag"`
	Cmd      []string          `json:"cmd"`
	Env      []string          `json:"env"`
	Labels   map[string]string `json:"labels"`
	Ports    []PortMap         `json:"ports"`
	Volumes  []string          `json:"volumes"` // "volume:/path[:ro]"; host paths need DROXY_ALLOW_BINDS
	Restart  string            `json:"restart"` // no|always|unless-stopped|on-failure
	MemoryMB int64             `json:"memoryMb"`
	CPUs     float64           `json:"cpus"`
	Start    bool              `json:"start"`
}

var restartPolicies = map[string]bool{"": true, "no": true, "always": true, "unless-stopped": true, "on-failure": true}

func (a *API) createContainer(c echo.Context) error {
	var req CreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 1<<20)).Decode(&req); err != nil {
		return bad(c, "invalid JSON body")
	}
	if !imageRe.MatchString(req.Image) {
		return bad(c, "invalid image")
	}
	if req.Name != "" && !nameRe.MatchString(req.Name) {
		return bad(c, "invalid container name")
	}
	if !restartPolicies[req.Restart] {
		return bad(c, "invalid restart policy")
	}
	ref := req.Image
	if req.Tag != "" && !strings.ContainsAny(ref[strings.LastIndex(ref, "/")+1:], ":@") {
		ref += ":" + req.Tag
	}

	exposed := nat.PortSet{}
	bindings := nat.PortMap{}
	for _, p := range req.Ports {
		proto := p.Proto
		if proto == "" {
			proto = "tcp"
		}
		if proto != "tcp" && proto != "udp" {
			return bad(c, "invalid port protocol")
		}
		if n, err := strconv.Atoi(p.ContainerPort); err != nil || n < 1 || n > 65535 {
			return bad(c, "invalid container port")
		}
		if p.HostPort != "" {
			if n, err := strconv.Atoi(p.HostPort); err != nil || n < 1 || n > 65535 {
				return bad(c, "invalid host port")
			}
		}
		ip := p.HostIP
		if ip == "" {
			ip = "127.0.0.1"
		}
		port := nat.Port(p.ContainerPort + "/" + proto)
		exposed[port] = struct{}{}
		bindings[port] = append(bindings[port], nat.PortBinding{HostIP: ip, HostPort: p.HostPort})
	}

	var mounts []mount.Mount
	for _, v := range req.Volumes {
		parts := strings.Split(v, ":")
		if len(parts) < 2 || len(parts) > 3 || !strings.HasPrefix(parts[1], "/") {
			return bad(c, "volume must be source:/target[:ro]")
		}
		m := mount.Mount{Source: parts[0], Target: parts[1], ReadOnly: len(parts) == 3 && parts[2] == "ro"}
		if strings.HasPrefix(parts[0], "/") {
			if !a.s.AllowBinds {
				return bad(c, "host path bind mounts are disabled on this agent")
			}
			if strings.Contains(parts[0], "docker.sock") {
				return bad(c, "mounting the docker socket is not allowed")
			}
			m.Type = mount.TypeBind
		} else {
			m.Type = mount.TypeVolume
		}
		mounts = append(mounts, m)
	}

	host := &container.HostConfig{
		PortBindings:  bindings,
		Mounts:        mounts,
		RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyMode(req.Restart)},
		Resources:     container.Resources{Memory: req.MemoryMB * 1024 * 1024, NanoCPUs: int64(req.CPUs * 1e9)},
		SecurityOpt:   []string{"no-new-privileges"},
	}
	cfg := &container.Config{Image: ref, Cmd: req.Cmd, Env: req.Env, Labels: req.Labels, ExposedPorts: exposed}

	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Minute)
	defer cancel()
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}

	if _, _, err := dc.ImageInspectWithRaw(ctx, ref); err != nil {
		rc, perr := dc.ImagePull(ctx, ref, image.PullOptions{})
		if perr != nil {
			return fail(c, perr)
		}
		_, _ = io.Copy(io.Discard, rc)
		rc.Close()
	}
	resp, err := dc.ContainerCreate(ctx, cfg, host, nil, nil, req.Name)
	if err != nil {
		return fail(c, err)
	}
	if req.Start {
		if err := dc.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
			return fail(c, err)
		}
	}
	return c.JSON(http.StatusCreated, map[string]any{"id": resp.ID, "warnings": resp.Warnings})
}

func (a *API) containerAction(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	ctx := c.Request().Context()
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	var err error
	switch c.Param("action") {
	case "start":
		err = dc.ContainerStart(ctx, id, container.StartOptions{})
	case "stop":
		err = dc.ContainerStop(ctx, id, container.StopOptions{})
	case "restart":
		err = dc.ContainerRestart(ctx, id, container.StopOptions{})
	case "pause":
		err = dc.ContainerPause(ctx, id)
	case "unpause":
		err = dc.ContainerUnpause(ctx, id)
	case "kill":
		err = dc.ContainerKill(ctx, id, "SIGKILL")
	case "rename":
		var body struct {
			Name string `json:"name"`
		}
		if json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096)).Decode(&body) != nil || !nameRe.MatchString(body.Name) {
			return bad(c, "invalid name")
		}
		err = dc.ContainerRename(ctx, id, body.Name)
	default:
		return bad(c, "unknown action")
	}
	if err != nil {
		return fail(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (a *API) updateContainer(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	var body struct {
		Restart  *string  `json:"restart"`
		MemoryMB *int64   `json:"memoryMb"`
		CPUs     *float64 `json:"cpus"`
	}
	if json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096)).Decode(&body) != nil {
		return bad(c, "invalid JSON body")
	}
	var up container.UpdateConfig
	if body.Restart != nil {
		if !restartPolicies[*body.Restart] {
			return bad(c, "invalid restart policy")
		}
		up.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyMode(*body.Restart)}
	}
	if body.MemoryMB != nil {
		up.Memory = *body.MemoryMB * 1024 * 1024
		up.MemorySwap = -1
	}
	if body.CPUs != nil {
		up.NanoCPUs = int64(*body.CPUs * 1e9)
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	if _, err := dc.ContainerUpdate(c.Request().Context(), id, up); err != nil {
		return fail(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (a *API) removeContainer(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	err := dc.ContainerRemove(c.Request().Context(), id, container.RemoveOptions{
		Force: c.QueryParam("force") == "true", RemoveVolumes: c.QueryParam("volumes") == "true",
	})
	if err != nil {
		return fail(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

type flushWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

func (fw flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	fw.f.Flush()
	return n, err
}

func (a *API) logs(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	tail := c.QueryParam("tail")
	if n, err := strconv.Atoi(tail); err != nil || n < 1 || n > 10000 {
		tail = "200"
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	ctx := c.Request().Context()
	info, err := dc.ContainerInspect(ctx, id)
	if err != nil {
		return fail(c, err)
	}
	rc, err := dc.ContainerLogs(ctx, id, container.LogsOptions{
		ShowStdout: true, ShowStderr: true, Tail: tail, Timestamps: true, Follow: c.QueryParam("follow") == "true",
	})
	if err != nil {
		return fail(c, err)
	}
	defer rc.Close()
	w := c.Response()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	var out io.Writer = w
	if f, ok := w.Writer.(http.Flusher); ok {
		out = flushWriter{w: w, f: f}
	}
	if info.Config.Tty {
		_, _ = io.Copy(out, rc)
	} else {
		_, _ = stdcopy.StdCopy(out, out, rc)
	}
	return nil
}

func (a *API) stats(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	res, err := dc.ContainerStatsOneShot(c.Request().Context(), id)
	if err != nil {
		return fail(c, err)
	}
	defer res.Body.Close()
	return c.Stream(http.StatusOK, "application/json", io.LimitReader(res.Body, 1<<20))
}

// ---------- images / networks / volumes ----------

func (a *API) listImages(c echo.Context) error {
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	list, err := dc.ImageList(c.Request().Context(), image.ListOptions{})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, list)
}

func (a *API) inspectImage(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	res, _, err := dc.ImageInspectWithRaw(c.Request().Context(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, res)
}
func (a *API) pullImage(c echo.Context) error {
	var body struct {
		Image string `json:"image"`
		Tag   string `json:"tag"`
	}
	if json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096)).Decode(&body) != nil || !imageRe.MatchString(body.Image) {
		return bad(c, "invalid image")
	}
	ref := body.Image
	if body.Tag != "" {
		ref += ":" + body.Tag
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Minute)
	defer cancel()
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	rc, err := dc.ImagePull(ctx, ref, image.PullOptions{})
	if err != nil {
		return fail(c, err)
	}
	defer rc.Close()
	_, _ = io.Copy(io.Discard, rc)
	return c.JSON(200, map[string]string{"pulled": ref})
}

func (a *API) removeImage(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	_, err := dc.ImageRemove(c.Request().Context(), id, image.RemoveOptions{Force: c.QueryParam("force") == "true", PruneChildren: true})
	if err != nil {
		return fail(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (a *API) listNetworks(c echo.Context) error {
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	list, err := dc.NetworkList(c.Request().Context(), network.ListOptions{})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, list)
}

func (a *API) inspectNetwork(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	res, err := dc.NetworkInspect(c.Request().Context(), id, network.InspectOptions{})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, res)
}
func (a *API) listVolumes(c echo.Context) error {
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	res, err := dc.VolumeList(c.Request().Context(), volume.ListOptions{Filters: filters.NewArgs()})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, res.Volumes)
}

func (a *API) inspectVolume(c echo.Context) error {
	id, ok := validID(c)
	if !ok {
		return nil
	}
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	res, err := dc.VolumeInspect(c.Request().Context(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(200, res)
}
