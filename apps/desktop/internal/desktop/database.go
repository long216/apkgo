package desktop

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type database struct{ db *sql.DB }

func openDatabase(dir string) (*database, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "desktop.db"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	d := &database{db: db}
	if err = d.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if err = os.Chmod(filepath.Join(dir, "desktop.db"), 0600); err != nil {
		db.Close()
		return nil, err
	}
	return d, nil
}
func (d *database) migrate() error {
	if _, err := d.db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	var v int
	if err := d.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > 4 {
		return fmt.Errorf("数据库版本较新，请使用新版软件")
	}
	if v < 2 {
		if err := d.migrateLegacy(); err != nil {
			return err
		}
	}
	if v == 4 {
		return nil
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Keep retry checks and any initial check referenced by a saved task.
	_, err = tx.Exec(`WITH referenced(id) AS (
 SELECT json_extract(body, '$.parent_id') FROM jobs
 UNION SELECT json_extract(body, '$.request.preflight_id') FROM jobs
 )
 DELETE FROM jobs
 WHERE json_extract(body, '$.kind') = 'publish'
 AND json_extract(body, '$.request.dry_run') = 1
 AND coalesce(json_extract(body, '$.parent_id'), '') = ''
 AND id NOT IN (SELECT id FROM referenced WHERE id IS NOT NULL);
 PRAGMA user_version=4;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (d *database) migrateLegacy() error {
	if _, err := d.db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	var version int
	if err := d.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 2 {
		return fmt.Errorf("数据库版本较新，请使用新版软件")
	}
	if version == 2 {
		return nil
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if version == 0 {
		_, err = tx.Exec(`
 CREATE TABLE profiles (id TEXT PRIMARY KEY, name TEXT NOT NULL, body TEXT NOT NULL);
 CREATE TABLE jobs (id TEXT PRIMARY KEY, created_at TEXT NOT NULL, body TEXT NOT NULL, fingerprint TEXT NOT NULL);
 CREATE TABLE settings (id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL);
 PRAGMA user_version=1;`)
		if err != nil {
			return err
		}
	}
	// Remove legacy profile package paths and bindings; keep account credentials.
	rows, err := tx.Query("SELECT body FROM profiles")
	if err != nil {
		return err
	}
	profiles := []Profile{}
	for rows.Next() {
		var body string
		var p Profile
		if err = rows.Scan(&body); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal([]byte(body), &p); err != nil {
			rows.Close()
			return err
		}
		profiles = append(profiles, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, p := range profiles {
		for i := range p.Channels {
			delete(p.Channels[i].Credentials, "package_name")
		}
		body, e := json.Marshal(p)
		if e != nil {
			return e
		}
		if _, err = tx.Exec("UPDATE profiles SET body=? WHERE id=?", string(body), p.ID); err != nil {
			return err
		}
	}
	// Preserve history and reconstruct its task bindings from recorded attempts.
	_, err = tx.Exec(`UPDATE jobs SET body=json_set(body, '$.request.bindings',
 json((SELECT json_group_object(json_extract(value,'$.store'), json_extract(value,'$.region'))
 FROM json_each(jobs.body, '$.attempts'))))
 WHERE json_extract(body,'$.request.bindings') IS NULL;
 PRAGMA user_version=2;`)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (d *database) saveProfile(p Profile) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = d.db.Exec("INSERT INTO profiles VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,body=excluded.body", p.ID, p.Name, string(b))
	return err
}
func (d *database) profile(id string) (Profile, error) {
	var p Profile
	var b string
	err := d.db.QueryRow("SELECT body FROM profiles WHERE id=?", id).Scan(&b)
	if err != nil {
		return p, fmt.Errorf("配置不存在: %w", err)
	}
	err = json.Unmarshal([]byte(b), &p)
	return p, err
}
func (d *database) profiles() ([]ProfileSummary, error) {
	rows, err := d.db.Query("SELECT body FROM profiles ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ProfileSummary{}
	for rows.Next() {
		var b string
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		var p Profile
		if err = json.Unmarshal([]byte(b), &p); err != nil {
			return nil, err
		}
		summary := ProfileSummary{ID: p.ID, Name: p.Name, Channels: len(p.Channels), Accounts: []AccountSummary{}}
		for _, channel := range p.Channels {
			summary.Accounts = append(summary.Accounts, AccountSummary{Store: channel.Store, Account: channel.Account})
		}
		result = append(result, summary)
	}
	return result, rows.Err()
}
func (d *database) saveJob(j Job) error {
	return writeJob(d.db.Exec, j)
}

func (d *database) saveInitialPublication(check, publication Job) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = writeJob(tx.Exec, check); err != nil {
		return err
	}
	if err = writeJob(tx.Exec, publication); err != nil {
		return err
	}
	return tx.Commit()
}

func writeJob(exec func(string, ...any) (sql.Result, error), j Job) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	fingerprint := j.Fingerprint
	if len(j.AccountFingerprints) > 0 {
		encoded, e := json.Marshal(struct {
			Full     string            `json:"full"`
			Accounts map[string]string `json:"accounts"`
		}{j.Fingerprint, j.AccountFingerprints})
		if e != nil {
			return e
		}
		fingerprint = string(encoded)
	}
	_, err = exec("INSERT INTO jobs VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body,fingerprint=excluded.fingerprint", j.ID, j.CreatedAt, string(b), fingerprint)
	return err
}
func (d *database) jobs() ([]Job, error) {
	rows, err := d.db.Query("SELECT body,fingerprint FROM jobs ORDER BY created_at DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Job{}
	for rows.Next() {
		var b, fp string
		if err = rows.Scan(&b, &fp); err != nil {
			return nil, err
		}
		var j Job
		if err = json.Unmarshal([]byte(b), &j); err != nil {
			return nil, err
		}
		j.Fingerprint = fp
		if len(fp) > 0 && fp[0] == '{' {
			var saved struct {
				Full     string            `json:"full"`
				Accounts map[string]string `json:"accounts"`
			}
			if err = json.Unmarshal([]byte(fp), &saved); err != nil {
				return nil, fmt.Errorf("任务校验记录无效")
			}
			j.Fingerprint, j.AccountFingerprints = saved.Full, saved.Accounts
		}
		result = append(result, j)
	}
	return result, rows.Err()
}
func (d *database) settings() (Settings, error) {
	s := Settings{TimeoutSeconds: 600, CloseToTray: true}
	var b string
	err := d.db.QueryRow("SELECT body FROM settings WHERE id=1").Scan(&b)
	if err == sql.ErrNoRows {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal([]byte(b), &s)
	return s, err
}
