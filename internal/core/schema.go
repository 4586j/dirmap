package core

import (
	"database/sql"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// OpenDB 打开（或创建）主索引库，WAL + busy_timeout。
func OpenDB(path string) (*sql.DB, error) {
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	return db, nil
}

// 外部内容 FTS5：内容存 entries，FTS 只存索引，触发器同步。trigram 支持中文子串。
const schemaSQL = `
CREATE TABLE IF NOT EXISTS entries (
    id        INTEGER PRIMARY KEY,
    path      TEXT UNIQUE NOT NULL,
    drive     TEXT NOT NULL,
    kind      TEXT NOT NULL,
    name      TEXT,
    purpose   TEXT,
    category  TEXT,
    tags      TEXT,
    tech      TEXT,
    markers   TEXT,
    mtime     INTEGER,
    source    TEXT,
    sensitive INTEGER NOT NULL DEFAULT 0,
    updated   INTEGER,
    skills    TEXT NOT NULL DEFAULT '[]',
    mcps      TEXT NOT NULL DEFAULT '[]'
);
`

const ftsSchemaSQL = `
CREATE VIRTUAL TABLE IF NOT EXISTS entries_fts USING fts5(
    path, name, purpose, tags, tech, skills, mcps,
    content='entries', content_rowid='id', tokenize='trigram'
);
CREATE TRIGGER IF NOT EXISTS entries_ai AFTER INSERT ON entries BEGIN
    INSERT INTO entries_fts(rowid,path,name,purpose,tags,tech,skills,mcps)
    VALUES(new.id,new.path,new.name,new.purpose,new.tags,new.tech,new.skills,new.mcps);
END;
CREATE TRIGGER IF NOT EXISTS entries_ad AFTER DELETE ON entries BEGIN
    INSERT INTO entries_fts(entries_fts,rowid,path,name,purpose,tags,tech,skills,mcps)
    VALUES('delete',old.id,old.path,old.name,old.purpose,old.tags,old.tech,old.skills,old.mcps);
END;
CREATE TRIGGER IF NOT EXISTS entries_au AFTER UPDATE ON entries BEGIN
    INSERT INTO entries_fts(entries_fts,rowid,path,name,purpose,tags,tech,skills,mcps)
    VALUES('delete',old.id,old.path,old.name,old.purpose,old.tags,old.tech,old.skills,old.mcps);
    INSERT INTO entries_fts(rowid,path,name,purpose,tags,tech,skills,mcps)
    VALUES(new.id,new.path,new.name,new.purpose,new.tags,new.tech,new.skills,new.mcps);
END;
`

func InitSchema(db *sql.DB) error {
	if _, err := db.Exec(schemaSQL); err != nil {
		return err
	}
	if err := migrateSchema(db); err != nil {
		return err
	}
	_, err := db.Exec(ftsSchemaSQL)
	return err
}

// migrateSchema 对已有旧版 dirmap.db 平滑补充 skills/mcps 列并升级 FTS5 索引与触发器。
func migrateSchema(db *sql.DB) error {
	cols, err := tableColumns(db, "entries")
	if err != nil {
		return err
	}
	if !cols["skills"] {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN skills TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}
	if !cols["mcps"] {
		if _, err := db.Exec(`ALTER TABLE entries ADD COLUMN mcps TEXT NOT NULL DEFAULT '[]'`); err != nil {
			return err
		}
	}

	var ftsSQL sql.NullString
	err = db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='entries_fts'`).Scan(&ftsSQL)
	if err == sql.ErrNoRows || !ftsSQL.Valid {
		return nil
	}
	if err != nil {
		return err
	}
	// 旧版 FTS 不含 skills/mcps 列，原地事务重建并 rebuild
	if !strings.Contains(ftsSQL.String, "skills") || !strings.Contains(ftsSQL.String, "mcps") {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		rebuildSteps := []string{
			`DROP TRIGGER IF EXISTS entries_ai`,
			`DROP TRIGGER IF EXISTS entries_ad`,
			`DROP TRIGGER IF EXISTS entries_au`,
			`DROP TABLE IF EXISTS entries_fts`,
			ftsSchemaSQL,
			`INSERT INTO entries_fts(entries_fts) VALUES('rebuild')`,
		}
		for _, stmt := range rebuildSteps {
			if _, err := tx.Exec(stmt); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	return nil
}

func tableColumns(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[strings.ToLower(name)] = true
	}
	return cols, rows.Err()
}

func CountEntries(db *sql.DB) (int, error) {
	var n int
	err := db.QueryRow("SELECT count(*) FROM entries").Scan(&n)
	return n, err
}