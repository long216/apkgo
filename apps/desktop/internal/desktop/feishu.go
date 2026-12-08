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
	const title = "提交结果"
	const moreAccounts = "更多账号结果请在任务历史中查看。"
	// Only explicitly selected, credential-redacted fields leave this computer.
	// Do not serialize Job, PublishRequest or Profile into a webhook payload.
	p, _ := s.db.profile(j.Request.ProfileID)
	clean := func(text string) string { return s.cleanNotificationText(j, p.Channels, text) }
	success := 0
	warnings := false
	for _, a := range j.Attempts {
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
	elements := []any{plainElement("商店配置：" + clean(j.ProfileName) + fmt.Sprintf("\n提交完成 %d / %d 个账号", success, len(j.Attempts)))}
	for i, a := range j.Attempts {
		if i >= 40 {
			elements = append(elements, plainElement(moreAccounts))
			break
		}
		label := labels[baseStore(a.Store)]
		if label == "" {
			label = baseStore(a.Store)
		}
		state := "❌ 提交失败"
		if a.State == "succeeded" {
			state = "✅ 提交完成"
		}
		if a.State == "cancelled" || a.State == "interrupted" {
			state = "⏹ 未完成"
		}
		account := a.Account
		if account == "" && a.Store != baseStore(a.Store) {
			account = a.Store
		}
		name := label
		if account != "" {
			name += " · " + account
		}
		text := clean(name) + "：" + state
		pkg := j.Request.Packages[a.Region].PackageName
		if pkg != "" {
			text += "\n包名：" + clean(pkg)
		}
		if a.VersionName != "" || a.VersionCode != 0 {
			text += fmt.Sprintf("\n版本：%s (%d)", clean(a.VersionName), a.VersionCode)
		}
		if a.Error != "" {
			text += "\n原因：" + clean(a.Error)
		}
		if len(a.HookWarnings) > 0 {
			text += "\n提示：商店发布脚本执行失败，请查看任务记录。"
		}
		// Leave space for the final task warning and footer within the bot's
		// message size limit, even with many accounts and long failure reasons.
		candidate := append(append([]any(nil), elements...), plainElement(text))
		encoded, _ := json.Marshal(feishuCard(title, color, candidate))
		if len(encoded) > 16*1024 {
			elements = append(elements, plainElement(moreAccounts))
			break
		}
		elements = append(elements, plainElement(text))
	}
	if j.Error != "" {
		elements = append(elements, plainElement("任务提示："+clean(j.Error)))
	}
	if j.PersistenceError != "" {
		elements = append(elements, plainElement("任务记录保存异常，请打开软件核对提交结果。"))
	}
	elements = append(elements, plainElement("提交完成不代表审核通过。审核状态请在任务历史中查看。"))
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
