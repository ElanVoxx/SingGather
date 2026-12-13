package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"time"
)

type Prefs struct {
	Hours    int  `json:"hours"`
	Attempts int  `json:"attempts"`
	Idle     int  `json:"idle"`
	Sharing  bool `json:"sharing"`
	Secure   bool `json:"secure"`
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
	return State{Nodes: Nodes{}, Prefs: Prefs{8, 5, 30, true, false}, Rules: map[string]Rule{}}
}
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000; PRAGMA secure_delete=ON; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS settings (id INTEGER PRIMARY KEY CHECK(id=1),version INTEGER NOT NULL, prefs TEXT NOT NULL, password TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS nodes (id TEXT PRIMARY KEY, position INTEGER NOT NULL, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS rules (name TEXT PRIMARY KEY, body TEXT NOT NULL);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func (s State) save(db *sql.DB) error {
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
	p, _ := json.Marshal(s.Prefs)
	if _, e = tx.Exec(`INSERT INTO settings VALUES(1,2,?,?) ON CONFLICT(id) DO UPDATE SET prefs=excluded.prefs,password=excluded.password`, string(p), s.Password); e != nil {
		return e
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
			if (table.name == "nodes" && s.Nodes.get(k) == nil) || (table.name == "rules" && !has) {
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

// Decode the ordered v1 snapshot without passing through an unordered Go map.
func importV1(root string, data []byte) (State, error) {
	s := blank()
	d := json.NewDecoder(bytes.NewReader(data))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') || !json.Valid(data) {
		return s, errors.New("v1 数据格式无效")
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return s, err
		}
		var n Node
		if err = d.Decode(&n); err != nil {
			return s, err
		}
		n.ID = key.(string)
		s.Nodes = append(s.Nodes, &n)
	}
	read := func(path string, v any) error {
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		return json.Unmarshal(b, v)
	}
	var auth struct{ Hash string }
	if err := read(filepath.Join(root, "auth.json"), &auth); err != nil {
		return s, err
	}
	s.Password = auth.Hash
	if e := read(filepath.Join(root, "preferences.json"), &s.Prefs); e != nil && !os.IsNotExist(e) {
		return s, e
	}
	paths, err := filepath.Glob(filepath.Join(root, "rulesets", "*.json"))
	if err != nil {
		return s, err
	}
	for _, p := range paths {
		var r Rule
		if e := read(p, &r); e != nil {
			return s, e
		}
		if !slug.MatchString(r.Name) || filepath.Base(p) != r.Name+".json" || !bytes.HasPrefix(r.Binary, []byte("SRS")) {
			return s, errors.New("规则集无效，取消导入")
		}
		s.Rules[r.Name] = r
	}
	return s, s.Nodes.valid()
}
func migrateV1(src, dst, dsn string) error {
	var data []byte
	var err error
	if dsn != "" {
		db, e := sql.Open("postgres", dsn)
		if e != nil {
			return e
		}
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return e
		}
		defer tx.Rollback()
		err = tx.QueryRowContext(ctx, "SELECT nodes::text FROM sg_state WHERE id=1").Scan(&data)
	} else {
		data, err = os.ReadFile(filepath.Join(src, "nodes.json"))
	}
	if err != nil {
		return err
	}
	state, err := importV1(src, data)
	if err != nil {
		return err
	}
	dest, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	dest.Close()
	ok := false
	defer func() {
		if !ok {
			os.Remove(dst)
		}
	}()
	db, err := openDB(dst)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = state.save(db); err != nil {
		return err
	}
	round, err := load(db)
	if err != nil {
		return err
	}
	a, _ := json.Marshal(state)
	b, _ := json.Marshal(round)
	if !bytes.Equal(a, b) {
		return errors.New("迁移校验失败")
	}
	ok = true
	fmt.Printf("只读导入并核对 %d 条服务器/节点记录、%d 组规则。\n", len(round.Nodes), len(round.Rules))
	return nil
}
