import { useState } from "react";
import { call } from "./api";
import type { Listing, ListingFields, Schema } from "./types";
import { baseStore } from "./types";
import { ImagePreview } from "./ImagePreview";
import { imageLimits, moveImage, textLimit } from "./listing-ui";
import type { ListingSpec } from "./listing-ui";

export function ListingEditor({ value, onChange, names, schemas, perform }: {
  value: Listing; onChange: (value: Listing) => void; names: string[]; schemas: Schema[];
  perform: (fn: () => Promise<void>) => Promise<void>;
}) {
  const [target, setTarget] = useState("");
  const key = names.includes(target) ? target : "";
  const layer = key ? value.stores?.[key] || {} : value;
  const fields = (change: Partial<ListingFields>) => {
    if (key) onChange({ ...value, stores: { ...value.stores, [key]: { ...layer, ...change } } });
    else onChange({ ...value, ...change });
  };
  const schema = schemas.find(s => s.name === baseStore(key));
  const spec = schema?.listing as ListingSpec | undefined;
  const disabled = !!key && !spec;
  const inheritance = (field: keyof ListingFields) => key && !layer[field] && value[field] ? "沿用通用资料" : key && layer[field] ? "此账号单独设置" : "";
  const textSummary = (field: "brief" | "description") => `${Array.from(layer[field] || "").length} 字符 · ${key ? textLimit(spec?.[field]) : "各商店限制不同，预检查将逐项校验"}`;
  const effectiveIcon = layer.icon || (key ? value.icon : "");
  const screenshots = layer.screenshots?.length ? layer.screenshots : key ? value.screenshots || [] : [];
  return <section className="listing-editor">
    <div className="row"><h3>商店资料（随此次版本提交）</h3><div className="actions"><button onClick={() => perform(async () => { const ls = await call<Listing | null>("ImportListing"); if (ls) onChange(ls); })}>导入资料 JSON</button><button onClick={() => onChange({})}>清空本次资料</button></div></div>
    <p className="hint">只填写需要更新的字段；账号空值沿用通用资料，没有通用值则保留商店原资料。此处不修改应用名称。</p>
    <label>编辑范围<select value={key} onChange={e => setTarget(e.target.value)}><option value="">通用资料</option>{names.map(name => <option key={name} value={name}>{schemas.find(s => s.name === baseStore(name))?.label || name} · {name}{Object.values(value.stores?.[name] || {}).some(v => Array.isArray(v) ? v.length > 0 : !!v) ? "（已单独设置）" : "（沿用通用）"}</option>)}</select></label>
    {key && <p className={disabled ? "field-error" : "hint"}>{disabled ? "此商店不支持资料同步，将只上传安装包；已有填写不会被自动删除。" : "此账号的非空字段覆盖通用资料，预检查会按商店规则校验。"}</p>}
    <fieldset disabled={disabled}>
      <label>一句话简介 <span className="tag">{inheritance("brief")}</span><input value={layer.brief || ""} placeholder={key ? value.brief || "留空沿用通用资料或保留原资料" : "可选"} onChange={e => fields({ brief: e.target.value })} /><small>{textSummary("brief")}</small></label>
      <label>应用描述 <span className="tag">{inheritance("description")}</span><textarea rows={5} value={layer.description || ""} placeholder={key ? value.description || "留空沿用通用资料或保留原资料" : "可选"} onChange={e => fields({ description: e.target.value })} /><small>{textSummary("description")}</small></label>
      <button onClick={() => perform(async () => { const text = await call<string>("ImportText"); if (text) fields({ description: text }); })}>从文本导入描述</button>
      <div className="media-section"><div><h4>应用图标 <span className="tag">{inheritance("icon")}</span></h4><p className="hint">{imageLimits(spec?.icon)}</p><div className="actions"><button onClick={() => perform(async () => { const paths = await call<string[]>("ChooseImages"); if (paths?.length) fields({ icon: paths[0] }); })}>选择图标</button>{layer.icon && <button onClick={() => fields({ icon: "" })}>{key ? "恢复沿用通用" : "移除"}</button>}</div>{effectiveIcon && <p className="hint file-path">{effectiveIcon}</p>}</div>{effectiveIcon && <ImagePreview path={effectiveIcon} title="应用图标" />}</div>
      <h4>应用截图 <span className="tag">{key && !layer.screenshots?.length && value.screenshots?.length ? "沿用通用资料" : `${screenshots.length} 张`}</span></h4>
      <p className="hint">{imageLimits(spec?.screenshot)}{spec?.min_screenshots ? ` · 至少 ${spec.min_screenshots} 张` : ""}{spec?.max_screenshots ? ` · 最多 ${spec.max_screenshots} 张` : ""} · 按下面的顺序提交</p>
      <div className="screenshot-grid">{screenshots.map((path, index) => <div className="screenshot-card" key={`${index}:${path}`}><ImagePreview path={path} title={`截图 ${index + 1}`} /><p className="hint file-path" title={path}>{index + 1}. {path.split(/[\\/]/).pop()}</p><div className="actions"><button aria-label={`截图 ${index + 1} 前移`} disabled={index === 0} onClick={() => fields({ screenshots: moveImage(screenshots, index, -1) })}>前移</button><button aria-label={`截图 ${index + 1} 后移`} disabled={index === screenshots.length - 1} onClick={() => fields({ screenshots: moveImage(screenshots, index, 1) })}>后移</button><button aria-label={`删除截图 ${index + 1}`} onClick={() => fields({ screenshots: screenshots.filter((_, i) => i !== index) })}>删除</button></div></div>)}</div>
      <div className="actions"><button onClick={() => perform(async () => { const paths = await call<string[]>("ChooseImages"); if (paths?.length) fields({ screenshots: [...screenshots, ...paths] }); })}>添加截图</button>{key && !!layer.screenshots?.length && <button onClick={() => fields({ screenshots: [] })}>恢复沿用通用截图</button>}</div>
      <details><summary>手动编辑图片路径</summary><label>图标路径<input value={layer.icon || ""} onChange={e => fields({ icon: e.target.value })} /></label><label>截图路径（每行一个）<textarea rows={4} value={(layer.screenshots || []).join("\n")} onChange={e => fields({ screenshots: e.target.value.split("\n").map(path => path.trim()).filter(Boolean) })} /></label></details>
    </fieldset>
    {names.some(n => !schemas.find(s => s.name === baseStore(n))?.listing) && <p className="hint">部分所选商店不支持资料同步，将保留其原资料。</p>}
    {spec && <details><summary>查看此商店资料要求</summary><ul className="spec-list"><li>简介：{textLimit(spec.brief)}</li><li>描述：{textLimit(spec.description)}</li><li>图标：{imageLimits(spec.icon)}</li><li>截图：{imageLimits(spec.screenshot)}</li></ul><p className="hint">最终以预检查及商店规则为准，部分商店还限制标点、图片内容等。</p></details>}
  </section>;
}
