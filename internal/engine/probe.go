package engine

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Only measure destinations in the active sing-box file, never a panel command.
type exitEndpoint struct {
	Tag  string `json:"tag"`
	Host string `json:"server"`
	Port int    `json:"server_port"`
}
type measurement struct {
	rev, target string
	ms          int64
}
type sampler struct {
	dir     string
	rev     string
	exits   []exitEndpoint
	due     map[string]time.Time
	pending chan measurement
}

func (s *sampler) report(f url.Values, rev string) {
	if rev == "" {
		return
	}
	if s.pending != nil {
		select {
		case m := <-s.pending:
			s.pending = nil
			if m.rev == rev {
				f.Set("probe_target", m.target)
				f.Set("probe_ms", strconv.FormatInt(m.ms, 10))
			}
		default:
			return
		}
	}
	if s.rev != rev {
		data, err := os.ReadFile(filepath.Join(s.dir, live))
		var cfg struct {
			Outbounds []exitEndpoint `json:"outbounds"`
		}
		if err != nil || json.Unmarshal(data, &cfg) != nil {
			return
		}
		next := map[string]time.Time{}
		s.exits = nil
		for _, o := range cfg.Outbounds {
			if !strings.HasPrefix(o.Tag, "exit-") || o.Host == "" || o.Port < 1 || o.Port > 65535 {
				continue
			}
			s.exits = append(s.exits, o)
			next[o.Tag] = s.due[o.Tag]
		}
		s.rev, s.due = rev, next
	}
	now := time.Now()
	var pick *exitEndpoint
	for i, o := range s.exits {
		if !now.Before(s.due[o.Tag]) && (pick == nil || s.due[o.Tag].Before(s.due[pick.Tag])) {
			pick = &s.exits[i]
		}
	}
	if pick == nil {
		return
	}
	s.due[pick.Tag] = now.Add(5 * time.Minute)
	s.pending = make(chan measurement, 1)
	go func(o exitEndpoint, ch chan measurement) {
		start := time.Now()
		c, err := net.DialTimeout("tcp", net.JoinHostPort(o.Host, strconv.Itoa(o.Port)), 3*time.Second)
		ms := int64(-1)
		if err == nil {
			ms = max(1, time.Since(start).Milliseconds())
			c.Close()
		}
		ch <- measurement{rev, strings.TrimPrefix(o.Tag, "exit-"), ms}
	}(*pick, s.pending)
}
