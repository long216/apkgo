package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "apkgo-desktop/internal/stores"
	"github.com/KevinGong2013/apkgo/v4/pkg/apk"
	"github.com/KevinGong2013/apkgo/v4/pkg/apkgo"
	"github.com/KevinGong2013/apkgo/v4/pkg/config"
	"github.com/KevinGong2013/apkgo/v4/pkg/listing"
	"github.com/KevinGong2013/apkgo/v4/pkg/store"
	"github.com/KevinGong2013/apkgo/v4/pkg/uploader"
	"github.com/google/uuid"
)

type Engine interface {
	Run(context.Context, apkgo.Job) (*apkgo.Result, error)
	Diagnose(context.Context, apkgo.DiagnoseJob) (*apkgo.DiagnoseResult, error)
}
type coreEngine struct{}

func (coreEngine) Run(ctx context.Context, j apkgo.Job) (*apkgo.Result, error) {
	return publishProcess(ctx, j)
}
func (coreEngine) Diagnose(ctx context.Context, j apkgo.DiagnoseJob) (*apkgo.DiagnoseResult, error) {
	result, err := runReadProcess(ctx, readRequest{Diagnose: &j})
	return result.Diagnose, err
}

type Service struct {
	mu            sync.Mutex
	db            *database
	dir           string
	jobs          map[string]*Job
	active        string
	cancel        context.CancelFunc
	done          chan struct{}
	emit          func(string, any)
	events        chan desktopEvent
	stopEvents    chan struct{}
	engine        Engine
	auditInterval time.Duration
	auditStop     context.CancelFunc
	auditWake     chan struct{}
	auditWG       sync.WaitGroup
	auditRevision map[string]uint64
	auditActive   string
	auditCancel   context.CancelFunc
	closing       bool
	pendingWrites map[string]bool
	feishuClient  *http.Client
}
type desktopEvent struct {
	name    string
	payload any
}

func NewService(dir string, emit func(string, any)) (*Service, error) {
	db, err := openDatabase(dir)
	if err != nil {
		return nil, err
	}
	s := &Service{db: db, dir: dir, jobs: map[string]*Job{}, engine: coreEngine{}, emit: emit, events: make(chan desktopEvent, 256), stopEvents: make(chan struct{})}
	// Only remove files inside the validated task-specific temporary directory.
	temp := filepath.Join(dir, "credentials-temp")
	if err = os.RemoveAll(temp); err != nil {
		db.db.Close()
		return nil, err
	}
	if err = os.MkdirAll(temp, 0700); err != nil {
		db.db.Close()
		return nil, err
	}
	jobs, err := db.jobs()
	if err != nil {
		db.db.Close()
		return nil, err
	}
	for i := range jobs {
		j := jobs[i]
		changed := false
		for k := range j.Attempts {
			if j.Attempts[k].Review != nil {
				j.Attempts[k].Review.Checking = false
			}
			if normalizeLegacyReview(&j.Attempts[k]) {
				changed = true
			}
		}
		if j.Kind == "audit" {
			syncAuditJob(&j)
			changed = true
		}
		if j.State == "running" && j.Kind != "audit" {
			j.State = "interrupted"
			j.Cancelling = false
			j.FinishedAt = now()
			for k := range j.Attempts {
				if j.Attempts[k].State == "running" || j.Attempts[k].State == "queued" {
					j.Attempts[k].State = "interrupted"
				}
			}
			changed = true
		}
		if changed {
			if err = db.saveJob(j); err != nil {
				db.db.Close()
				return nil, err
			}
		}
		s.jobs[j.ID] = &j
	}
	go func() {
		for {
			select {
			case ev := <-s.events:
				if s.emit != nil {
					s.emit(ev.name, ev.payload)
				}
			case <-s.stopEvents:
				return
			}
		}
	}()
	return s, nil
}
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
func (s *Service) Close() error {
	s.mu.Lock()
	s.closing = true
	if s.auditStop != nil {
		s.auditStop()
	}
	if s.cancel != nil {
		s.cancel()
	}
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
	s.auditWG.Wait()
	_ = s.FlushPendingWrites()
	close(s.stopEvents)
	return s.db.db.Close()
}
func (s *Service) Active() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.active != "" }
func (s *Service) Wait() {
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}
func (s *Service) CancelActive() {
	s.mu.Lock()
	id := s.active
	s.mu.Unlock()
	if id != "" {
		_ = s.Cancel(id)
	}
}

var labels = map[string]string{"huawei": "华为", "harmony": "HarmonyOS", "honor": "荣耀", "xiaomi": "小米", "oppo": "OPPO", "vivo": "vivo", "meizu": "魅族", "tencent": "应用宝", "samsung": "三星", "googleplay": "Google Play", "pgyer": "蒲公英", "fir": "fir", "script": "自定义脚本"}
var fieldLabels = map[string]string{"client_id": "客户端 ID", "client_secret": "客户端密钥", "private_key": "私钥正文", "service_account": "Service Account JSON 正文", "service_account_file": "Service Account JSON 正文（文件导入）", "json_key_file": "Service Account JSON 正文", "package_name": "应用包名", "app_id": "商店应用 ID", "app_id_map": "包名与应用 ID 对照 JSON", "email": "开发者邮箱", "access_key": "Access Key", "access_secret": "Access Secret", "user_id": "开发者用户 ID", "track": "发布轨道", "cert": "证书正文", "cert_file": "证书正文（文件导入）", "content_id": "三星 Content ID", "service_account_id": "Service Account ID"}

