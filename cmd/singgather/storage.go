package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	_ "modernc.org/sqlite"
)

// Counts for all but the last row; new servers append to the last row.
// URL occupies a display slot only and never becomes an Agent.
type TabLayout struct {
	URL  int   `json:"url"`
	Rows []int `json:"rows"`
}
type Prefs struct {
	Tabs     *TabLayout `json:"tabs,omitempty"`
	Hours    int        `json:"hours"`
	Attempts int        `json:"attempts"`
	Idle     int        `json:"idle"`
	Sharing  bool       `json:"sharing"`
	Secure   bool       `json:"secure"`
	Entry    string     `json:"entry"`
}
type Rule struct {
	Name     string   `json:"name"`
	Items    []string `json:"domains"`
	Public   bool     `json:"public"`
	Revision string   `json:"revision"`
	Binary   []byte   `json:"binary,omitempty"`
}
type State struct {
	Nodes    Nodes
	Prefs    Prefs
	Rules    map[string]Rule
	Password string
}

func blank() State {
	return State{Nodes: Nodes{}, Prefs: Prefs{Hours: 8, Attempts: 5, Idle: 30, Sharing: true, Secure: true}, Rules: map[string]Rule{}}
}
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000; PRAGMA secure_delete=ON; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS latency_cache (id INTEGER PRIMARY KEY CHECK(id=1), data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS chart_cache (id INTEGER PRIMARY KEY CHECK(id=1), data BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS settings (id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL, prefs TEXT NOT NULL, password TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS nodes (id TEXT PRIMARY KEY, position INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS rules (name TEXT PRIMARY KEY, body TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func (s State) save(db *sql.DB) error { return s.persist(db, false) }
func (s State) persist(db *sql.DB, resetCharts bool) error {
	if err := s.Nodes.valid(); err != nil {
		return err
	}
	if s.Password == "" {
		return errors.New("管理员未初始化")
	}
	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if resetCharts {
		if _, e = tx.Exec("DELETE FROM chart_cache; DELETE FROM latency_cache"); e != nil {
			return e
		}
	}
	p, _ := json.Marshal(s.Prefs)
	if _, e = tx.Exec(`INSERT INTO settings VALUES(1,2,?,?) ON CONFLICT(id) DO UPDATE SET prefs=excluded.prefs,password=excluded.password`, string(p), s.Password); e != nil {
		return e
	}
	nodeIDs := make(map[string]bool, len(s.Nodes))
	for _, n := range s.Nodes {
		nodeIDs[n.ID] = true
	}
	for _, table := range []struct {
		name, key string
	}{{"nodes", "id"}, {"rules", "name"}} {
		rows, e := tx.Query("SELECT " + table.key + " FROM " + table.name)
		if e != nil {
			return e
		}
		var removed []string
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				rows.Close()
				return err
			}
			_, has := s.Rules[k]
			if (table.name == "nodes" && !nodeIDs[k]) || (table.name == "rules" && !has) {
				removed = append(removed, k)
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		for _, key := range removed {
			if _, e = tx.Exec("DELETE FROM "+table.name+" WHERE "+table.key+"=?", key); e != nil {
				return e
			}
		}
	}
	for i, n := range s.Nodes {
		data, err := json.Marshal(n)
		if err != nil {
			return err
		}
		if _, e = tx.Exec(`INSERT INTO nodes VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET position=excluded.position,body=excluded.body WHERE position!=excluded.position OR body!=excluded.body`, n.ID, i, string(data)); e != nil {
			return e
		}
	}
	for k, r := range s.Rules {
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, e = tx.Exec(`INSERT INTO rules VALUES(?,?) ON CONFLICT(name) DO UPDATE SET body=excluded.body WHERE body!=excluded.body`, k, string(data)); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func load(db *sql.DB) (State, error) {
	s := blank()
	var data []byte
	err := db.QueryRow("SELECT prefs,password FROM settings WHERE id=1 AND version=2").Scan(&data, &s.Password)
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(data, &s.Prefs); err != nil {
		return s, err
	}
	for _, q := range []string{"SELECT body FROM nodes ORDER BY position", "SELECT body FROM rules"} {
		rows, e := db.Query(q)
		if e != nil {
			return s, e
		}
		for rows.Next() {
			if err = rows.Scan(&data); err != nil {
				break
			}
			if q == "SELECT body FROM rules" {
				var r Rule
				err = json.Unmarshal(data, &r)
				s.Rules[r.Name] = r
			} else {
				var n Node
				err = json.Unmarshal(data, &n)
				s.Nodes = append(s.Nodes, &n)
			}
			if err != nil {
				break
			}
		}
		rows.Close()
		if err != nil {
			return s, err
		}
		if e = rows.Err(); e != nil {
			return s, e
		}
	}
	return s, s.Nodes.valid()
}
