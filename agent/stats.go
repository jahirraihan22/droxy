package agent

import (
	"context"
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/labstack/echo/v4"
)

// ContainerStat mirrors the columns of
// `docker stats --no-stream --format "table {{.Name}}\t{{.MemUsage}}\t{{.MemPerc}}\t{{.CPUPerc}}"`.
type ContainerStat struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CPUPercent float64 `json:"cpuPercent"` // 100 = one full core, like docker stats
	MemUsage   uint64  `json:"memUsage"`   // bytes, excluding reclaimable page cache (as docker does)
	MemLimit   uint64  `json:"memLimit"`
	MemPercent float64 `json:"memPercent"`
}

type HostStat struct {
	CPUs         int      `json:"cpus"`
	MemTotal     uint64   `json:"memTotal"`
	MemAvailable uint64   `json:"memAvailable"`
	MemUsed      uint64   `json:"memUsed"`
	CPUPercent   *float64 `json:"cpuPercent,omitempty"` // whole-host utilisation, 0-100
	Load1        *float64 `json:"load1,omitempty"`
	Load5        *float64 `json:"load5,omitempty"`
	Load15       *float64 `json:"load15,omitempty"`
	Procfs       bool     `json:"procfs"` // false when /proc is unavailable (host figures then come from docker only)
}

// docker CLI's calculation: usage minus inactive file cache.
func memUsage(m container.MemoryStats) uint64 {
	if v, ok := m.Stats["total_inactive_file"]; ok && v < m.Usage { // cgroup v1
		return m.Usage - v
	}
	if v, ok := m.Stats["inactive_file"]; ok && v < m.Usage { // cgroup v2
		return m.Usage - v
	}
	return m.Usage
}

func cpuPercent(s *container.StatsResponse) float64 {
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	online := float64(s.CPUStats.OnlineCPUs)
	if online == 0 {
		online = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if cpuDelta > 0 && sysDelta > 0 && online > 0 {
		return cpuDelta / sysDelta * online * 100
	}
	return 0
}

// ---- host figures from /proc (the host's, even when the agent runs in a container) ----

func readMeminfo() (total, available uint64, ok bool) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		}
	}
	return total, available, total > 0
}

// readCPUTimes returns (busy, total) jiffies from the aggregate "cpu" line of /proc/stat.
func readCPUTimes() (busy, total uint64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0, false
	}
	var idle uint64
	for i, s := range f[1:] {
		if i >= 8 { // guest times are already counted in user/nice
			break
		}
		v, _ := strconv.ParseUint(s, 10, 64)
		total += v
		if i == 3 || i == 4 { // idle, iowait
			idle += v
		}
	}
	return total - idle, total, true
}

func readLoadavg() (l1, l5, l15 *float64) {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return
	}
	p := func(s string) *float64 {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil
		}
		return &v
	}
	return p(f[0]), p(f[1]), p(f[2])
}

// allStats returns per-container usage for every running container plus host totals.
// Docker's one-shot stats carry no CPU baseline, so each container is sampled with
// stream=false (the daemon takes two samples ~1s apart), concurrently.
func (a *API) allStats(c echo.Context) error {
	dc, derr := docker(c)
	if derr != nil {
		return dockerErr(c, derr)
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 25*time.Second)
	defer cancel()

	info, err := dc.Info(ctx)
	if err != nil {
		return fail(c, err)
	}
	list, err := dc.ContainerList(ctx, container.ListOptions{}) // running only
	if err != nil {
		return fail(c, err)
	}

	hostBusy0, hostTotal0, hostOK := readCPUTimes()
	started := time.Now()

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results = make([]ContainerStat, 0, len(list))
		sem     = make(chan struct{}, 8) // cap concurrent samples
	)
	for _, ctr := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func(id string) {
			defer wg.Done()
			defer func() { <-sem }()
			r, err := dc.ContainerStats(ctx, id, false)
			if err != nil {
				return // container vanished or is unreadable: skip it
			}
			defer r.Body.Close()
			var s container.StatsResponse
			if json.NewDecoder(r.Body).Decode(&s) != nil {
				return
			}
			st := ContainerStat{ID: s.ID, Name: strings.TrimPrefix(s.Name, "/"), CPUPercent: cpuPercent(&s), MemUsage: memUsage(s.MemoryStats), MemLimit: s.MemoryStats.Limit}
			if st.MemLimit > 0 {
				st.MemPercent = float64(st.MemUsage) / float64(st.MemLimit) * 100
			}
			mu.Lock()
			results = append(results, st)
			mu.Unlock()
		}(ctr.ID)
	}
	wg.Wait()
	sort.Slice(results, func(i, j int) bool { return results[i].Name < results[j].Name })

	host := HostStat{CPUs: info.NCPU, MemTotal: uint64(info.MemTotal)}
	if total, avail, ok := readMeminfo(); ok {
		host.Procfs, host.MemTotal, host.MemAvailable = true, total, avail
		host.MemUsed = total - avail
	}
	if hostOK {
		if time.Since(started) < 500*time.Millisecond { // need a measurable interval
			select {
			case <-time.After(500*time.Millisecond - time.Since(started)):
			case <-ctx.Done():
			}
		}
		if busy1, total1, ok := readCPUTimes(); ok && total1 > hostTotal0 {
			p := float64(busy1-hostBusy0) / float64(total1-hostTotal0) * 100
			host.CPUPercent = &p
		}
	}
	host.Load1, host.Load5, host.Load15 = readLoadavg()

	var sumCPU float64
	var sumMem uint64
	for _, r := range results {
		sumCPU += r.CPUPercent
		sumMem += r.MemUsage
	}
	return c.JSON(200, map[string]any{
		"host":       host,
		"containers": results,
		"totals":     map[string]any{"containers": len(results), "cpuPercent": sumCPU, "memUsage": sumMem},
	})
}
