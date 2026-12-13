package main

import (
	"context"
	"database/sql"
)

// Keep the v0 single-row API available to a rolled-back binary. Persist each
// server and node separately, and keep insertion order distinct from UI rank.
const schemaV1 = `
CREATE TABLE sg_servers (id text PRIMARY KEY, position bigint NOT NULL, body jsonb NOT NULL);
CREATE TABLE sg_nodes (id text PRIMARY KEY, position bigint NOT NULL, body jsonb NOT NULL);
CREATE FUNCTION sg_replace(snapshot json) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 IF json_typeof(snapshot) IS DISTINCT FROM 'object' THEN RAISE EXCEPTION 'invalid snapshot'; END IF;
 INSERT INTO sg_servers AS old(id,position,body)
 SELECT key,ord,value::jsonb FROM json_each(snapshot) WITH ORDINALITY AS item(key,value,ord) WHERE value->>'role'='agent'
 ON CONFLICT(id) DO UPDATE SET position=excluded.position,body=excluded.body
 WHERE (old.position,old.body) IS DISTINCT FROM (excluded.position,excluded.body);
 INSERT INTO sg_nodes AS old(id,position,body)
 SELECT key,ord,value::jsonb FROM json_each(snapshot) WITH ORDINALITY AS item(key,value,ord) WHERE (value->>'role') IS DISTINCT FROM 'agent'
 ON CONFLICT(id) DO UPDATE SET position=excluded.position,body=excluded.body
 WHERE (old.position,old.body) IS DISTINCT FROM (excluded.position,excluded.body);
 DELETE FROM sg_nodes n WHERE NOT EXISTS(SELECT FROM json_each(snapshot) x WHERE x.key=n.id AND (x.value->>'role') IS DISTINCT FROM 'agent');
 DELETE FROM sg_servers s WHERE NOT EXISTS(SELECT FROM json_each(snapshot) x WHERE x.key=s.id AND x.value->>'role'='agent');
END $$;
SELECT sg_replace(nodes) FROM sg_state WHERE id=1;
DO $$ BEGIN
 IF (SELECT count(*) FROM sg_servers)+(SELECT count(*) FROM sg_nodes) <> (SELECT count(*) FROM sg_state s CROSS JOIN LATERAL json_each(s.nodes) WHERE s.id=1) THEN RAISE EXCEPTION 'incomplete import'; END IF;
END $$;
DROP TABLE sg_state;
CREATE VIEW sg_state AS SELECT 1::smallint AS id,COALESCE(json_object_agg(id,body ORDER BY position),'{}'::json) AS nodes FROM (SELECT * FROM sg_servers UNION ALL SELECT * FROM sg_nodes) entities;
CREATE FUNCTION sg_compat_write() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN PERFORM sg_replace(NEW.nodes); RETURN NEW; END $$;
CREATE TRIGGER sg_write INSTEAD OF UPDATE ON sg_state FOR EACH ROW EXECUTE FUNCTION sg_compat_write();`

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(819041)"); err != nil {
		return err
	}
	var legacy bool
	if err = tx.QueryRowContext(ctx, `SELECT relkind='r' FROM pg_class WHERE oid='sg_state'::regclass`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err = tx.ExecContext(ctx, schemaV1); err != nil {
			return err
		}
	}
	return tx.Commit()
}
