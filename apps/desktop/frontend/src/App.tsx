import { useEffect, useRef, useState } from "react";
import { call } from "./api";
import logoURL from "../../build/logo.svg";
import "./credential-help.css";
import { CredentialEditor } from "./CredentialEditor";
import { HistoryWorkspace } from "./HistoryWorkspace";
import { AuditActions } from "./AuditActions";
import { packageMetadataSummary, packageVersion, requiresPackageName } from "./package-ui";
import { publicationIssue, summaryAccounts, taskState, taskTypes, taskType } from "./ui";
import {
  accepts,
  emptyProfile,
  emptyPackages,
  defaultBindings,
  regionNames,
  regions,
  retryable,
  taskPackageName,
  preflightSubmitted,
  canReview,
  reviewNames,
  reviewTitle,
  wasUnsupportedPlayReview,
  baseStore, categoryNames,
} from "./types";
import type {
  Profile,
  Summary,
  Schema,
  PackageInfo,
  Request,
  Job,
  Region,
} from "./types";

const stateNames: Record<string, string> = {
  running: "正在执行",
  succeeded: "提交完成",
  partial_failed: "部分失败",
  failed: "失败",
  cancelled: "已取消",
  interrupted: "已中断",
  queued: "等待执行",
};
const phaseNames: Record<string, string> = {
  auth: "认证",
  uploading: "上传安装包",
  upload: "上传安装包",
  publishing: "提交发布",
  polling: "等待商店处理",
  validating: "校验",
};
type Page = "profiles" | "publish" | "jobs" | "settings";
export default function App() {
  const [page, setPage] = useState<Page>("publish");
  const [schemas, setSchemas] = useState<Schema[]>([]);
  const [summaries, setSummaries] = useState<Summary[]>([]);
  const [jobs, setJobs] = useState<Job[]>([]);
  const [profile, setProfile] = useState<Profile | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [notes, setNotes] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [packages, setPackages] = useState(emptyPackages);
  const [bindings, setBindings] = useState<Record<string, Region>>({});
  const [timeout, setTimeout] = useState(600);
  const [preflight, setPreflight] = useState("");
  const [info, setInfo] = useState<Partial<Record<Region, PackageInfo>>>({});
  const [dataDir, setDataDir] = useState("");
  const [demo, setDemo] = useState(false);
  const [release, setRelease] = useState("");
  const [diagnosticPackage, setDiagnosticPackage] = useState("");
  const [dirty, setDirty] = useState(false);
  const [diagnoses, setDiagnoses] = useState<Record<string, string>>({});
  const [expandedAccounts, setExpandedAccounts] = useState<Record<string, boolean>>({});
  const [historyRevision, setHistoryRevision] = useState(0);
  const [defaultTimeout, setDefaultTimeout] = useState(600);
  const [savedTimeout, setSavedTimeout] = useState(600);
  const [closeToTray, setCloseToTray] = useState(true);
  const [savedCloseToTray, setSavedCloseToTray] = useState(true);
  const [feishuWebhook, setFeishuWebhook] = useState("");
  const [savedFeishuWebhook, setSavedFeishuWebhook] = useState("");
  const trackedJobs = useRef<string[]>([]);
  trackedJobs.current = [preflight, ...Object.values(diagnoses)].filter(Boolean);
  const workspaceRefresh = useRef(0);
  async function refresh() {
    const seq = ++workspaceRefresh.current;
    const [p, j] = await Promise.all([
      call<Summary[]>("ListProfiles"),
      call<Job[]>("WorkspaceJobs", trackedJobs.current),
    ]);
    if (seq !== workspaceRefresh.current) return;
    setSummaries(p);
    setJobs(j);
  }
  async function perform(fn: () => Promise<unknown>) {
    setError("");
    setNotice("");
    setBusy(true);
    try {
      await fn();
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    perform(async () => {
      setSchemas(await call("Schemas"));
      const settings = await call<{ timeout_seconds: number; close_to_tray?: boolean; feishu_webhook_url?: string }>("GetSettings");
      setTimeout(settings.timeout_seconds);
      setDefaultTimeout(settings.timeout_seconds);
      setSavedTimeout(settings.timeout_seconds);
      setCloseToTray(settings.close_to_tray ?? true);
      setSavedCloseToTray(settings.close_to_tray ?? true);
      setFeishuWebhook(settings.feishu_webhook_url ?? "");
      setSavedFeishuWebhook(settings.feishu_webhook_url ?? "");
      setDataDir(await call("DataDirectory"));
      setDemo(await call<boolean>("IsDemo"));
      await refresh();
    });
    const timer = window.setInterval(() => {
      refresh().catch((e) => setError(String(e)));
    }, 10000);
    const off = window.runtime?.EventsOn("job.changed", () => {
      refresh().catch((e) => setError(String(e)));
    });
    return () => {
      window.clearInterval(timer);
      off?.();
    };
  }, []);
  useEffect(() => {
    refresh().catch(e => setError(String(e)));
  }, [preflight, diagnoses]);
  useEffect(() => {
    const off = window.runtime?.EventsOn(
      "job.progress",
      (ev: {
        job_id: string;
        store: string;
        phase: string;
        bytes: number;
        total: number;
      }) => {
        setJobs((old) =>
          old.map((j) =>
            j.id === ev.job_id
              ? {
                  ...j,
                  attempts: j.attempts.map((a) =>
                    a.store === ev.store
                      ? {
                          ...a,
                          phase: ev.phase,
                          bytes: ev.bytes,
                          total: ev.total,
                        }
                      : a,
                  ),
                }
              : j,
          ),
        );
      },
    );
    return () => off?.();
  }, []);
  async function navigate(next: Page, force = false) {
    if (!force && !await mayLeave()) return;
    setRelease(""); setDiagnosticPackage("");
    setProfile(null);
    setExpandedAccounts({});
    setInfo({});
    setPackages(emptyPackages());
    setBindings({});
    setSelected([]);
    setPreflight("");
    setPage(next);
    setError("");
    setNotice("");
    setDirty(false);
    setDiagnoses({});
    setTimeout(savedTimeout);
    setDefaultTimeout(savedTimeout);
    setCloseToTray(savedCloseToTray);
    setFeishuWebhook(savedFeishuWebhook);
  }
  async function mayLeave() {
    const publishEdited = page === "publish" && !!profile && (regions.some(r => packages[r].path) || !!notes.trim() || !!release);
    const settingsEdited = page === "settings" && (defaultTimeout !== savedTimeout || closeToTray !== savedCloseToTray || feishuWebhook !== savedFeishuWebhook);
    return (!dirty && !publishEdited && !settingsEdited) || await call<boolean>("Confirm", settingsEdited ? "设置尚未保存，离开将丢弃修改。是否继续？" : page === "profiles" ? "有未保存的配置修改，离开将丢弃这些修改。是否继续？" : "离开将清空本次发布表单（任务记录仍保留）。是否继续？");
  }
  async function showCreatedTask() {
    // Only task creation resets history; ordinary navigation keeps its filters.
    setHistoryRevision(v => v + 1);
    await navigate("jobs", true);
    await refresh();
  }
  function update(p: Profile) {
    setProfile(p);
    setPreflight("");
    setDirty(true);
  }
  function addChannel(name: string) {
    if (!profile || !name || name === "script") return;
    const existing = profile.channels.filter(c => baseStore(c.store) === name);
    if (existing.length) {
      setExpandedAccounts(old => ({ ...old, ...Object.fromEntries(existing.map(c => [c.store, true])) }));
      return;
    }
    setProfile(current => {
      if (!current || current.channels.some(c => baseStore(c.store) === name)) return current;
      return { ...current, channels: [...current.channels, { store: name, account: "", credentials: {} }] };
    });
    setPreflight("");
    setDirty(true);
    setExpandedAccounts(old => ({ ...old, [name]: true }));
  }
  async function unselectStore(name: string) {
    if (!profile) return;
    const accounts = profile.channels.filter(c => baseStore(c.store) === name);
    if (!accounts.length) return;
    if ((profile.id || accounts.some(c => c.account.trim() || Object.values(c.credentials).some(Boolean))) &&
        !await call<boolean>("Confirm", `取消选择${label(name)}将从当前表单移除该商店的 ${accounts.length} 个账号及已填写的凭证。保存配置后才会修改本地数据库。是否继续？`)) return;
    setProfile(current => current ? { ...current, channels: current.channels.filter(c => baseStore(c.store) !== name) } : current);
    setExpandedAccounts(old => Object.fromEntries(Object.entries(old).filter(([store]) => baseStore(store) !== name)));
    setPreflight("");
    setDirty(true);
  }
  async function exportProfiles(ids: string[]) {
    if (!await call<boolean>("Confirm", "导出文件包含明文密钥、私钥和账号凭证，请妥善保管，不要公开分享。是否继续导出已保存的配置？")) return;
    const path = await call<string>("ExportProfiles", ids);
    if (path) setNotice(`配置已导出：${path}`);
  }
  async function load(id: string, next: Page) {
    if (!await mayLeave()) return false;
    setRelease(""); setDiagnosticPackage("");
    const p = await call<Profile>(next === "publish" ? "PublishProfile" : "EditProfile", id);
    setProfile(p);
    setExpandedAccounts({});
    setSelected(p.channels.map((c) => c.store));
    setPreflight("");
    setInfo({});
    setPackages(emptyPackages());
    setBindings(next === "publish" ? defaultBindings(p.channels) : {});
    setNotes("");
    setPage(next);
    setDirty(false);
    setDiagnoses({});
    return true;
  }
  async function choose(region: Region) {
    const path = await call<string>("ChoosePackage");
    if (!path || !profile) return;
    const p = structuredClone(packages);
    const metadata = await call<PackageInfo>("ParsePackage", path);
    setInfo((old) => ({ ...old, [region]: metadata }));
    p[region] = { path, package_name: metadata.info.package };
    setSelected((old) => old.filter((store) => bindings[store] !== region || accepts(schemaFor(store)!, metadata.kind)));
    setPackages(p);
    setPreflight("");
  }
  function request(dry: boolean): Request {
    return {
      profile_id: profile!.id,
      packages,
      bindings,
      stores: selected,
      notes,
      timeout_seconds: timeout,
      dry_run: dry,
      preflight_id: dry ? "" : preflight,
      release_time: release ? new Date(release).toISOString() : "",
    };
  }
  const pre = jobs.find((j) => j.id === preflight);
  const ready = pre?.state === "succeeded" && !preflightSubmitted(pre.id, jobs);
  const active = jobs.find((j) => j.kind !== "audit" && j.state === "running");
  const schemaFor = (name: string) => schemas.find((s) => s.name === baseStore(name));
  const label = (name: string) => schemaFor(name)?.label || name;
  const publishIssue = publicationIssue(selected, bindings, packages, notes, timeout);
  function packagesEditor() {
    return (
      <div className="grid">
        {regions.map((region) => (
          <section className="card" key={region}>
            <h3>{regionNames[region]}</h3>
            <label>
              安装包
              <div className="inline">
                <input
                  value={packages[region].path}
                  readOnly
                  placeholder="选择本地 APK / AAB / APP / HAP"
                />
                <button disabled={busy} onClick={() => perform(() => choose(region))}>
                  {packages[region].path ? "更换文件" : "选择文件"}
                </button>
              </div>
            </label>
            {packages[region].path ? <label>
              {requiresPackageName(info[region]) ? "包名（AAB 解析失败，请手动填写）" : "包名（从安装包解析）"}
              <input value={packages[region].package_name} readOnly={!requiresPackageName(info[region])} placeholder="com.example.app" onChange={e => { setPackages(old => ({ ...old, [region]: { ...old[region], package_name: e.target.value } })); setPreflight(""); }} />
            </label> : <p className="hint">选择本地文件后显示包名和版本信息。</p>}
            {info[region] && (
              <p className="hint">
                {info[region]!.kind.toUpperCase()} ·{" "}
                {packageMetadataSummary(info[region]!)}
                <br />
                {info[region]!.abis?.join(", ")}
                {info[region]!.size_bytes ? ` · ${(info[region]!.size_bytes! / 1024 / 1024).toFixed(1)} MB` : ""}
              </p>
            )}
            {info[region]?.metadata_warning && <p className="field-error" role="status">{info[region]!.metadata_warning}</p>}
          </section>
        ))}
      </div>
    );
  }
  function jobCard(j: Job) {
    const failed = j.attempts.filter(retryable);
    return (
      <section className="card" key={j.id}>
        <div className="row">
          <div>
            <h3>
              {j.profile_name}{" "}
              <span className="tag">
                {taskTypes[taskType(j)] || j.kind}
              </span>
            </h3>
            <p className="hint">
              {new Date(j.created_at).toLocaleString()} · {j.request.notes}
            </p>
          </div>
          <span className={`status ${j.state}`}>
            {taskState(j)}
          </span>
        </div>
        {j.error && <p className="error">{j.error}</p>}
        <div className="attempts">
          {j.attempts.map((a) => (
            <div className="attempt" key={a.store}>
              <div className="attempt-heading">
                <div className="attempt-identity"><strong>{label(a.store)}</strong>
                <span className="attempt-account">
                  {j.kind === "publish" ? `${regionNames[a.region]} · ` : ""}{a.account || a.store}
                </span></div>
                <span className={`status ${a.state}`}>
                  {a.state === "succeeded" &&
                  (j.request.dry_run || j.kind !== "publish")
                    ? "检查完成"
                    : stateNames[a.state]}
                </span>
              </div>
              <p className="hint attempt-metadata">
                <span>包名 <code>{taskPackageName(j.request, a.region) || "未指定"}</code></span>
                {a.track && <span>提交轨道 {a.track}</span>}
                {(phaseNames[a.phase] || a.phase) && <span>阶段 {phaseNames[a.phase] || a.phase}</span>}
                {a.duration_ms > 0 && <span>耗时 {(a.duration_ms / 1000).toFixed(1)} 秒</span>}
              </p>
              {a.total > 0 && (
                <>
                  <progress value={a.bytes} max={a.total} />
                  <span className="hint">
                    {" "}
                    {Math.min(100, Math.round((a.bytes / a.total) * 100))}%
                  </span>
                </>
              )}
              {a.state === "running" && a.total > 0 && a.bytes >= a.total && <p className="hint">上传完成，等待商店响应；尚未确认提交成功。</p>}
              {a.error && <pre>{a.error}</pre>}
              {a.hook_warnings?.map((warning, i) => <p className="error" key={i}>{warning}</p>)}
              {a.category && <p className="hint">结果分类：{categoryNames[a.category] || a.category}</p>}
              {!!a.listing?.length && <p className="hint">已同步资料：{a.listing.map(f => ({ brief: "简介", description: "描述", icon: "图标", screenshots: "截图" })[f] || f).join("、")}</p>}
              {a.external_id && (
                <p className="hint">提交编号：{a.external_id}</p>
              )}
              {canReview(j, a) && (
                <div className="review-box">
                  <div className="row">
                    <strong>{j.kind === "audit" ? `当前应用：${reviewNames[a.review?.state || "pending"] || "状态未知"}` : wasUnsupportedPlayReview(a,true) ? "可重新查询" : reviewTitle(a.review)}</strong>
                    <span className="hint">{a.review?.checking ? "正在查询" : a.review?.pending ? "等待刷新" : a.review?.watching ? "自动监听中" : "未监听"}</span>
                  </div>
                  {a.review?.detail && !wasUnsupportedPlayReview(a,j.kind==="publish") && <p>{a.review.detail}</p>}
                  {a.review?.scope === "application" && <p className="hint">当前应用状态：{reviewNames[a.review.application_state || "unknown"] || "状态未知"}（{j.kind === "audit" ? "按包名查询" : "不代表本次提交"}）{a.review.application_detail && ` · ${a.review.application_detail}`}</p>}
                  {a.review?.error && <p className="error">查询失败：{a.review.error}（不影响上传结果）</p>}
                  {(a.review?.version_name || !!a.review?.version_code) && <p className="hint">商店返回版本：{packageVersion(a.review.version_name,a.review.version_code)}</p>}
                  <p className="hint">
                    {a.review?.checked_at ? `上次查询：${new Date(a.review.checked_at).toLocaleString()}` : "尚未查询；提交完成不代表审核通过。"}
                    {a.review?.watching && a.review.next_check_at && ` · 下次：${new Date(a.review.next_check_at).toLocaleString()}`}
                  </p>
                  <AuditActions jobID={j.id} attempt={a} published={j.kind==="publish"} busy={busy}
                    run={action => perform(async () => {
                      await action();
                      await refresh();
                    })} />
                </div>
              )}
              {j.kind === "publish" && !j.request.dry_run && j.state !== "running" && retryable(a) && (
                <button disabled={busy || !!active} onClick={() => perform(async () => {
                  await call("RetryStores", j.id, [a.store]);
                  setNotice(`正在为 ${label(a.store)} 重新预检查，检查完成后确认提交。`);
                  await refresh();
                })}>只重试此商店（先检查）</button>
              )}
            </div>
          ))}
        </div>
        {j.request.release_time && <p className="hint">商店定时上架：{new Date(j.request.release_time).toLocaleString()}（不支持的商店立即发布）</p>}
        {j.listing_result && <div>
          <h4>读取结果</h4>
          {j.listing_result.file && <p className="hint">本地资料：{j.listing_result.file}</p>}
          {j.listing_result.stores.map(row => <details key={row.store}><summary>{label(row.store)} · {row.store} · {row.supported ? row.error || "读取完成" : "暂不支持读取"}</summary>
            <p>{row.fields.brief}</p><pre>{row.fields.description}</pre><p className="hint">图标：{row.fields.icon || "未读取"} · 截图 {row.fields.screenshots?.length || 0} 张</p>{row.notes?.map((n, i) => <p className="hint" key={i}>{n}</p>)}
          </details>)}
        </div>}
        <div className="actions">
          {j.state === "running" && (
            <button
              disabled={j.cancelling}
              onClick={() =>
                perform(async () => {
                  await call("CancelPublish", j.id);
                  await refresh();
                })
              }
            >
              取消任务
            </button>
          )}
          {j.kind === "publish" &&
            j.state !== "running" &&
            !j.request.dry_run &&
            failed.length > 0 && (
              <button
                onClick={() =>
                  perform(async () => {
                    const id = await call<string>(
                      "RetryStores",
                      j.id,
                      failed.map((a) => a.store),
                    );
                    setPreflight(id);
                    setNotice(
                      "正在为失败商店重新预检查。检查完成后点击确认提交。",
                    );
                    await refresh();
                  })
                }
              >
                重试全部失败商店（先检查）
              </button>
            )}
          {j.parent_id && j.request.dry_run && j.state === "succeeded" && !preflightSubmitted(j.id, jobs) && (
            <button
              className="primary"
              disabled={!!active || busy}
              onClick={() =>
                perform(async () => {
                  if (!await call<boolean>("Confirm", "预检查通过，确认正式提交？配置中的发布钩子和自定义脚本会执行本地命令；定时及资料参数沿用原任务。"))
                    return;
                  await call("StartPublish", {
                    ...j.request,
                    dry_run: false,
                    preflight_id: j.id,
                  });
                  await refresh();
                })
              }
            >
              确认重试提交
            </button>
          )}
        </div>
      </section>
    );
  }
  return (
    <div className="layout">
      <aside>
        <div className="brand">
          <img className="brand-logo" src={logoURL} alt="shengshu 标志" />
          <span className="brand-caption">应用发布工作台</span>
        </div>
        <nav>
          {(
            [
              ["publish", "新建任务"],
              ["profiles", "商店配置"],
              ["jobs", "任务与历史"],
              ["settings", "设置"],
            ] as [Page, string][]
          ).map(([key, name]) => (
            <button
              className={page === key ? "current" : ""}
              disabled={busy}
              key={key}
              onClick={() => perform(() => navigate(key))}
            >
              {name}
            </button>
          ))}
        </nav>
        <div className="local">
          <span className="dot" /> 本地工作空间
          <small>账号与历史保存在这台电脑</small>
        </div>
      </aside>
      <main>
        <header>
          <div>
            <h1>
              {
                {
                  profiles: "商店配置",
                  publish: "新建任务",
                  jobs: "任务与历史",
                  settings: "设置",
                }[page]
              }
            </h1>
            <p className="subtitle">
              {{ publish: "选择安装包与商店账号，预检查后确认发布。", profiles: "管理商店账号与凭证，安装包在每次发布时选择。", jobs: "查看发布结果与审核状态。", settings: "管理发布默认值、配置导入导出和本地数据。" }[page]}
            </p>
          </div>
          {active && (
            <button onClick={() => perform(() => navigate("jobs"))}>
              查看正在执行的任务 →
            </button>
          )}
        </header>
        {demo && <div className="notice demo-banner"><strong>演示模式 · 不会真实上传</strong><details><summary>演示说明</summary><p>使用独立测试数据库，发布、诊断、审核均为模拟。测试 APK 位于 {dataDir}/演示安装包；失败账号把 DEMO_FAIL 改成 DEMO_OK 后可重试成功。审核每 5 秒查询，华为模拟通过、小米模拟驳回，Google Play 按本次提交的轨道和版本号模拟审核。</p></details></div>}
        {error && (
          <div role="alert" className="error banner">
            {error}
            <button onClick={() => setError("")}>关闭</button>
          </div>
        )}
        {notice && <div className="notice banner">{notice}</div>}
        {page === "profiles" && !profile && (
          <>
            <div className="actions">
              <button
                className="primary"
                onClick={() => { setProfile(emptyProfile()); setDirty(false); }}
              >
                ＋ 创建商店配置
              </button>
            </div>
            {summaries.map((p) => (
              <section className="card row" key={p.id}>
                <div>
                  <h3>{p.name}</h3>
                  <p className="hint">{p.channels} 个账号</p>
                  {p.accounts?.length ? <p className="hint">{summaryAccounts(p.accounts, schemas)}</p> : null}
                </div>
                <div className="actions">
                  <button disabled={busy} onClick={() => perform(() => load(p.id, "profiles"))}>
                    编辑
                  </button>
                  <button
                    className="danger"
                    disabled={busy}
                    onClick={() =>
                      perform(async () => {
                        if (
                          await call<boolean>("Confirm",
                            "删除此配置及其中的凭证？历史记录将保留。",
                          )
                        ) {
                          await call("DeleteProfile", p.id);
                          await refresh();
                        }
                      })
                    }
                  >
                    删除
                  </button>
                </div>
              </section>
            ))}
            {summaries.length === 0 && (
              <div className="empty">
                创建配置后，可以统一管理商店与账号。
              </div>
            )}
          </>
        )}
        {page === "profiles" && profile && (
          <fieldset className="workspace-form profile-editor" disabled={busy}>
            <section className="card profile-basics">
              <h3>{profile.id ? "编辑商店配置" : "创建商店配置"}</h3>
              <p className="hint">为这组商店账号起个名称，方便发布时选择。</p>
              <label className="profile-name-field">
                配置名称
                <input
                  value={profile.name}
                  placeholder="例如：我的应用"
                  onChange={(e) => update({ ...profile, name: e.target.value })}
                />
              </label>
            </section>
            <section className="card profile-accounts">
            <div className="profile-accounts-heading">
              <div><h3>商店与账号 <span className="tag">{profile.channels.length} 个账号</span></h3><p className="hint">点击商店选择或取消选择；在下方展开账号填写凭证。</p></div>
            </div>
            <div className="profile-store-picker" role="group" aria-label="选择要添加的商店">
              {schemas.filter(s => s.name !== "script").map(s => {
                const accounts = profile.channels.filter(c => baseStore(c.store) === s.name);
                const chosen = accounts.length > 0;
                return <button key={s.name} className={chosen ? "is-selected" : ""} aria-pressed={chosen} aria-label={chosen ? `${s.label}（已选中）` : `添加${s.label}`} aria-controls={chosen ? accounts.map(c => `profile-account-${c.store}`).join(" ") : undefined} onClick={() => chosen ? perform(() => unselectStore(s.name)) : addChannel(s.name)}><strong>{s.label}</strong><span aria-hidden="true">{chosen ? "✓" : "＋"}</span></button>;
              })}
              {!schemas.length && <p className="hint">正在加载可用商店…</p>}
            </div>
            {!!profile.channels.length && <div className="profile-selected-heading"><h4>已选商店</h4><span className="hint">展开填写凭证，折叠不会丢失内容</span></div>}
            {profile.channels.map((c, index) => (
              <details className="card account-card" id={`profile-account-${c.store}`} key={c.store} open={!!expandedAccounts[c.store]}>
                <summary onClick={e => { e.preventDefault(); setExpandedAccounts(old => ({ ...old, [c.store]: !old[c.store] })); }}><strong>{label(c.store)}</strong><span>{c.account || "未填写账号备注"}</span><span className="tag">{Object.values(c.credentials).some(Boolean) ? "已填写凭证" : "待填写凭证"}</span><span className="expand-label">{expandedAccounts[c.store] ? "收起" : "展开"}</span></summary>
                <div className="account-content">
                <div className="row">
                  <h3>{label(c.store)} <span className="tag">{c.store}</span></h3>
                  <button
                    className="danger"
                    onClick={() =>
                      update({
                        ...profile,
                        channels: profile.channels.filter(
                          (_, i) => i !== index,
                        ),
                      })
                    }
                  >
                    移除
                  </button>
                </div>
                <div className="grid">
                  <label>
                    账号备注
                    <input
                      value={c.account}
                      placeholder="例如：公司开发者账号"
                      onChange={(e) => {
                        const p = structuredClone(profile);
                        p.channels[index].account = e.target.value;
                        update(p);
                      }}
                    />
                  </label>
                </div>
                <CredentialEditor channel={c} schema={schemaFor(c.store)} busy={busy} perform={perform} onChange={credentials => { const p = structuredClone(profile); p.channels[index].credentials = credentials; update(p); }} />
                <label>深入诊断包名（仅本次，不保存）<input value={diagnosticPackage} placeholder="可选；检查应用映射与发布权限" onChange={e => setDiagnosticPackage(e.target.value)} /></label>
                <button
                  disabled={busy || !!active}
                  onClick={() =>
                    perform(async () => {
                      const id = await call<string>("SaveProfile", profile);
                      setProfile({ ...profile, id }); setDirty(false);
                      const task = await call<string>("DiagnosePackage", id, c.store, diagnosticPackage.trim());
                      setDiagnoses(old => ({ ...old, [c.store]: task }));
                      await refresh();
                    })
                  }
                >
                  保存并诊断凭证
                </button>
                {diagnoses[c.store] && jobs.find(j => j.id === diagnoses[c.store]) && <div className="diagnostic-result">{jobCard(jobs.find(j => j.id === diagnoses[c.store])!)}</div>}
                </div>
              </details>
            ))}
            </section>
            <footer className="profile-editor-footer">
              <span className="hint" role="status">{dirty ? "有未保存的修改" : profile.id ? "配置已保存" : "新配置尚未保存"}</span>
              <div className="actions">
              <button disabled={busy} onClick={() => perform(() => navigate("profiles"))}>返回列表</button>
              <button
                className="primary"
                disabled={busy}
                onClick={() =>
                  perform(async () => {
                    await call("SaveProfile", profile);
                    await navigate("profiles", true);
                    await refresh();
                    setNotice("配置已保存");
                  })
                }
              >
                保存配置
              </button>
              </div>
            </footer>
          </fieldset>
        )}
        {page === "publish" && (
          <fieldset className="workspace-form" disabled={busy}>
            <section className={`card publish-start ${profile ? "has-profile" : ""}`}>
              <div className="publish-start-heading">
                <div>
                  <h3>{profile ? "已选商店配置" : "先选择商店配置"}</h3>
                  <p>{profile ? `已配置 ${profile.channels.length} 个账号，下面选择本次安装包与目标商店。` : summaries.length ? "使用已保存的商店账号，安装包在本次发布时选择。" : "还没有商店配置，先添加商店账号和凭证。"}</p>
                </div>
                <button className={!summaries.length ? "primary" : ""} onClick={() => perform(async () => {
                  await navigate("profiles");
                  if (!summaries.length) { setProfile(emptyProfile()); setDirty(false); }
                })}>{summaries.length ? "管理配置" : "＋ 创建配置"}</button>
              </div>
              {!!summaries.length && <div className="publish-profile-grid" role="radiogroup" aria-label="商店配置">
                {summaries.map(p => <label key={p.id} className={`publish-profile-card ${profile?.id === p.id ? "is-selected" : ""}`}>
                  <input type="radio" name="publish-profile" value={p.id} aria-label={p.name} checked={profile?.id === p.id} onChange={() => perform(async () => { if (profile?.id !== p.id) await load(p.id, "publish"); })} />
                  <strong>{p.name}</strong>
                  <span>{p.channels} 个账号</span>
                  {!!p.accounts?.length && <small title={summaryAccounts(p.accounts, schemas)}>{summaryAccounts(p.accounts, schemas)}</small>}
                </label>)}
              </div>}
            </section>
            {profile && (
              <>
                {packagesEditor()}
                <section className="card">
                  <div className="row"><h3>目标商店与账号</h3><span className="hint">已选 {selected.length} 个账号 · 默认绑定可手动切换</span></div>
                  <div className="channel-options publish-account-grid">
                    {profile.channels.map((c) => {
                      const region = bindings[c.store];
                      const kind = region ? info[region]?.kind : undefined;
                      const compatible =
                        !kind || accepts(schemaFor(c.store)!, kind);
                      return (
                        <div
                          className={`channel-option ${selected.includes(c.store) ? "is-selected" : ""} ${compatible ? "" : "disabled"}`}
                          key={c.store}
                        >
                          <input
                            type="checkbox"
                            aria-label={`选择发布账号 ${label(c.store)} · ${c.account || c.store}`}
                            checked={selected.includes(c.store)}
                            disabled={!compatible && !selected.includes(c.store)}
                            onChange={(e) => {
                              setSelected((old) =>
                                e.target.checked
                                  ? [...old, c.store]
                                  : old.filter((n) => n !== c.store),
                              );
                              setPreflight("");
                            }}
                          />
                          <div className="channel-account">
                            <strong>{label(c.store)}</strong>
                            <small>
                              {c.account || c.store}
                              <br />
                              {(region && packages[region].package_name) ||
                                "尚未填写包名"}
                              {!compatible && " · 包类型不支持"}
                            </small>
                          </div>
                          <select
                            disabled={busy}
                            aria-label={`${label(c.store)}本次使用的安装包`}
                            value={region || ""}
                            onChange={(e) => {
                              const next = e.target.value as Region;
                              setBindings((old) => ({ ...old, [c.store]: next }));
                              const nextKind = info[next]?.kind;
                              if (nextKind && !accepts(schemaFor(c.store)!, nextKind))
                                setSelected((old) => old.filter((name) => name !== c.store));
                              setPreflight("");
                            }}
                          >
                            <option value="">选择本次安装包</option>
                            {regions.map((r) => <option key={r} value={r}>{regionNames[r]}</option>)}
                          </select>
                        </div>
                      );
                    })}
                  </div>
                </section>
                <section className="card">
                  <h3>更新说明</h3>
                  <label>
                    本次版本更新内容
                    <textarea
                      rows={4}
                      placeholder="描述此次版本更新内容"
                      value={notes}
                      onChange={(e) => {
                        setNotes(e.target.value);
                        setPreflight("");
                      }}
                    />
                  </label>
                </section>
                <details className="card advanced"><summary>高级发布选项 <span className="hint">{release ? "已设置定时上架 · " : ""}定时上架与超时</span></summary>
                <section>
                  <h3>定时上架</h3>
                  <label>上架时间（可选）<input type="datetime-local" value={release} onChange={e => { setRelease(e.target.value); setPreflight(""); }} /></label>
                  <p className="hint">现在上传并提交审核，由支持的商店安排未来上架；不是电脑届时再上传。不支持的商店会立即发布。</p>
                  {release && selected.filter(n => !schemaFor(n)?.scheduled).length > 0 && <p className="error">这些账号不支持定时，将立即发布：{selected.filter(n => !schemaFor(n)?.scheduled).map(label).join("、")}</p>}
                </section>
                  <label>
                    任务超时（秒）
                    <input
                      type="number"
                      min={1}
                      max={86400}
                      value={timeout}
                      onChange={(e) => {
                        setTimeout(Number(e.target.value));
                        setPreflight("");
                      }}
                    />
                  </label>
                </details>
                {pre && jobCard(pre)}
                {ready && <section className="card publish-review"><h3>发布前最终核对</h3><p className="hint">配置：{profile.name} · 以下为本次实际提交参数，不展示密钥。</p><div className="table-scroll"><table><thead><tr><th>商店 / 账号</th><th>安装包</th><th>包名 / 版本</th></tr></thead><tbody>{selected.map(store => { const region = bindings[store]; const account = profile.channels.find(c => c.store === store); const metadata = info[region]; return <tr key={store}><td>{label(store)}<small>{account?.account || store}</small></td><td>{regionNames[region]}<small>{packages[region].path.split(/[\\/]/).pop()}</small></td><td>{packages[region].package_name}<small>{packageVersion(metadata?.info.version_name, metadata?.info.version_code)}</small></td></tr>; })}</tbody></table></div><p className="hint">上架：{release ? new Date(release).toLocaleString() : "商店正常审核后上架"} · 超时：{timeout} 秒</p><details><summary>本次更新说明</summary><pre>{notes}</pre></details><p className="hint">提交完成不代表审核通过。已配置的发布钩子和自定义脚本会执行本地命令。</p></section>}
                <footer className="publish-footer">
                  <div className="publish-summary"><strong>已选 {selected.length} 个账号 · 使用 {new Set(selected.map(s => bindings[s]).filter(Boolean)).size} 个安装包</strong><p className="hint" role="status">{busy ? "正在处理，请稍候…" : active ? "已有任务正在执行，请等待完成" : publishIssue || (ready ? "预检查通过，可以确认正式发布" : pre?.state === "failed" || pre?.state === "partial_failed" ? "预检查失败，请查看上方结果" : "填写完成，请执行预检查")}</p></div>
                  <div>
                  <p className="hint">
                    预检查会验证凭证和安装包，可能访问商店认证接口；不会执行正式上传。
                  </p>
                  <div className="actions">
                    <button
                      disabled={busy || !!active || !!publishIssue}
                      onClick={() =>
                        perform(async () => {
                          const id = await call<string>(
                            "StartPublish",
                            request(true),
                          );
                          setPreflight(id);
                          await refresh();
                        })
                      }
                    >
                      执行预检查
                    </button>
                    <button
                      className="primary"
                      disabled={!ready || busy || !!active}
                      onClick={() =>
                        perform(async () => {
                          if (
                            !await call<boolean>("Confirm",
                              `确认正式发布「${profile.name}」？\n\n将向 ${selected.length} 个账号提交，安装包、包名、版本和资料请以页面“发布前最终核对”为准。\n上架：${release ? new Date(release).toLocaleString() : "商店正常审核后上架"}\n\n不支持定时的商店立即发布。已配置的发布钩子和自定义脚本将执行本地命令。提交完成不代表审核通过。`,
                            )
                          )
                            return;
                          await call("StartPublish", request(false));
                          await showCreatedTask();
                        })
                      }
                    >
                      确认并正式发布
                    </button>
                  </div>
                  </div>
                </footer>
              </>
            )}
          </fieldset>
        )}
        <div hidden={page !== "jobs"}>
          <HistoryWorkspace resetToken={historyRevision} enabled={page === "jobs"} schemas={schemas} busy={busy} active={!!active} perform={perform} refresh={refresh} />
        </div>
        {page === "settings" && (
          <>
          <section className="card settings-card">
            <h3>运行设置</h3>
            <label className="background-setting"><input type="checkbox" checked={closeToTray} disabled={busy} onChange={e => setCloseToTray(e.target.checked)} /><span>关闭窗口后继续后台运行<small>关闭窗口只隐藏到 macOS 菜单栏 / Windows 系统托盘，发布任务和审核监听继续执行。可从托盘恢复窗口或退出软件；托盘不可用时不会隐藏窗口。</small></span></label>
            <label>
              默认任务超时（秒）
              <input
                type="number"
                disabled={busy}
                min={1}
                max={86400}
                value={defaultTimeout}
                onChange={(e) => setDefaultTimeout(Number(e.target.value))}
              />
            </label>
          </section>
          <section className="card settings-card">
            <h3>飞书通知</h3>
            <p className="hint">审核监听首次查到明确状态或状态发生变化时发送卡片，包含商店、包名、版本及驳回原因；状态不变或查询失败时不重复通知。无法关联本次提交时，明确标注为“当前应用状态”。</p>
            <p className="hint">正式发布结束后也会通知提交结果。审核通知失败最多尝试 3 次，提示显示在商店结果列表；不影响提交或审核结果。预检查和演示模式不自动发送。</p>
            <p className="hint">审核通知依赖软件后台运行及该商店的审核监听；退出、关机或睡眠期间不查询，重新运行后继续监听。</p>
            <label>飞书机器人 Webhook 地址<input type="url" autoComplete="off" spellCheck={false} disabled={busy} value={feishuWebhook} placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/…" onChange={e => setFeishuWebhook(e.target.value)} /></label>
            <p className="hint">留空并保存可关闭通知。地址明文保存在本机，不随商店配置导出，请勿公开。此入口不支持签名校验；若设置了关键词，请使用“shengshu”。</p>
            <div className="actions"><button
              className="primary"
              disabled={busy || !Number.isInteger(defaultTimeout) || defaultTimeout < 1 || defaultTimeout > 86400}
              onClick={() =>
                perform(async () => {
                  await call("SaveSettings", { timeout_seconds: defaultTimeout, close_to_tray: closeToTray, feishu_webhook_url: feishuWebhook.trim() });
                  setTimeout(defaultTimeout);
                  setSavedTimeout(defaultTimeout);
                  setSavedCloseToTray(closeToTray);
                  setFeishuWebhook(feishuWebhook.trim());
                  setSavedFeishuWebhook(feishuWebhook.trim());
                  setNotice("设置已保存");
                })
              }
            >
              保存设置
            </button><button disabled={busy || !feishuWebhook.trim()} onClick={() => perform(async () => {
              await call("TestFeishuWebhook", feishuWebhook.trim());
              setNotice("测试卡片已发送，请查看飞书。测试不会保存配置。");
            })}>发送测试卡片</button></div>
          </section>
          <section className="card settings-card">
            <h3>配置导入与导出</h3>
            <p className="hint">JSON 配置包含商店、账号、发布钩子和明文凭证，不含安装包、发布历史或设置。导入仅支持本软件导出的 JSON 文件；仅新增、不覆盖。</p>
            <div className="actions">
              <button disabled={busy || summaries.length === 0} onClick={() => perform(() => exportProfiles([]))}>导出全部配置</button>
              <button disabled={busy || !!active} onClick={() => perform(async () => {
                if (!await call<boolean>("Confirm", "导入 JSON 会新增配置，账号凭证明文保存在本机。发布钩子和自定义脚本可在正式发布时执行本地命令。请仅导入可信文件，是否继续？")) return;
                const count = await call<number>("ImportProfiles");
                if (count > 0) {
                  await refresh();
                  setNotice(`已导入 ${count} 项配置，已有配置未被覆盖。`);
                }
              })}>导入配置</button>
            </div>
          </section>
          <section className="card settings-card">
            <h3>本地数据</h3>
            <code>{dataDir}</code>
            <p className="hint">
              SQLite 中保存账号凭证和历史记录。关闭窗口可继续后台运行；真正退出、电脑关机或睡眠期间不会继续执行任务。
            </p>
          </section>
          <section className="card settings-card"><h3>关于软件</h3><p>shengshu 桌面端 · 本地应用发布工作台</p><p className="hint">支持本地安装包发布、定时上架和审核监听；真正退出后不执行发布或查询。不提供商店资料同步、URL 安装包、vivo 沙箱和 HTTP 请求追踪。</p><button className="danger" disabled={busy} onClick={() => perform(async () => { await call("RequestQuit"); })}>退出软件</button></section>
          </>
        )}
      </main>
    </div>
  );
}
