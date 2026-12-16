package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
)

// Keep SQLite positions in insertion order. Display rank is independent. Caller
// holds s.mu and publishes the replacement only after the transaction commits.
func (s *server) commitNodes(next State) error {
	before := make(map[string]*Node, len(s.savedNodes))
	for _, n := range s.savedNodes {
		before[n.ID] = n
	}
	after := make(map[string]*Node, len(next.Nodes))
	for _, n := range next.Nodes {
		after[n.ID] = n
	}
	touched := map[string]bool{}
	exits := map[string]bool{}
	mark := func(n *Node, ns map[string]*Node) {
		if n == nil {
			return
		}
		if n.Role == "agent" {
			touched[n.ID] = true
			return
		}
		if n.Agent != "" {
			touched[n.Agent] = true
		}
		if n.Role == "exit" {
			exits[n.ID] = true
		}
		if target := ns[n.Target]; target != nil && target.Agent != "" {
			touched[target.Agent] = true
		}
	}
	changed := map[string]bool{}
	for id, n := range after {
		old := before[id]
		if reflect.DeepEqual(old, n) {
			continue
		}
		changed[id] = true
		if old != nil {
			a, b := *old, *n
			a.Name, a.Note, a.Rank, a.Panel, a.Hash, a.IP = b.Name, b.Note, b.Rank, b.Panel, b.Hash, b.IP
			a.PendingHash, a.PendingUntil = b.PendingHash, b.PendingUntil
			if reflect.DeepEqual(a, b) {
				continue
			}
		}
		mark(old, before)
		mark(n, after)
	}
	for id, n := range before {
		if after[id] == nil {
			mark(n, before)
		}
	}
	for _, n := range next.Nodes {
		if exits[n.Target] {
			touched[n.Agent] = true
		}
	}
	if err := next.Nodes.validate(false); err != nil {
		return err
	}
	compiled := map[string]Desired{}
	notify := map[string]bool{}
	for id := range touched {
		old, n := before[id], after[id]
		if n == nil {
			notify[id] = true
			continue
		}
		d, err := next.Nodes.config(n, true, true)
		if err != nil {
			return err
		}
		compiled[id] = d
		if old == nil {
			notify[id] = true
			continue
		}
		prev := s.desired(old, 3)
		if d.Rev != prev.Rev || d.Generation != prev.Generation || d.Paused != prev.Paused {
			notify[id] = true
		}
	}
	layoutChanged := !reflect.DeepEqual(s.Prefs.Tabs, next.Prefs.Tabs)
	if !layoutChanged && len(changed) == 0 && len(before) == len(after) {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if layoutChanged {
		b, e := json.Marshal(next.Prefs)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(`UPDATE settings SET prefs=? WHERE id=1`, string(b)); e != nil {
			return e
		}
	}
	for id := range before {
		if after[id] == nil {
			if _, err = tx.Exec(`DELETE FROM nodes WHERE id=?`, id); err != nil {
				return err
			}
		}
	}
	for _, n := range next.Nodes {
		if !changed[n.ID] {
			continue
		}
		body, e := json.Marshal(n)
		if e != nil {
			return e
		}
		if before[n.ID] == nil {
			_, err = tx.Exec(`INSERT INTO nodes(id,position,body) VALUES(?,(SELECT COALESCE(MAX(position),-1)+1 FROM nodes),?)`, n.ID, string(body))
		} else {
			_, err = tx.Exec(`UPDATE nodes SET body=? WHERE id=?`, string(body), n.ID)
		}
		if err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.State = next
	s.savedNodes = next.Nodes
	s.revision++
	for id := range touched {
		for mask := 0; mask < 4; mask++ {
			delete(s.cache, fmt.Sprintf("%s/%d", id, mask))
		}
		if after[id] == nil {
			delete(s.reports, id)
			delete(s.tickets, id)
			continue
		}
		d := compiled[id]
		s.cache[id+"/3"] = d
		if r := s.reports[id]; r != nil && notify[id] {
			r.track(d)
			r.Status = "待下发"
		}
	}
	for id := range before {
		if after[id] == nil {
			delete(s.tickets, id)
		}
	}
	if notify["local"] {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	if len(notify) > 0 {
		s.latencyDirty = true
	}
	for id := range notify {
		if id != "local" {
			s.hub.notify(id)
		}
	}
	return nil
}

func writeRule(db *sql.DB, key string, r Rule, remove bool) error {
	if remove {
		_, e := db.Exec(`DELETE FROM rules WHERE name=?`, key)
		return e
	}
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	_, e = db.Exec(`INSERT INTO rules(name,body) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET body=excluded.body`, key, string(b))
	return e
}
