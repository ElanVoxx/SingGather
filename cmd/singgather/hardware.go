package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var meter struct {
	sync.Mutex
	t                 time.Time
	cpu, idle, rx, tx int64
	history           [][3]int64
	last              M
}

func text(path string) string {
	b, _ := os.ReadFile("/proc/" + path)
	return strings.TrimSpace(string(b))
}
func integer(v string) int64 { i, _ := strconv.ParseInt(v, 10, 64); return i }
func (s *server) sampleHardware(ctx context.Context) {
	defer s.saveCharts()
	checkpoint := time.NewTicker(time.Minute)
	defer checkpoint.Stop()
	hardware()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			hardware()
		case <-checkpoint.C:
			s.saveCharts()
		}
	}
}
func hardware() M {
	meter.Lock()
	defer meter.Unlock()
	dt := time.Since(meter.t).Seconds()
	if dt < 2 {
		return meter.last
	}
	m := M{"cores": runtime.NumCPU(), "arch": runtime.GOARCH, "system": runtime.GOOS + " " + text("sys/kernel/osrelease"), "model": runtime.GOARCH}
	mem := map[string]int64{}
	for _, line := range strings.Split(text("meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) > 1 {
			mem[strings.TrimSuffix(f[0], ":")] = integer(f[1]) * 1024
		}
	}
	m["ram"] = mem["MemTotal"]
	m["memory"] = mem["MemTotal"] - mem["MemAvailable"]
	m["swap"] = mem["SwapTotal"]
	m["swap_used"] = mem["SwapTotal"] - mem["SwapFree"]
	m["disk"], m["used"] = disk()
	for _, line := range strings.Split(text("cpuinfo"), "\n") {
		if strings.HasPrefix(line, "model name") {
			_, v, _ := strings.Cut(line, ":")
			m["model"] = strings.TrimSpace(v)
			break
		}
	}
	if load := strings.Fields(text("loadavg")); len(load) >= 3 {
		m["load"] = load[:3]
	}
	if f := strings.Fields(text("uptime")); len(f) > 0 {
		u, _, _ := strings.Cut(f[0], ".")
		m["uptime"] = integer(u)
	}
	if f := strings.Fields(text("stat")); len(f) > 8 {
		var total int64
		for _, v := range f[1:9] {
			total += integer(v)
		}
		idle := integer(f[4]) + integer(f[5])
		if total > meter.cpu {
			m["cpu"] = 100 - 100*(idle-meter.idle)/(total-meter.cpu)
		}
		meter.cpu, meter.idle = total, idle
	}
	var rx, tx int64
	for _, row := range strings.Split(text("net/dev"), "\n") {
		name, v, ok := strings.Cut(strings.TrimSpace(row), ":")
		if !ok || strings.HasPrefix(name, "lo") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") {
			continue
		}
		if f := strings.Fields(v); len(f) > 8 {
			rx += integer(f[0])
			tx += integer(f[8])
		}
	}
	if !meter.t.IsZero() {
		x, y := max(0, int64(float64(rx-meter.rx)/dt)), max(0, int64(float64(tx-meter.tx)/dt))
		m["rx"], m["tx"] = x, y
		meter.history = append(meter.history, [3]int64{x, y, time.Now().Unix()})
		if len(meter.history) > 60 {
			meter.history = meter.history[1:]
		}
	}
	meter.rx, meter.tx, meter.t = rx, tx, time.Now()
	meter.history = networkTail(meter.history, time.Now().Unix())
	m["history"] = slices.Clone(meter.history)
	meter.last = m
	return m
}
func checkVersion(w http.ResponseWriter) {
	c := http.Client{Timeout: 8 * time.Second}
	r, err := c.Get("https://api.github.com/repos/SagerNet/sing-box/releases/latest")
	if err == nil {
		defer r.Body.Close()
		var v struct {
			Tag string `json:"tag_name"`
		}
		if json.NewDecoder(r.Body).Decode(&v) == nil && v.Tag != "" {
			jsonOut(w, M{"version": strings.TrimPrefix(v.Tag, "v")})
			return
		}
	}
	fail(w, 502, "版本查询失败")
}
