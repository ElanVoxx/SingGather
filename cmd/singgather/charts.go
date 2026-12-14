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
	Latency map[string][][2]int64 `json:"latency,omitempty"`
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
	snap := chartSnapshot{Network: slices.Clone(meter.history)}
	meter.Unlock()
	now := time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	dirty := !s.latencyReady || s.latencyDirty || (s.nextExpiry > 0 && now >= s.nextExpiry)
	tx, err := s.db.Begin()
	if err != nil {
		log.Print("chart checkpoint: ", err)
		return
	}
	defer tx.Rollback()
	network, _ := json.Marshal(snap)
	_, err = tx.Exec(`INSERT INTO chart_cache VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data WHERE data!=excluded.data`, network)
	var expiry int64
	if err == nil && dirty {
		latency := map[string][][2]int64{}
		for id, rep := range s.reports {
			for k, points := range rep.Latency {
				end := rep.Endpoints[k]
				tail := recent(points, now)
				if end == "" || len(tail) == 0 {
					delete(rep.Latency, k)
					continue
				}
				latency[chartKey(id, k, end)] = tail
				if t := tail[0][0] + 7201; expiry == 0 || t < expiry {
					expiry = t
				}
			}
		}
		b, _ := json.Marshal(latency)
		_, err = tx.Exec(`INSERT INTO latency_cache VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data WHERE data!=excluded.data`, b)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		log.Print("chart checkpoint failed: ", err)
		return
	}
	if dirty {
		s.nextExpiry = expiry
		s.latencyDirty = false
		s.latencyReady = true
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
	// Older snapshots stored both series in chart_cache.
	if s.db.QueryRow(`SELECT data FROM latency_cache WHERE id=1`).Scan(&raw) == nil {
		snap.Latency = nil
		if json.Unmarshal(raw, &snap.Latency) != nil {
			return
		}
	}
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
