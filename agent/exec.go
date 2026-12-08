package agent

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"
)

// Only plain shells may be started; arbitrary commands are not accepted.
var allowedShells = map[string]bool{"/bin/sh": true, "/bin/bash": true, "/bin/ash": true, "sh": true, "bash": true, "ash": true}

var upgrader = websocket.Upgrader{
	ReadBufferSize: 4096, WriteBufferSize: 4096,
	// Native clients send no Origin header; browsers do, so cross-site pages are refused.
	CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" },
}

func dim(c echo.Context, name string, def uint) uint {
	n, err := strconv.Atoi(c.QueryParam(name))
	if err != nil || n < 1 || n > 1000 {
		return def
	}
	return uint(n)
}

// exec opens an interactive TTY shell inside a running container over a websocket.
// Frames: binary = terminal bytes (both directions); text = JSON control, e.g.
// {"type":"resize","cols":120,"rows":30} from the client.
func (a *API) exec(c echo.Context) error {
	if !a.s.AllowExec {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "exec is disabled on this agent (set DROXY_ALLOW_EXEC=true)"})
	}
	if a.s.ReadOnly {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "agent is in read-only mode"})
	}
	id, ok := validID(c)
	if !ok {
		return nil
	}
	shell := c.QueryParam("shell")
	if shell == "" {
		shell = "/bin/sh"
	}
	if !allowedShells[shell] {
		return bad(c, "shell not allowed")
	}
	cols, rows := dim(c, "cols", 80), dim(c, "rows", 24)

	ctx := c.Request().Context()
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	info, err := dc.ContainerInspect(ctx, id)
	if err != nil {
		return fail(c, err)
	}
	if !info.State.Running {
		return c.JSON(http.StatusConflict, map[string]string{"error": "container is not running"})
	}
	ex, err := dc.ContainerExecCreate(ctx, id, container.ExecOptions{
		AttachStdin: true, AttachStdout: true, AttachStderr: true, Tty: true,
		Cmd: []string{shell}, Env: []string{"TERM=xterm-256color"},
	})
	if err != nil {
		return fail(c, err)
	}
	hj, err := dc.ContainerExecAttach(ctx, ex.ID, container.ExecAttachOptions{Tty: true, ConsoleSize: &[2]uint{rows, cols}})
	if err != nil {
		return fail(c, err)
	}
	defer hj.Close()

	ws, err := upgrader.Upgrade(c.Response(), c.Request(), nil)
	if err != nil {
		return nil // Upgrade already wrote the error response
	}
	defer ws.Close()

	start := time.Now()
	ip := clientIP(c.Request())
	log.Printf("[Audit] ip=%s EXEC start container=%s shell=%s", ip, info.Name, shell)
	defer func() {
		log.Printf("[Audit] ip=%s EXEC end container=%s duration=%s", ip, info.Name, time.Since(start).Round(time.Second))
	}()

	// Dead peers are detected via ping/pong; the read deadline is extended on each pong.
	const pongWait = 90 * time.Second
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(pongWait)) })
	ws.SetReadLimit(1 << 16)

	var wmu sync.Mutex
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				wmu.Lock()
				_ = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
				wmu.Unlock()
			case <-stop:
				return
			}
		}
	}()

	// container -> client
	go func() {
		defer ws.Close() // unblocks the read loop below when the shell exits
		buf := make([]byte, 4096)
		for {
			n, err := hj.Reader.Read(buf)
			if n > 0 {
				wmu.Lock()
				werr := ws.WriteMessage(websocket.BinaryMessage, buf[:n])
				wmu.Unlock()
				if werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// client -> container
	for {
		mt, data, err := ws.ReadMessage()
		if err != nil {
			break
		}
		switch mt {
		case websocket.BinaryMessage:
			if _, err := hj.Conn.Write(data); err != nil {
				close(stop)
				return nil
			}
		case websocket.TextMessage:
			var m struct {
				Type       string `json:"type"`
				Cols, Rows uint
			}
			if json.Unmarshal(data, &m) == nil && m.Type == "resize" && m.Cols > 0 && m.Rows > 0 && m.Cols < 1000 && m.Rows < 1000 {
				_ = dc.ContainerExecResize(ctx, ex.ID, container.ResizeOptions{Height: m.Rows, Width: m.Cols})
			}
		}
	}
	close(stop)
	return nil
}
