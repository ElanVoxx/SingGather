package main

import (
	"encoding/json"
	"log"
	"slices"
	"time"
)

// One bounded checkpoint per minute, not a database write per sample. Endpoint
// fingerprints prevent a replaced destination from inheriting the previous graph.
type chartSnapshot struct {
	Network [][3]int64            `json:"network"`
	Latency map[string][][2]int64 `json:"latency"`
}

func chartKey(id, key, endpoint string) string { return hash(id + "\x00" + key + "\x00" + endpoint) }
func recent(points [][2]int64, now int64) [][2]int64 {
	points = points[max(0, len(points)-12):]
	for len(points) > 0 && points[0][0] < now-7200 {
		points = points[1:]
	}
	return points
}
func (s *server) saveCharts() {
	meter.Lock()
	snap := chartSnapshot{Network: slices.Clone(meter.history), Latency: map[string][][2]int64{}}
	meter.Unlock()
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, rep := range s.reports {
		for k, points := range rep.Latency {
			end := rep.Endpoints[k]
			if end != "" {
				if tail := recent(points, now); len(tail) > 0 {
					snap.Latency[chartKey(id, k, end)] = tail
				}
			}
		}
	}
	b, err := json.Marshal(snap)
	if err == nil {
		_, err = s.db.Exec(`INSERT INTO chart_cache VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, b)
	}
	if err != nil {
		log.Print("chart checkpoint failed: ", err)
	}
}
func (s *server) restoreCharts() {
	var raw []byte
	var snap chartSnapshot
	if s.db.QueryRow(`SELECT data FROM chart_cache WHERE id=1`).Scan(&raw) != nil || json.Unmarshal(raw, &snap) != nil {
		return
	}
	now := time.Now().Unix()
	meter.Lock()
	meter.history = networkTail(snap.Network, now)
	meter.Unlock()
	for _, a := range s.Nodes {
		if a.Role != "agent" {
			continue
		}
		rep := &report{Latency: map[string][][2]int64{}}
		rep.track(s.desired(a, 3))
		for key, end := range rep.Endpoints {
			points := recent(snap.Latency[chartKey(a.ID, key, end)], now)
			if len(points) > 0 && points[len(points)-1][0] <= now {
				rep.Latency[key] = points
			}
		}
		if len(rep.Latency) > 0 {
			s.reports[a.ID] = rep
		}
	}
}
func networkTail(points [][3]int64, now int64) [][3]int64 {
	points = points[max(0, len(points)-60):]
	for len(points) > 0 && points[0][2] < now-180 {
		points = points[1:]
	}
	if len(points) > 0 && points[len(points)-1][2] > now {
		return nil
	}
	return points
}
