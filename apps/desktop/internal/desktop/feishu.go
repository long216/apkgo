package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/KevinGong2013/apkgo/v4/pkg/store"
)

var feishuHookPath = regexp.MustCompile(`^/open-apis/bot/v2/hook/[A-Za-z0-9_-]+$`)

func validateFeishuWebhook(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "open.feishu.cn" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !feishuHookPath.MatchString(u.EscapedPath()) {
		return fmt.Errorf("请填写有效的飞书机器人 Webhook 地址（https://open.feishu.cn/open-apis/bot/v2/hook/…）")
	}
	return nil
}

func plainElement(text string) map[string]any {
	return map[string]any{"tag": "div", "text": map[string]string{"tag": "plain_text", "content": text}}
}

func feishuColumns(left, right any) map[string]any {
	return map[string]any{"tag": "column_set", "horizontal_spacing": "small", "columns": []any{
		map[string]any{"tag": "column", "width": "weighted", "weight": 1, "elements": []any{left}},
		map[string]any{"tag": "column", "width": "auto", "elements": []any{right}},
	}}
}

func feishuNote(text string) map[string]any {
	return map[string]any{"tag": "note", "elements": []any{map[string]string{"tag": "plain_text", "content": text}}}
}

func feishuStatus(text, color string) map[string]string {
	return map[string]string{"tag": "markdown", "text_align": "right",
		"content": fmt.Sprintf("<font color='%s'>%s</font>", color, text)}
}

func feishuVersion(name string, code int32) string {
	if code == 0 {
		return name
	}
	if name == "" {
		return fmt.Sprint(code)
	}
	return fmt.Sprintf("%s (%d)", name, code)
}

func feishuCard(title, color string, elements []any) map[string]any {
	return map[string]any{"msg_type": "interactive", "card": map[string]any{
		"config":   map[string]bool{"wide_screen_mode": true},
		"header":   map[string]any{"template": color, "title": map[string]string{"tag": "plain_text", "content": title}},
		"elements": elements,
	}}
}

// Never return remote bodies or HTTP errors: both can contain the webhook token.
// A rejected or ambiguous response is not retried automatically (duplicate cards).
func (s *Service) sendFeishu(ctx context.Context, raw string, payload any) error {
	raw = strings.TrimSpace(raw)
	if err := validateFeishuWebhook(raw); err != nil {
		return err
	}
	if raw == "" {
		return fmt.Errorf("请先填写飞书 Webhook 地址")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("生成飞书消息失败")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, raw, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("创建飞书通知失败")
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second}
	if s.feishuClient != nil {
		client = *s.feishuClient
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("飞书通知发送失败或超时，请检查网络及机器人配置")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("飞书通知发送失败（HTTP %d）", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64*1024+1))
	if err != nil || len(data) > 64*1024 {
		return fmt.Errorf("飞书通知响应异常")
	}
	var response struct {
		Code       *int `json:"code"`
		StatusCode *int `json:"StatusCode"`
	}
	if json.Unmarshal(data, &response) != nil || (response.Code == nil && response.StatusCode == nil) {
		return fmt.Errorf("飞书通知响应异常")
	}
	if (response.Code != nil && *response.Code != 0) || (response.StatusCode != nil && *response.StatusCode != 0) {
		return fmt.Errorf("飞书机器人拒绝了通知，请检查地址、关键词或签名校验设置")
	}
	return nil
}

func (s *Service) TestFeishuWebhook(ctx context.Context, raw string) error {
	return s.sendFeishu(ctx, raw, feishuCard("通知测试", "blue", []any{
		plainElement("飞书 Webhook 配置正常。\n将在此接收发布结果，以及审核通过或驳回的通知。"),
	}))
}

func (s *Service) cleanNotificationText(j Job, channels []Channel, text string) string {
	text = redact(text, channels)
	for _, pkg := range j.Request.Packages {
		for _, path := range []string{pkg.Path, pkg.Path64} {
			if path != "" {
				text = strings.ReplaceAll(text, path, "[安装包]")
			}
		}
	}
	text = strings.ReplaceAll(text, s.dir, "[本地目录]")
	r := []rune(text)
	if len(r) > 500 {
		return string(r[:500]) + "…"
	}
	return text
}