func (s *Service) Schemas() []Schema {
	result := []Schema{}
	for _, sc := range store.Schemas() {
		if strings.HasPrefix(sc.Name, adapterPrefix) {
			continue
		}
		ui := Schema{Name: sc.Name, ConsoleURL: sc.ConsoleURL, AcceptsAAB: sc.AcceptsAAB, Platform: sc.Platform, Label: labels[sc.Name], UIFields: []Field{}}
		ui.Scheduled, ui.Listing = sc.SupportsScheduledRelease, sc.Listing
		// 核心尚未提供只读能力枚举；这里与现有注册表保持一致，不调用认证接口探测。
		ui.CanAudit = slices.Contains([]string{"huawei", "harmony", "honor", "xiaomi", "oppo", "vivo", "meizu", "tencent", "samsung", "googleplay"}, sc.Name)
		ui.CanReadListing = slices.Contains([]string{"huawei", "honor", "oppo", "vivo", "tencent"}, sc.Name)
		if ui.Label == "" {
			ui.Label = sc.Name
		}
		for _, f := range sc.Fields {
			if f.Key == "url_push_min_mb" {
				continue
			}
			if f.Key == "package_name" {
				continue // Package names belong to the publish request, not accounts.
			}
			if strings.HasPrefix(f.Key, "sandbox_") {
				continue
			}
			typ := "text"
			if strings.Contains(f.Key, "secret") || strings.Contains(f.Key, "token") {
				typ = "secret"
			}
			if strings.Contains(f.Key, "private_key") || strings.Contains(f.Key, "service_account") || strings.HasSuffix(f.Key, "_file") || f.Key == "app_id_map" || f.Key == "cert" {
				typ = "multiline"
			}
			label := fieldLabels[f.Key]
			if label == "" {
				label = f.Key
			}
			ui.UIFields = append(ui.UIFields, Field{f.Key, f.Required, f.Desc, typ, label})
		}
		ui.UIFields = append(ui.UIFields, Field{Key: "timeout", Label: "单商店超时", Description: "例如 5m 或 90s；留空沿用任务超时", Type: "text"}, Field{Key: "before", Label: "商店发布前脚本", Description: "仅正式发布执行，JSON 从标准输入传入", Type: "multiline"}, Field{Key: "after", Label: "商店发布后脚本", Description: "仅正式发布执行；脚本会操作当前电脑，请仅填写可信命令", Type: "multiline"})
		result = append(result, ui)
	}
	return result
}
func (s *Service) ListProfiles() ([]ProfileSummary, error) { return s.db.profiles() }
func (s *Service) EditProfile(id string) (Profile, error) {
	p, err := s.db.profile(id)
	p.Hooks = config.HookConfig{}
	return p, err
}
func (s *Service) PublishProfile(id string) (Profile, error) {
	p, err := s.db.profile(id)
	if err != nil {
		return p, err
	}
	for i := range p.Channels {
		p.Channels[i].Credentials = nil
	}
	p.Hooks = config.HookConfig{}
	return p, nil
}
func (s *Service) SaveProfile(p Profile) (string, error) {
	p, err := normalizeProfile(p)
	if err != nil {
		return "", err
	}
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	return p.ID, s.db.saveProfile(p)
}
func normalizeProfile(p Profile) (Profile, error) {
	p.Hooks = config.HookConfig{}
	if strings.TrimSpace(p.Name) == "" {
		return Profile{}, fmt.Errorf("请填写配置名称")
	}
	p.Channels = slices.Clone(p.Channels)
	if p.Channels == nil {
		p.Channels = []Channel{}
	}
	for i := range p.Channels {
		p.Channels[i].Credentials = maps.Clone(p.Channels[i].Credentials)
		if p.Channels[i].Credentials == nil {
			p.Channels[i].Credentials = map[string]string{}
		}
		delete(p.Channels[i].Credentials, "package_name")
	}
	seen := map[string]bool{}
	schemas := map[string]bool{}
	for _, sc := range store.Schemas() {
		if !strings.HasPrefix(sc.Name, adapterPrefix) {
			schemas[sc.Name] = true
		}
	}
	for _, c := range p.Channels {
		if !schemas[baseStore(c.Store)] || !validAccountKey(c.Store) {
			return Profile{}, fmt.Errorf("配置包含未知商店")
		}
		if seen[c.Store] {
			return Profile{}, fmt.Errorf("商店账号标识不能重复")
		}
		seen[c.Store] = true
		if raw := c.Credentials["timeout"]; raw != "" {
			d, e := time.ParseDuration(raw)
			if e != nil || d <= 0 {
				return Profile{}, fmt.Errorf("单商店超时应为正时长，例如 5m")
			}
		}
	}
	return p, nil
}
func (s *Service) DeleteProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != "" {
		return fmt.Errorf("任务运行期间不能删除配置")
	}
	_, err := s.db.db.Exec("DELETE FROM profiles WHERE id=?", id)
	return err
}
func (s *Service) Settings() (Settings, error) { return s.db.settings() }
func (s *Service) SaveSettings(v Settings) error {
	if v.TimeoutSeconds < 1 || v.TimeoutSeconds > 86400 {
		return fmt.Errorf("超时应为 1 到 86400 秒")
	}
	v.FeishuWebhookURL = strings.TrimSpace(v.FeishuWebhookURL)
	if err := validateFeishuWebhook(v.FeishuWebhookURL); err != nil {
		return err
	}
	b, _ := json.Marshal(v)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(b)); err != nil {
		return err
	}
	cleared := map[string]Job{}
	if v.FeishuWebhookURL == "" {
		for id, j := range s.jobs {
			updated := cloneJob(*j)
			changed := false
			for k := range updated.Attempts {
				r := updated.Attempts[k].Review
				if r != nil && (r.Notification != nil || r.NotificationError != "") {
					r.Notification, r.NotificationError = nil, ""
					changed = true
				}
			}
			if changed {
				body, e := json.Marshal(updated)
				if e != nil {
					return e
				}
				// Updating only body preserves confirmation fingerprints exactly.
				if _, err = tx.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), id); err != nil {
					return err
				}
				cleared[id] = updated
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for id, j := range cleared {
		*s.jobs[id] = j
		s.notify("job.changed", id)
	}
	return nil
}
func (s *Service) ParsePackage(path string) (PackageInfo, error) {
	if err := localFile(path); err != nil {
		return PackageInfo{}, err
	}
	file, err := os.Stat(path)
	if err != nil {
		return PackageInfo{}, fmt.Errorf("安装包不可读取，请重新选择")
	}
	if apk.IsAAB(path) {
		return parseAAB(path, file.Size())
	}
	var info *apk.Info
	kind := "apk"
	if apk.IsHarmony(path) {
		kind = "harmony"
		info, err = apk.ParseHarmony(path)
	} else if strings.EqualFold(filepath.Ext(path), ".apk") {
		info, err = apk.Parse(path)
	} else {
		return PackageInfo{}, fmt.Errorf("请选择 APK、AAB、APP 或 HAP")
	}
	if err != nil {
		return PackageInfo{}, err
	}
	abis := []string{}
	if kind == "apk" {
		abis, err = apk.ABIs(path)
	}
	return PackageInfo{Kind: kind, Info: info, ABIs: abis, SizeBytes: file.Size()}, err
}
func localFile(path string) error {
	if path == "" || strings.Contains(path, "://") {
		return fmt.Errorf("请选择本地安装包")
	}
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("安装包不可读取: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("安装包不是文件")
	}
	return nil
}

