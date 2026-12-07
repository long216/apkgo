import { useState } from "react";
import { call } from "./api";
import { baseStore } from "./types";
import type { Channel, Field, Schema } from "./types";
import { credentialDescription, jsonCredentialIssue } from "./ui";

export function CredentialEditor({ channel, schema, onChange, perform, busy }: {
  channel: Channel; schema?: Schema; onChange: (credentials: Record<string, string>) => void;
  perform: (fn: () => Promise<void>) => Promise<void>; busy: boolean;
}) {
  const store = baseStore(channel.store);
  const hasModes = store === "huawei" || store === "harmony";
  const [mode, setMode] = useState(channel.credentials.service_account || channel.credentials.service_account_file ? "service" : channel.credentials.client_id || channel.credentials.client_secret ? "legacy" : "service");
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const values = channel.credentials;
  const fields = schema?.ui_fields || [];
  const set = (key: string, value: string) => onChange({ ...values, [key]: value });
  // 合并正文与文件导入控件，沿用已有字段，避免迁移/丢失已保存的凭证。
  const visible = fields.filter(f => {
    if (hasModes && ["client_id", "client_secret"].includes(f.key)) return mode === "legacy";
    if (hasModes && ["service_account", "service_account_file"].includes(f.key) && mode !== "service") return false;
    for (const [body, file] of [["service_account", "service_account_file"], ["cert", "cert_file"]]) {
      if (!fields.some(field => field.key === body) || !fields.some(field => field.key === file)) continue;
      if (values[body] && values[file]) return true; // 旧冲突数据完整显示，交给用户修正。
      if (f.key === body) return !values[file];
      if (f.key === file) return !!values[file];
    }
    return true;
  });
  const control = (f: Field) => {
    const description = credentialDescription(f.key, store);
    const title = ({ service_account_file: "Service Account JSON 正文", cert_file: "证书正文", api_key: "API 密钥", api_token: "API Token", command: "发布脚本命令", lang: "资料语言", chinese_mainland_flag: "中国大陆分发" } as Record<string, string>)[f.key] || f.label;
    const issue = jsonCredentialIssue(f.key, values[f.key] || "");
    const id = `credential-${channel.store}-${f.key}`;
    const inputProps = {
      id,
      "aria-describedby": issue ? `${id}-help ${id}-error` : `${id}-help`,
      "aria-invalid": !!issue,
      "aria-required": f.required,
    };
    return <div key={f.key} className={f.type === "multiline" ? "credential-field wide-field" : "credential-field"}>
      <div className="field-heading"><label htmlFor={id}>{title}{f.required && <span className="required"> *</span>}</label>{f.type === "multiline" && <button type="button" className="text-button" aria-controls={id} aria-expanded={!!expanded[f.key]} onClick={() => setExpanded(old => ({ ...old, [f.key]: !old[f.key] }))}>{expanded[f.key] ? "收起编辑" : "展开编辑"}</button>}</div>
      {f.key === "track" ? <select {...inputProps} value={values[f.key] || ""} onChange={e => set(f.key, e.target.value)}><option value="">默认：正式生产</option>{!['', 'production', 'beta', 'alpha', 'internal'].includes(values[f.key] || '') && <option value={values[f.key]}>{values[f.key]}（已有值）</option>}<option value="production">正式生产 · production</option><option value="beta">公开测试 · beta</option><option value="alpha">封闭测试 · alpha</option><option value="internal">内部测试 · internal</option></select>
        : f.key === "chinese_mainland_flag" ? <select {...inputProps} value={values[f.key] || ""} onChange={e => set(f.key, e.target.value)}><option value="">由商店默认处理</option>{values[f.key] && !["0", "1"].includes(values[f.key]) && <option value={values[f.key]}>{values[f.key]}（已有值）</option>}<option value="1">分发至中国大陆</option><option value="0">不分发至中国大陆</option></select>
        : f.type === "multiline" ? <textarea {...inputProps} className="credential-body" rows={expanded[f.key] ? 14 : 4} value={values[f.key] || ""} spellCheck={false} onChange={e => set(f.key, e.target.value)} />
        : <input {...inputProps} type="text" value={values[f.key] || ""} onChange={e => set(f.key, e.target.value)} />}
      <small id={`${id}-help`}>{description}</small>
      {issue && <span id={`${id}-error`} className="field-error" role="status">{issue}</span>}
      {f.type === "multiline" && <button disabled={busy} onClick={() => perform(async () => { const body = await call<string>("ImportCredential"); if (body) set(f.key, body); })}>从文件导入正文</button>}
    </div>;
  };
  const isAdvanced = (f: Field) => f.key === "lang" || f.key === "chinese_mainland_flag";
  const advanced = visible.filter(isAdvanced);
  return <>
    {schema?.console_url && <div className="credential-guide"><span>在商店后台申请凭证，支持直接填写或文件导入。</span><button disabled={busy} onClick={() => perform(async () => { await call("OpenCredentialDocs", channel.store); })}>获取 API 密钥 ↗</button></div>}
    {hasModes && <label>认证方式<select value={mode} disabled={busy} onChange={e => {
      const next = e.target.value;
      perform(async () => {
        const remove = next === "service" ? ["client_id", "client_secret"] : ["service_account", "service_account_file"];
        if (remove.some(key => values[key]) && !await call<boolean>("Confirm", "切换认证方式会清空当前表单中的另一种认证凭证；保存配置后生效。是否继续？")) return;
        const credentials = { ...values }; for (const key of remove) delete credentials[key];
        onChange(credentials); setMode(next);
      });
    }}><option value="service">Service Account（推荐）</option><option value="legacy">客户端 ID 与密钥（旧版）</option></select></label>}
    {((values.service_account && values.service_account_file) || (values.cert && values.cert_file)) && <p className="field-error">正文和文件导入存在重复配置，请保留一种并清空另一种。</p>}
    {hasModes && mode === "service" && (values.client_id || values.client_secret) && <p className="hint">同时保存了旧版客户端凭证，将优先使用 Service Account；切换方式前会提示确认。</p>}
    <div className="credential-grid">{visible.filter(f => !isAdvanced(f)).map(control)}</div>
    {advanced.length > 0 && <details className="advanced"><summary>高级账号配置 <span className="hint">{advanced.some(f => values[f.key]) ? "已设置" : "可选"}</span></summary><div className="credential-grid">{advanced.map(control)}</div></details>}
  </>;
}
