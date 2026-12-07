package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/google/uuid"
)

const maxConfigBytes = 20 << 20

type configArchive struct {
	Format   string    `json:"format"`
	Version  int       `json:"version"`
	Profiles []Profile `json:"profiles"`
}

// ExportProfiles writes directly to disk; no credential body crosses the GUI bridge.
// An empty selection exports all saved profiles, not unfinished editor changes.
func (s *Service) ExportProfiles(path string, ids []string) error {
	rows, err := s.db.db.Query("SELECT body FROM profiles ORDER BY name,id")
	if err != nil {
		return fmt.Errorf("读取配置失败")
	}
	defer rows.Close()
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	archive := configArchive{Format: "apkgo-desktop-config", Version: 1, Profiles: []Profile{}}
	for rows.Next() {
		var body string
		var p Profile
		if err = rows.Scan(&body); err != nil {
			return fmt.Errorf("读取配置失败")
		}
		if err = json.Unmarshal([]byte(body), &p); err != nil {
			return fmt.Errorf("读取配置失败")
		}
		if len(ids) != 0 && !wanted[p.ID] {
			continue
		}
		delete(wanted, p.ID)
		p.ID = "" // Import creates fresh IDs; history stays in its original database.
		p.Hooks = config.HookConfig{}
		archive.Profiles = append(archive.Profiles, p)
	}
	if rows.Err() != nil {
		return fmt.Errorf("读取配置失败")
	}
	rows.Close() // Release the single SQLite connection before writing the backup.
	if len(wanted) != 0 {
		return fmt.Errorf("待导出的配置不存在，请刷新列表")
	}
	if len(archive.Profiles) == 0 {
		return fmt.Errorf("没有可导出的配置")
	}
	data, err := json.MarshalIndent(archive, "", "  ")
	if err != nil {
		return fmt.Errorf("生成配置文件失败")
	}
	if len(data) > maxConfigBytes {
		return fmt.Errorf("配置超过 20 MB，请逐个导出")
	}
	// Replace only after the complete file has been written, avoiding a truncated backup.
	f, err := os.CreateTemp(filepath.Dir(path), ".apkgo-config-*.tmp")
	if err != nil {
		return fmt.Errorf("无法创建导出文件，请检查目录权限")
	}
	temp := f.Name()
	defer os.Remove(temp)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("写入配置文件失败")
	}
	if err = os.Rename(temp, path); err != nil {
		return fmt.Errorf("保存配置文件失败，请检查目标文件是否被占用")
	}
	return nil
}

// ImportProfiles validates the entire archive before inserting in one transaction.
// It never overwrites existing configurations, even if their names or IDs coincide.
func (s *Service) ImportProfiles(path string) (int, error) {
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return 0, fmt.Errorf("仅支持本软件导出的 JSON 配置文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("无法读取配置文件")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, fmt.Errorf("请选择普通 JSON 配置文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return 0, fmt.Errorf("读取配置文件失败")
	}
	if len(data) > maxConfigBytes {
		return 0, fmt.Errorf("配置文件不能超过 20 MB")
	}
	var archive configArchive
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	// Do not expose decoder errors: they may contain credential values from malformed input.
	if decoder.Decode(&archive) != nil {
		return 0, fmt.Errorf("配置文件格式不正确，请使用本软件导出的 JSON 文件")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return 0, fmt.Errorf("配置文件包含多余内容")
	}
	if archive.Format != "apkgo-desktop-config" || archive.Version != 1 {
		return 0, fmt.Errorf("配置文件格式或版本不支持")
	}
	if len(archive.Profiles) == 0 {
		return 0, fmt.Errorf("配置文件没有可导入的配置")
	}
	for i, p := range archive.Profiles {
		p, err = normalizeProfile(p)
		if err != nil {
			return 0, fmt.Errorf("第 %d 项配置校验失败：%w", i+1, err)
		}
		p.ID = uuid.NewString()
		archive.Profiles[i] = p
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != "" {
		return 0, fmt.Errorf("任务运行期间不能导入配置")
	}
	tx, err := s.db.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("无法开始导入配置")
	}
	defer tx.Rollback()
	for _, p := range archive.Profiles {
		body, err := json.Marshal(p)
		if err != nil {
			return 0, fmt.Errorf("生成配置记录失败")
		}
		if _, err = tx.Exec("INSERT INTO profiles VALUES(?,?,?)", p.ID, p.Name, string(body)); err != nil {
			return 0, fmt.Errorf("保存导入配置失败，未导入任何配置")
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("导入配置提交失败")
	}
	return len(archive.Profiles), nil
}