func (s *Service) publicationCard(j Job) any {
	const moreAccounts = "更多账号结果请在任务历史中查看。"
	// Only explicitly selected, credential-redacted fields leave this computer.
	// Do not serialize Job, PublishRequest or Profile into a webhook payload.
	p, _ := s.db.profile(j.Request.ProfileID)
	clean := func(text string) string { return s.cleanNotificationText(j, p.Channels, text) }
	type packageGroup struct {
		region, name, version string
		code                  int32
	}
	groups := make(map[packageGroup][]Attempt)
	var groupOrder []packageGroup
	success := 0
	warnings := false
	for _, a := range j.Attempts {
		group := packageGroup{a.Region, j.Request.Packages[a.Region].PackageName, a.VersionName, a.VersionCode}
		if _, ok := groups[group]; !ok {
			groupOrder = append(groupOrder, group)
		}
		groups[group] = append(groups[group], a)
		warnings = warnings || len(a.HookWarnings) > 0
		if a.State == "succeeded" {
			success++
		}
	}
	color := "green"
	if success != len(j.Attempts) || j.Error != "" || j.PersistenceError != "" || warnings {
		color = "orange"
	}
	if success == 0 {
		color = "red"
	}
	count := fmt.Sprintf(" · %d / %d 成功", success, len(j.Attempts))
	title := "提交审核或分发" + count // Keep the webhook keyword even when every account fails.
	elements := make([]any, 0)
	shown := 0
render:
	for groupIndex, group := range groupOrder {
		version := feishuVersion(clean(group.version), group.code)
		if version == "" {
			version = "版本未知"
		}
		if len(groupOrder) > 1 {
			switch group.region {
			case "domestic":
				version = "国内包 · " + version
			case "overseas":
				version = "海外包 · " + version
			}
		}
		for i, a := range groups[group] {
			if shown >= 40 {
				break render
			}
			row := make([]any, 0, 5)
			if shown > 0 {
				row = append(row, map[string]string{"tag": "hr"})
			}
			if i == 0 {
				var heading any = plainElement(version)
				if groupIndex == 0 && j.ProfileName != "" {
					heading = feishuColumns(heading, feishuNote(clean(j.ProfileName)))
				}
				row = append(row, heading)
				if group.name != "" {
					row = append(row, feishuNote(clean(group.name)))
				}
				row = append(row, map[string]string{"tag": "hr"})
			}
			kind := baseStore(a.Store)
			name := labels[kind]
			if name == "" {
				name = kind
			}
			if a.Account != "" {
				name += " · " + a.Account
			} else if a.Store != kind {
				name += " · " + a.Store
			}
			status, statusColor := "提交失败", "red"
			alreadyDone := a.State == "succeeded" && a.Category == string(store.CategoryAlreadyDone)
			reviewSubmitted := a.State == "succeeded" && !alreadyDone && canAuditStore(kind)
			switch {
			case alreadyDone:
				status, statusColor = "该版本已提交", "blue"
			case reviewSubmitted:
				status, statusColor = "✓ 已提交审核", "green"
			case a.State == "succeeded":
				status, statusColor = "✓ 提交成功", "green"
			case a.State == "cancelled" || a.State == "interrupted":
				status, statusColor = "未完成", "grey"
			}
			row = append(row, feishuColumns(plainElement(clean(name)), feishuStatus(status, statusColor)))
			if a.Error != "" {
				row = append(row, plainElement(clean(a.Error)))
			}
			if len(a.HookWarnings) > 0 {
				row = append(row, plainElement("商店发布脚本执行失败，请查看任务记录。"))
			}
			candidate := append(elements, row...)
			encoded, _ := json.Marshal(feishuCard(title, color, candidate))
			if len(encoded) > 16*1024 {
				break render
			}
			elements = candidate
			shown++
			if reviewSubmitted {
				title = "提交结果" + count
			}
		}
	}
	if shown < len(j.Attempts) {
		elements = append(elements, plainElement(moreAccounts))
	}
	if j.Error != "" {
		elements = append(elements, plainElement("任务提示："+clean(j.Error)))
	}
	if j.PersistenceError != "" {
		elements = append(elements, plainElement("任务记录保存异常，请打开软件核对提交结果。"))
	}
	return feishuCard(title, color, elements)
}

func (s *Service) notifyPublication(ctx context.Context, id string) {
	j, err := s.GetJob(id)
	if err != nil || j.Kind != "publish" || j.Request.DryRun || j.State == "running" || ctx.Err() != nil {
		return
	}
	if _, demo := s.engine.(demoEngine); demo {
		return
	}
	settings, err := s.Settings()
	if err != nil || settings.FeishuWebhookURL == "" {
		return
	}
	if err := s.sendFeishu(ctx, settings.FeishuWebhookURL, s.publicationCard(j)); err != nil {
		_ = s.mutate(id, func(j *Job) { j.NotificationError = err.Error() + "；提交结果不受影响" })
		s.notify("job.changed", id)
	}
}