func (s *Service) ListJobs() []Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := []Job{}
	for _, j := range s.jobs {
		result = append(result, cloneJob(*j))
	}
	slices.SortFunc(result, func(a, b Job) int { return strings.Compare(b.CreatedAt, a.CreatedAt) })
	return result
}
func cloneJob(j Job) Job {
	b, _ := json.Marshal(j)
	var out Job
	_ = json.Unmarshal(b, &out)
	out.Fingerprint = j.Fingerprint
	out.AccountFingerprints = maps.Clone(j.AccountFingerprints)
	return out
}
func (s *Service) GetJob(id string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return Job{}, fmt.Errorf("任务不存在")
	}
	return cloneJob(*j), nil
}
func selectedChannels(p Profile, req PublishRequest) ([]Channel, error) {
	if len(req.Stores) == 0 {
		return nil, fmt.Errorf("请至少选择一个商店")
	}
	seen := map[string]bool{}
	channels := []Channel{}
	for _, name := range req.Stores {
		if seen[name] {
			return nil, fmt.Errorf("重复选择商店")
		}
		seen[name] = true
		found := false
		for _, c := range p.Channels {
			if c.Store == name {
				c.Region = req.Bindings[name]
				if c.Region != "domestic" && c.Region != "overseas" {
					return nil, fmt.Errorf("请为商店 %s 选择本次发布的安装包", name)
				}
				channels = append(channels, c)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("商店 %s 未配置", name)
		}
	}
	return channels, nil
}
func (s *Service) fingerprint(p Profile, r PublishRequest) (string, map[string]error, error) {
	return s.fingerprintContext(context.Background(), p, r)
}
func (s *Service) fingerprintContext(ctx context.Context, p Profile, r PublishRequest) (string, map[string]error, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	channels, err := selectedChannels(p, r)
	if err != nil {
		return "", nil, err
	}
	h := sha256.New()
	clean := r
	clean.Stores = slices.Clone(r.Stores)
	clean.PreflightID = ""
	clean.DryRun = false
	slices.Sort(clean.Stores)
	b, _ := json.Marshal(struct {
		Request  PublishRequest
		Channels []Channel
		Hooks    config.HookConfig
	}{clean, channels, config.HookConfig{}})
	h.Write(b)
	regions := map[string]bool{}
	for _, c := range channels {
		regions[c.Region] = true
	}
	fileErrors := map[string]error{}
	for _, region := range []string{"domestic", "overseas"} {
		if !regions[region] {
			continue
		}
		pkg := r.Packages[region]
		for _, path := range []string{pkg.Path, pkg.Path64} {
			if path == "" {
				continue
			}
			if err = localFile(path); err != nil {
				fileErrors[region] = err
				break
			}
			f, e := os.Open(path)
			if e != nil {
				fileErrors[region] = e
				break
			}
			_, e = copyWithContext(ctx, h, f)
			f.Close()
			if ctx.Err() != nil {
				return "", nil, ctx.Err()
			}
			if e != nil {
				fileErrors[region] = e
				break
			}
		}
	}
	for _, path := range listingPaths(r) {
		if err := localFile(path); err != nil {
			return "", nil, fmt.Errorf("商店资料图片不可读取，请重新选择")
		}
		f, e := os.Open(path)
		if e != nil {
			return "", nil, fmt.Errorf("商店资料图片不可读取")
		}
		_, e = copyWithContext(ctx, h, f)
		f.Close()
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		if e != nil {
			return "", nil, fmt.Errorf("读取商店资料图片失败")
		}
	}
	return hex.EncodeToString(h.Sum(nil)), fileErrors, nil
}

func copyWithContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buffer := make([]byte, 128<<10)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := src.Read(buffer)
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		if n > 0 {
			written, e := dst.Write(buffer[:n])
			total += int64(written)
			if e != nil {
				return total, e
			}
			if written != n {
				return total, io.ErrShortWrite
			}
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

func accountRequest(r PublishRequest, name string) PublishRequest {
	region := r.Bindings[name]
	r.Stores = []string{name}
	r.Bindings = map[string]string{name: region}
	r.Packages = map[string]PackageInput{region: r.Packages[region]}
	return r
}
func (s *Service) Start(req PublishRequest) (string, error) { return s.start(req, "", "publish") }
func (s *Service) Diagnose(profileID, storeName string) (string, error) {
	return s.start(PublishRequest{ProfileID: profileID, Bindings: map[string]string{storeName: "domestic"}, Stores: []string{storeName}, TimeoutSeconds: 120}, "", "diagnose")
}
func (s *Service) DiagnosePackage(profileID, storeName, packageName string) (string, error) {
	return s.start(PublishRequest{ProfileID: profileID, Packages: map[string]PackageInput{"domestic": {PackageName: packageName}}, Bindings: map[string]string{storeName: "domestic"}, Stores: []string{storeName}, TimeoutSeconds: 120}, "", "diagnose")
}
func (s *Service) start(req PublishRequest, parent, kind string) (string, error) {
	// 桌面端暂不提供商店资料同步；旧任务重试也不得重新提交历史资料。
	if kind == "publish" {
		req.Listing = nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != "" {
		return "", fmt.Errorf("已有任务正在执行，请等待或取消")
	}
	if s.closing {
		return "", fmt.Errorf("软件正在退出")
	}
	if err := s.flushPendingLocked(); err != nil {
		return "", err
	}
	if parent != "" && kind == "publish" {
		original := s.jobs[parent]
		if original == nil {
			return "", fmt.Errorf("原发布任务不存在")
		}
		root := historyRoot(original, s.jobs)
		h := historySummary(root, historyGroups(s.jobs)[root])
		allowed := map[string]bool{}
		for _, a := range h.Accounts {
			allowed[a.Attempt.Store] = a.Attempt.State == "failed" || a.Attempt.State == "cancelled" || a.Attempt.State == "interrupted"
		}
		for _, name := range req.Stores {
			if !allowed[name] {
				return "", fmt.Errorf("该账号最新提交已成功，不能从旧记录重试")
			}
		}
	}
	p, err := s.db.profile(req.ProfileID)
	if err != nil {
		return "", err
	}
	channels, err := selectedChannels(p, req)
	if err != nil {
		return "", err
	}
	if req.TimeoutSeconds == 0 {
		settings, e := s.db.settings()
		if e != nil {
			return "", e
		}
		req.TimeoutSeconds = settings.TimeoutSeconds
	}
	if req.TimeoutSeconds < 1 || req.TimeoutSeconds > 86400 {
		return "", fmt.Errorf("超时应为 1 到 86400 秒")
	}
	// Snapshot request maps; callers cannot change a running job after starting it.
	req.Packages = maps.Clone(req.Packages)
	if req.Packages == nil {
		req.Packages = map[string]PackageInput{}
	}
	req.Bindings = maps.Clone(req.Bindings)
	req.Stores = slices.Clone(req.Stores)
	if kind == "publish" && req.Listing != nil {
		if unknown := req.Listing.UnknownStores(groupNames(p.Channels)); len(unknown) > 0 {
			return "", fmt.Errorf("商店资料包含未知或未配置的账号标识，请检查编辑范围")
		}
	}
	if err := validateRelease(req); err != nil {
		return "", err
	}
	if req.Listing != nil {
		data, _ := json.Marshal(req.Listing)
		var copy listing.File
		_ = json.Unmarshal(data, &copy)
		req.Listing = &copy
	}
	if kind == "publish" && strings.TrimSpace(req.Notes) == "" {
		return "", fmt.Errorf("请填写更新说明")
	}
	j := Job{ID: uuid.NewString(), ParentID: parent, ProfileName: p.Name, Kind: kind, State: "running", CreatedAt: now(), Request: req, Attempts: []Attempt{}}
	for _, c := range channels {
		j.Attempts = append(j.Attempts, Attempt{Store: c.Store, Region: c.Region, Account: c.Account, State: "queued"})
	}
	if kind == "publish" && !req.DryRun {
		pre := s.jobs[req.PreflightID]
		if pre == nil || pre.State != "succeeded" || !pre.Request.DryRun || pre.Kind != "publish" {
			return "", fmt.Errorf("请先完成预检查")
		}
		// A persisted live job consumes only its selected accounts, even on failure.
		for _, previous := range s.jobs {
			if previous.Kind == "publish" && !previous.Request.DryRun && previous.Request.PreflightID == req.PreflightID {
				for _, name := range req.Stores {
					if slices.Contains(previous.Request.Stores, name) {
						return "", fmt.Errorf("此账号预检查已用于正式提交，请重新预检查")
					}
				}
			}
		}
		group := historyGroups(s.jobs)[historyRoot(pre, s.jobs)]
		for _, name := range req.Stores {
			if !slices.Contains(pre.Request.Stores, name) || accountPreflight(group, name) != pre.ID {
				return "", fmt.Errorf("此账号预检查已被更新的尝试替代，请使用最新预检查")
			}
		}
		j.ParentID = pre.ParentID
	}
	if err = s.db.saveJob(j); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(req.TimeoutSeconds)*time.Second)
	s.jobs[j.ID] = &j
	s.active = j.ID
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	go s.execute(ctx, cancel, done, j.ID, p, channels)
	return j.ID, nil
}
func (s *Service) Cancel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active != id {
		return fmt.Errorf("任务未运行")
	}
	if s.jobs[id].State != "running" {
		// Submission is already final; only cancel an outstanding notification.
		s.cancel()
		return nil
	}
	s.jobs[id].Cancelling = true
	err := s.persistJobLocked(s.jobs[id])
	s.cancel()
	return err
}
func (s *Service) Retry(id string, names []string) (string, error) {
	j, err := s.GetJob(id)
	if err != nil {
		return "", err
	}
	if j.State == "running" || j.Kind != "publish" || j.Request.DryRun {
		return "", fmt.Errorf("此任务不能重试")
	}
	if len(names) == 0 {
		return "", fmt.Errorf("请选择失败商店")
	}
	for _, name := range names {
		allowed := false
		for _, a := range j.Attempts {
			if a.Store == name && (a.State == "failed" || a.State == "interrupted" || a.State == "cancelled") {
				allowed = true
			}
		}
		if !allowed {
			return "", fmt.Errorf("只能重试失败或中断的商店")
		}
	}
	req := j.Request
	req.Stores = names
	req.DryRun = true
	req.PreflightID = ""
	return s.start(req, id, "publish")
}

// Retry creates a preflight task; the UI confirms its successful result before submission.
func redact(text string, channels []Channel) string {
	values := []string{}
	for _, c := range channels {
		for key, v := range c.Credentials {
			if !sensitiveCredential(key) {
				continue
			}
			if v != "" {
				values = append(values, v)
				for _, line := range strings.Split(v, "\n") {
					if len(line) > 12 {
						values = append(values, line)
					}
				}
				var obj any
				if json.Unmarshal([]byte(v), &obj) == nil {
					collectStrings(obj, &values)
				}
			}
		}
	}
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	for _, v := range values {
		if v != "" {
			text = strings.ReplaceAll(text, v, "[已隐藏]")
		}
	}
	return text
}

// Account identifiers and release settings must not corrupt diagnostic text.
// Unknown fields remain sensitive by default.
func sensitiveCredential(key string) bool {
	switch key {
	case "app_id", "app_id_map", "package_name", "track", "lang", "chinese_mainland_flag", "url_push_min_mb", "content_id", "service_account_id", "client_id", "user_id", "email", "command", "cert", "cert_file", "timeout":
		return false
	default:
		return true
	}
}
func collectStrings(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		if len(x) > 3 {
			*out = append(*out, x)
		}
	case map[string]any:
		for _, child := range x {
			collectStrings(child, out)
		}
	case []any:
		for _, child := range x {
			collectStrings(child, out)
		}
	}
}
func (s *Service) mutate(id string, fn func(*Job)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	fn(j)
	return s.persistJobLocked(j)
}
func (s *Service) notify(name string, v any) {
	select {
	case s.events <- desktopEvent{name, v}:
	default:
	}
}
func (s *Service) execute(ctx context.Context, cancel context.CancelFunc, done chan struct{}, id string, p Profile, channels []Channel) {
	defer func() {
		cancel()
		s.mu.Lock()
		s.active = ""
		s.cancel = nil
		s.done = nil
		s.mu.Unlock()
		close(done)
		s.notify("job.changed", id)
	}()
	defer s.notifyPublication(ctx, id)
	defer func() {
		if recover() != nil {
			s.mu.Lock()
			j := s.jobs[id]
			j.Error = "任务发生内部错误，请检查配置后重试"
			for k := range j.Attempts {
				if j.Attempts[k].State != "succeeded" {
					j.Attempts[k].State = "failed"
					j.Attempts[k].Error = j.Error
				}
			}
			s.mu.Unlock()
			s.finish(id, ctx)
		}
	}()
	j, _ := s.GetJob(id)
	failAll := func(msg string) {
		_ = s.mutate(id, func(j *Job) {
			j.Error = redact(msg, channels)
			for k := range j.Attempts {
				if j.Attempts[k].State == "queued" || j.Attempts[k].State == "running" {
					j.Attempts[k].State = "failed"
					j.Attempts[k].Error = j.Error
				}
			}
		})
	}
	fileErrors := map[string]error{}
	if j.Kind == "publish" {
		pre := Job{}
		if !j.Request.DryRun {
			pre, _ = s.GetJob(j.Request.PreflightID)
		}
		var fp string
		var accountFP map[string]string
		var errorsByRegion map[string]error
		var err error
		if !j.Request.DryRun && len(pre.AccountFingerprints) == 0 {
			// Legacy confirmations lack scoped hashes. Keep their original full
			// validation; never trust a newly computed hash as an old preflight.
			validation := j.Request
			validation.Stores = pre.Request.Stores
			fp, errorsByRegion, err = s.fingerprintContext(ctx, p, validation)
		} else {
			accountFP, errorsByRegion, err = scopedFingerprints(ctx, p, j.Request)
		}
		if err != nil {
			if ctx.Err() == nil {
				failAll(err.Error())
			}
			s.finish(id, ctx)
			return
		}
		if !j.Request.DryRun {
			// Never submit changed or unreadable files against an old confirmation.
			for _, region := range []string{"domestic", "overseas"} {
				if err := errorsByRegion[region]; err != nil {
					failAll(err.Error())
					s.finish(id, ctx)
					return
				}
			}
			matched := pre.Fingerprint == fp
			if len(pre.AccountFingerprints) > 0 {
				matched = true
				for _, name := range j.Request.Stores {
					if accountFP[name] == "" || pre.AccountFingerprints[name] != accountFP[name] {
						matched = false
					}
				}
			}
			if !matched {
				failAll("安装包、凭证或发布参数已改变，请重新预检查")
				s.finish(id, ctx)
				return
			}
		}
		fileErrors = errorsByRegion
		// Partial file reads are not a valid confirmation fingerprint.
		if len(fileErrors) == 0 {
			if err := s.mutate(id, func(j *Job) { j.Fingerprint, j.AccountFingerprints = fp, accountFP }); err != nil {
				s.finish(id, ctx)
				return
			}
		}
	}
	for _, region := range []string{"domestic", "overseas"} {
		if ctx.Err() != nil {
			break
		}
		group := []Channel{}
		for _, c := range channels {
			if c.Region == region {
				group = append(group, c)
			}
		}
		if len(group) == 0 {
			continue
		}
		if err := fileErrors[region]; err != nil {
			s.groupError(id, region, redact(err.Error(), channels))
			continue
		}
		pkg := j.Request.Packages[region]
		cfg, cleanup, err := s.materialize(id, region, pkg, group)
		defer cleanup()
		if err == nil && j.Kind == "publish" {
			err = s.validatePackage(pkg, group)
		}
		if err != nil {
			cleanup()
			s.groupError(id, region, redact(err.Error(), channels))
			continue
		}
		var version *apk.Info
		if j.Kind == "publish" {
			parsed, e := s.ParsePackage(pkg.Path)
			if e == nil {
				version = parsed.Info
			}
		}
		_ = s.mutate(id, func(j *Job) {
			for k := range j.Attempts {
				a := &j.Attempts[k]
				if a.Region != region {
					continue
				}
				a.State = "running"
				if version != nil {
					a.VersionName = version.VersionName
					a.VersionCode = version.VersionCode
				}
				if j.Kind == "publish" && !j.Request.DryRun && baseStore(a.Store) == "googleplay" {
					a.Track = cfg.Stores[a.Store]["track"]
				}
			}
		})
		s.notify("job.changed", id)
		if ctx.Err() != nil {
			break
		}
		if j.Kind == "listing" {
			engine, ok := s.engine.(listingEngine)
			if !ok {
				s.groupError(id, region, "当前引擎不支持资料读取")
			} else {
				report, e := engine.FetchListing(ctx, apkgo.ListingJob{Config: cfg, Stores: groupNames(group), Package: pkg.PackageName, OutDir: safeListingDirectory(s.dir, id)})
				if e != nil || report == nil {
					s.groupError(id, region, "读取商店资料失败，请检查凭证、包名及网络")
				} else {
					var loaded *listing.File
					if report.File != "" {
						loaded, e = listing.Load(report.File)
					}
					if e != nil {
						s.groupError(id, region, "读取下载的资料文件失败")
					} else {
						result := &apkgoListingReport{File: report.File, Stores: []ListingReadResult{}}
						for _, row := range report.Stores {
							fields := listing.Fields{}
							if loaded != nil {
								if l := loaded.Resolve(row.Store); l != nil {
									fields = listing.Fields{Brief: l.Brief, Description: l.Description, Icon: l.Icon, Screenshots: l.Screenshots}
								}
							}
							if report.File == "" {
								fields.Brief, fields.Description = row.Brief, row.Description
							}
							result.Stores = append(result.Stores, ListingReadResult{Store: row.Store, Supported: row.Supported, Error: redact(row.Error, channels), Notes: row.Notes, Fields: fields})
							s.recordStoreResult(id, &store.UploadResult{Store: row.Store, Success: row.Error == "", Error: row.Error}, channels)
						}
						_ = s.mutate(id, func(j *Job) { j.ListingResult = result })
					}
				}
			}
		} else if j.Kind == "diagnose" {
			report, e := s.engine.Diagnose(ctx, apkgo.DiagnoseJob{Config: cfg, Stores: j.Request.Stores, Package: pkg.PackageName})
			if e != nil {
				s.groupError(id, region, redact(e.Error(), channels))
			} else if report == nil {
				s.groupError(id, region, "诊断未返回结果")
			} else {
				_ = s.mutate(id, func(j *Job) {
					for _, r := range report.Stores {
						for k := range j.Attempts {
							a := &j.Attempts[k]
							if a.Store != r.Store {
								continue
							}
							a.State = "succeeded"
							lines := []string{}
							if !r.Supported {
								lines = append(lines, "此商店尚不支持诊断")
							}
							for _, probe := range r.Probes {
								b, _ := json.Marshal(probe)
								lines = append(lines, string(b))
								if probe.Status == "fail" {
									a.State = "failed"
								}
							}
							a.Error = redact(strings.Join(lines, "\n"), channels)
						}
					}
				})
			}
		} else {
			progress := &guiProgress{service: s, id: id, region: region, channels: channels, reporters: map[string]*guiReporter{}}
			result, e := s.engine.Run(ctx, apkgo.Job{Config: cfg, APKFile: pkg.Path, APKFile64: pkg.Path64, Stores: groupNames(group), Notes: j.Request.Notes, Listing: j.Request.Listing, ReleaseTime: releaseTime(j.Request), DryRun: j.Request.DryRun, Timeout: time.Duration(j.Request.TimeoutSeconds) * time.Second, Progress: progress, Events: func(ev uploader.Event) {
				if ev.Type == uploader.EventHookRun && ev.Err != nil {
					_ = s.mutate(id, func(j *Job) {
						for k := range j.Attempts {
							if j.Attempts[k].Store == ev.Store {
								name := "发布后"
								if ev.Hook == "before" {
									name = "发布前"
								}
								j.Attempts[k].HookWarnings = append(j.Attempts[k].HookWarnings, name+"脚本执行失败（输出未记录，以免泄露凭证）")
							}
						}
					})
				}
				if ev.Type == uploader.EventStoreEnd && ev.Result != nil {
					s.recordStoreResult(id, ev.Result, channels)
				}
			}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if e != nil {
				if ctx.Err() == nil {
					s.groupError(id, region, redact(e.Error(), channels))
				}
			} else if result == nil {
				s.groupError(id, region, "上传未返回结果")
			} else {
				for _, r := range result.Results {
					if r != nil {
						s.recordStoreResult(id, r, channels)
					}
				}
			}
		}
		cleanup()
		s.notify("job.changed", id)
	}
	s.finish(id, ctx)
}
func (s *Service) recordStoreResult(id string, result *store.UploadResult, channels []Channel) {
	_ = s.mutate(id, func(j *Job) {
		for k := range j.Attempts {
			a := &j.Attempts[k]
			if a.Store != result.Store {
				continue
			}
			a.State = "failed"
			if result.Success {
				a.State = "succeeded"
			}
			a.Error = redact(result.Error, channels)
			if strings.HasPrefix(result.Error, "before hook:") {
				a.Error = "商店发布前脚本执行失败，未执行上传（输出未记录）"
			}
			a.Category = string(result.Category)
			a.DurationMs = result.DurationMs
			// The opaque submission ID is not a credential and must stay exact.
			a.ExternalID = result.ExternalID
			a.Listing = slices.Clone(result.Listing)
			if result.Success && j.Kind == "publish" && !j.Request.DryRun && a.Review == nil {
				a.Review = &ReviewStatus{State: "pending", Watching: true, NextCheckAt: now()}
			}
		}
	})
	s.notify("job.changed", id)
}
func groupNames(channels []Channel) []string {
	result := []string{}
	for _, c := range channels {
		result = append(result, c.Store)
	}
	return result
}
func (s *Service) groupError(id, region, msg string) {
	_ = s.mutate(id, func(j *Job) {
		for k := range j.Attempts {
			if j.Attempts[k].Region == region && j.Attempts[k].State != "succeeded" {
				j.Attempts[k].State = "failed"
				j.Attempts[k].Error = msg
			}
		}
	})
}
func (s *Service) finish(id string, ctx context.Context) {
	_ = s.mutate(id, func(j *Job) {
		success := 0
		for k := range j.Attempts {
			a := &j.Attempts[k]
			if a.State == "succeeded" {
				success++
			}
			if a.State == "queued" || a.State == "running" {
				a.State = "failed"
				a.Error = "商店未返回最终结果"
				if ctx.Err() != nil {
					a.State = "cancelled"
					a.Error = "任务已取消或超时"
				}
			}
		}
		j.State = "failed"
		if success == len(j.Attempts) {
			j.State = "succeeded"
			if j.Error != "" || j.PersistenceError != "" {
				j.State = "partial_failed"
			}
		} else if j.Cancelling {
			j.State = "cancelled"
		} else if success > 0 {
			j.State = "partial_failed"
		}
		if ctx.Err() == context.DeadlineExceeded {
			j.Error = "任务超过设置的时间限制"
		}
		j.Cancelling = false
		j.FinishedAt = now()
	})
}
func (s *Service) validatePackage(pkg PackageInput, channels []Channel) error {
	info, err := s.ParsePackage(pkg.Path)
	if err != nil {
		return err
	}
	if pkg.PackageName == "" {
		return fmt.Errorf("请填写该包的包名")
	}
	if info.Info.PackageName != "" && info.Info.PackageName != pkg.PackageName {
		return fmt.Errorf("安装包包名 %s 与配置 %s 不一致", info.Info.PackageName, pkg.PackageName)
	}
	if info.Kind == "aab" && !packagePattern.MatchString(pkg.PackageName) {
		return fmt.Errorf("请填写有效的 AAB 包名")
	}
	if pkg.Path64 != "" {
		if info.Kind != "apk" {
			return fmt.Errorf("只有 APK 支持 64 位分包")
		}
		other, e := s.ParsePackage(pkg.Path64)
		if e != nil {
			return e
		}
		if other.Kind != "apk" || other.Info.PackageName != pkg.PackageName || other.Info.VersionCode != info.Info.VersionCode {
			return fmt.Errorf("64 位包的包名和版本号必须一致")
		}
		if !apk.Is64BitOnly(other.ABIs) {
			return fmt.Errorf("64 位分包包含非 64 位架构")
		}
	}
	schemas := map[string]store.ConfigSchema{}
	for _, sc := range store.Schemas() {
		schemas[sc.Name] = sc
	}
	for _, c := range channels {
		sc := schemas[baseStore(c.Store)]
		if info.Kind == "aab" && !sc.AcceptsAAB {
			return fmt.Errorf("%s 不支持 AAB", c.Store)
		}
		if (info.Kind == "harmony") != (sc.Platform == store.PlatformHarmony) {
			return fmt.Errorf("%s 与安装包平台不匹配", c.Store)
		}
	}
	return nil
}
func (s *Service) materialize(id, region string, pkg PackageInput, channels []Channel) (*config.Config, func(), error) {
	dir := filepath.Join(s.dir, "credentials-temp", id+"-"+region)
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, cleanup, err
	}
	cfg := &config.Config{Stores: map[string]map[string]string{}}
	for _, c := range channels {
		values := maps.Clone(c.Credentials)
		if values == nil {
			values = map[string]string{}
		}
		if values["service_account"] != "" && values["service_account_file"] != "" {
			return nil, cleanup, fmt.Errorf("%s 的 Service Account 正文和文件导入只能选择一种", c.Store)
		}
		if values["cert"] != "" && values["cert_file"] != "" {
			return nil, cleanup, fmt.Errorf("%s 的证书正文和文件导入只能选择一种", c.Store)
		}
		if (baseStore(c.Store) == "huawei" || baseStore(c.Store) == "harmony") && values["service_account"] == "" && values["service_account_file"] == "" && (values["client_id"] == "" || values["client_secret"] == "") {
			return nil, cleanup, fmt.Errorf("%s 需填写 Service Account 或完整的客户端 ID 和密钥", c.Store)
		}
		for key := range values {
			if strings.HasPrefix(key, "_") {
				delete(values, key)
			}
		}
		if values["package_name"] != "" && pkg.PackageName != "" && values["package_name"] != pkg.PackageName {
			return nil, cleanup, fmt.Errorf("%s 的账号包名与绑定安装包不一致", c.Store)
		}
		if pkg.PackageName != "" {
			values["package_name"] = pkg.PackageName
		}
		if baseStore(c.Store) == "googleplay" && values["track"] == "" {
			values["track"] = "production"
		}
		for _, key := range []string{"json_key_file", "service_account_file", "cert_file"} {
			if body := values[key]; body != "" {
				path := filepath.Join(dir, c.Store+"-"+key)
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					return nil, cleanup, err
				}
				values[key] = path
			}
		}
		cfg.Stores[c.Store] = values
	}
	return cfg, cleanup, nil
}
