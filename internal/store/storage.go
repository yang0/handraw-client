package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"modernc.org/sqlite"
)

// ProbeWrite exercises an actual write without altering an existing key.
func (d *DB) ProbeWrite() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if err = tx.QueryRow("INSERT INTO kv(key,value) VALUES(lower(hex(randomblob(16))), 'probe') RETURNING rowid").Scan(&id); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM kv WHERE rowid=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

// Snapshot uses SQLite's online backup API, including committed WAL pages.
func Snapshot(src, dst string) error {
	db, err := sql.Open("sqlite", sqliteFileDSN(src)+"&mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(c any) error {
		driver, ok := c.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return fmt.Errorf("数据库驱动不支持备份")
		}
		backup, err := driver.NewBackup(sqliteFileDSN(dst))
		if err != nil {
			return err
		}
		more, err := backup.Step(-1)
		end := backup.Finish()
		if err != nil {
			return err
		}
		if more {
			return fmt.Errorf("数据库备份未完成")
		}
		return end
	})
}

func RewriteRootJSON(data []byte, oldRoot, newRoot string) ([]byte, error) {
	var doc any
	if !json.Valid(data) {
		return nil, fmt.Errorf("无效的 JSON 配置")
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	next, changed := rewriteJSONPaths(doc, oldRoot, newRoot)
	if !changed {
		return data, nil
	}
	return json.MarshalIndent(next, "", "  ")
}

func (d *DB) PrepareMovedRoot(oldRoot, newRoot string) error {
	if _, err := d.RewritePathPrefix(oldRoot, newRoot); err != nil {
		return err
	}
	for _, column := range [][2]string{{"runs", "recipe"}, {"images", "meta"}, {"kv", "value"}} {
		table, col := column[0], column[1]
		rows, err := d.sql.Query("SELECT rowid,"+col+" FROM "+table+" WHERE instr(lower("+col+"),lower(?))>0", strings.Split(oldRoot, "\\")[0])
		if err != nil {
			return err
		}
		updates := map[int64]string{}
		for rows.Next() {
			var id int64
			var raw string
			if err = rows.Scan(&id, &raw); err != nil {
				rows.Close()
				return err
			}
			if !json.Valid([]byte(raw)) {
				continue
			}
			b, e := RewriteRootJSON([]byte(raw), oldRoot, newRoot)
			if e != nil {
				rows.Close()
				return e
			}
			if string(b) != raw {
				updates[id] = string(b)
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		for id, raw := range updates {
			if _, err = d.sql.Exec("UPDATE "+table+" SET "+col+"=? WHERE rowid=?", raw, id); err != nil {
				return err
			}
		}
	}
	var status string
	if err := d.sql.QueryRow("PRAGMA integrity_check").Scan(&status); err != nil {
		return err
	}
	if status != "ok" {
		return fmt.Errorf("目标数据库完整性校验失败")
	}
	return d.ProbeWrite()
}
