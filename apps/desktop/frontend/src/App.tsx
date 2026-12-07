import { useEffect, useRef, useState } from "react";
import { call } from "./api";
import logoURL from "../../build/logo.svg";
import "./credential-help.css";
import { CredentialEditor } from "./CredentialEditor";
import { CheckAttempts, PublishPreflight } from "./PublishPreflight";
import { ReleaseSchedule, emptySchedule, releaseDate, scheduleIssue } from "./ReleaseSchedule";
import { HistoryWorkspace } from "./HistoryWorkspace";
import { packageMetadataSummary, requiresPackageName } from "./package-ui";
import { publicationIssue, summaryAccounts, taskState, taskTypes, taskType } from "./ui";
import {
  accepts,
  emptyProfile,
  emptyPackages,
  defaultBindings,
  regionNames,
  regions,
  preflightSubmitted,
  baseStore,
} from "./types";
import type {
  Profile,
  Summary,
  Schema,
  PackageInfo,
  Request,
  Job,
  Region,
  Channel,
} from "./types";

const defaultReleaseNotes: Record<Region, string> = {
  domestic: "优化部分细节,提升用户体验。",
  overseas: "User experience improves and bug fixes.",
};

type Page = "profiles" | "publish" | "jobs" | "settings";
export default function App() {
  const [page, setPage] = useState<Page>("publish");
  const [schemas, setSchemas] = useState<Schema[]>([]);
  const [summaries, setSummaries] = useState<Summary[]>([]);
  const [jobs, setJobs] = useState<Job[]>([]);
  const [profile, setProfile] = useState<Profile | null>(null);
  const [publishProfile, setPublishProfile] = useState<Profile | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [notes, setNotes] = useState(defaultReleaseNotes);
  const [selected, setSelected] = useState<string[]>([]);
  const [packages, setPackages] = useState(emptyPackages);
  const [bindings, setBindings] = useState<Record<string, Region>>({});
  const [preflight, setPreflight] = useState("");
  const [preflightOpen, setPreflightOpen] = useState(false);
  const preflightButton = useRef<HTMLButtonElement>(null);
  const [info, setInfo] = useState<Partial<Record<Region, PackageInfo>>>({});
  const [dataDir, setDataDir] = useState("");
  const [demo, setDemo] = useState(false);
  const [schedule, setSchedule] = useState(emptySchedule);
  const release = releaseDate(schedule);
  const [diagnosticPackage, setDiagnosticPackage] = useState("");
  const [dirty, setDirty] = useState(false);
  const [diagnoses, setDiagnoses] = useState<Record<string, string>>({});
  const [expandedAccounts, setExpandedAccounts] = useState<Record<string, boolean>>({});
  const [historyRevision, setHistoryRevision] = useState(0);
  const [savedTimeout, setSavedTimeout] = useState(600);
  const [closeToTray, setCloseToTray] = useState(true);
  const [feishuWebhook, setFeishuWebhook] = useState("");
  const [savedFeishuWebhook, setSavedFeishuWebhook] = useState("");
  const trackedJobs = useRef<string[]>([]);
  trackedJobs.current = [preflight, ...Object.values(diagnoses)].filter(Boolean);
  const workspaceRefresh = useRef(0);
  const attemptedDefaultProfile = useRef<string | undefined>(undefined);
  const firstProfileID = summaries[0]?.id;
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
      setSavedTimeout(settings.timeout_seconds);
      setCloseToTray(settings.close_to_tray ?? true);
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
    if (page !== "publish" || publishProfile || !firstProfileID) {
      attemptedDefaultProfile.current = undefined;
      return;
    }
    if (busy || attemptedDefaultProfile.current === firstProfileID) return;

    attemptedDefaultProfile.current = firstProfileID;
    void perform(() => selectPublishProfile(firstProfileID));
  }, [page, publishProfile, firstProfileID, busy]);

  async function navigate(next: Page, force = false) {
    if (!force && !await mayLeave()) return;
    setDiagnosticPackage("");
    setProfile(null);
    setExpandedAccounts({});
    setPreflightOpen(false);
    setPage(next);
    setError("");
    setNotice("");
    setDirty(false);
    setDiagnoses({});
    setFeishuWebhook(savedFeishuWebhook);
  }
  async function mayLeave() {
    const webhookEdited = page === "settings" && webhookChanged;
    return (!dirty && !webhookEdited) || await call<boolean>("Confirm", webhookEdited ? "Webhook 地址尚未保存，离开将丢弃修改。是否继续？" : "有未保存的配置修改，离开将丢弃这些修改。是否继续？");
  }
  async function showCreatedTask() {
    // Only task creation resets history; ordinary navigation keeps its filters.
    resetPublishDraft(null);
    setHistoryRevision(v => v + 1);
    await navigate("jobs", true);
    await refresh();
  }
  function update(p: Profile) {
    setProfile(p);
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
    setDirty(true);
    setExpandedAccounts(old => ({ ...old, [name]: true }));
  }
  async function exportProfiles(ids: string[]) {
    if (!await call<boolean>("Confirm", "导出文件包含明文密钥、私钥和账号凭证，请妥善保管，不要公开分享。是否继续导出已保存的配置？")) return;
    const path = await call<string>("ExportProfiles", ids);
    if (path) setNotice(`配置已导出：${path}`);
  }
  function resetPublishDraft(next: Profile | null) {
    setPublishProfile(next);
    setSelected(next?.channels.map(c => c.store) || []);
    setBindings(defaultBindings(next?.channels || []));
    setPackages(emptyPackages());
    setInfo({});
    setNotes(defaultReleaseNotes);
    setSchedule(emptySchedule);
    setPreflight("");
  }
  async function selectPublishProfile(id: string) {
    if (!id || publishProfile?.id === id) return;
    const hasDraft = regions.some(r => packages[r].path || notes[r] !== defaultReleaseNotes[r]) || schedule.enabled;
    if (hasDraft && !await call<boolean>("Confirm", "切换商店配置会清空当前发布草稿，是否继续？")) return;
    resetPublishDraft(await call<Profile>("PublishProfile", id));
  }
  async function saveAccountProfile(edited: Profile) {
    const id = await call<string>("SaveProfile", edited);
    if (publishProfile?.id === id) {
      const channels = edited.channels.map(({store, account}) => ({store, account, credentials: {}}));
      const names = new Set(channels.map(c => c.store));
      setPublishProfile({id, name: edited.name, channels});
      setSelected(selected.filter(store => names.has(store)));
      setBindings({...defaultBindings(channels), ...Object.fromEntries(Object.entries(bindings).filter(([store]) => names.has(store)))});
      setPreflight("");
    }
    return id;
  }
  async function choose(region: Region) {
    const path = await call<string>("ChoosePackage");
    if (!path || !publishProfile) return;
    const p = structuredClone(packages);
    const metadata = await call<PackageInfo>("ParsePackage", path);
    setInfo((old) => ({ ...old, [region]: metadata }));
    p[region] = { path, package_name: metadata.info.package };
    setSelected(old => old.filter(store => {
      if (bindings[store] !== region) return true;
      const schema = schemaFor(store);
      return !!schema && accepts(schema, metadata.kind);
    }));
    setPackages(p);
    setPreflight("");
  }
  function request(dry: boolean): Request {
    const issue = scheduleIssue(schedule);
    if (issue) throw new Error(issue);
    return {
      profile_id: publishProfile!.id,
      packages,
      bindings,
      stores: selected,
      notes: notes[usedRegions[0] ?? "domestic"],
      overseas_notes: usedRegions.length > 1 ? notes.overseas : undefined,
      timeout_seconds: savedTimeout,
      dry_run: dry,
      preflight_id: dry ? "" : preflight,
      release_time: release?.toISOString() || "",
    };
  }
  const pre = jobs.find((j) => j.id === preflight);
  const ready = pre?.state === "succeeded" && !preflightSubmitted(pre.id, jobs);
  const preflightRunning = pre?.state === "running" || (!!preflight && !pre);
  const active = jobs.find((j) => j.kind !== "audit" && j.state === "running");
  const schemaFor = (name: string) => schemas.find((s) => s.name === baseStore(name));
  const label = (name: string) => schemaFor(name)?.label || name;
  const usedRegions = regions.filter(region => selected.some(store => bindings[store] === region));
  const storesRequiringNotes = selected.filter(store => schemaFor(store)?.requires_release_notes);
  const missingNotes = [...new Set(storesRequiringNotes.filter(store => !notes[bindings[store]]?.trim()).map(label))];
  const unsupportedScheduleStores = [...new Set(selected
    .filter(name => baseStore(name) !== "googleplay" && !schemaFor(name)?.scheduled)
    .map(label))];
  const unsupportedScheduleNotice = unsupportedScheduleStores.length
    ? `${unsupportedScheduleStores.join("、")} 不支持定时，将立即发布。` : "";
  const googlePlayPublishingNotice = selected.some(name => baseStore(name) === "googleplay")
    ? "Google Play 将根据发布概览的配置发布。" : "";
  const publishIssue = publicationIssue(selected, bindings, packages, savedTimeout, missingNotes) || scheduleIssue(schedule);
  const activeIssue = active ? "已有任务正在执行，请等待完成" : "";
  const preflightAction = ready ? "查看预检查结果" : preflightRunning ? "查看预检查进度"
    : pre ? "重新预检查" : "执行预检查";
  const usedPackages = new Set(selected.map(store => packages[bindings[store]]?.path).filter(Boolean));
  const webhookChanged = feishuWebhook !== savedFeishuWebhook;

  function openPreflight() {
    setError("");
    setPreflightOpen(true);
    if (ready || preflightRunning) return;
    setPreflight("");
    void perform(async () => {
      setPreflight(await call<string>("StartPublish", request(true)));
    });
  }

  function dismissPreflight() {
    // A rejected submission can require a fresh check even if the form did not change.
    if (ready && error) setPreflight("");
    setError("");
    setPreflightOpen(false);
  }
  function packageGroups(channels: Channel[]) {
    const initialBindings = defaultBindings(channels);
    const unassigned = channels.filter(channel => !bindings[channel.store]);

    function accountRow(channel: Channel) {
      const { store } = channel;
      const storeLabel = label(store);
      const account = channel.account || store;
      const region = bindings[store];
      const kind = region ? info[region]?.kind : undefined;
      const schema = schemaFor(store);
      const compatible = !kind || (!!schema && accepts(schema, kind));
      const checked = selected.includes(store);

      return <div className="package-account-row" key={store}>
        <label>
          <input type="checkbox" aria-label={`选择发布账号 ${storeLabel} · ${account}`}
            checked={checked} disabled={!compatible && !checked} onChange={e => {
              const enabled = e.target.checked;
              setSelected(old => enabled ? [...old, store] : old.filter(name => name !== store));
              setPreflight("");
            }} />
          <strong>{storeLabel}</strong>
          {account !== storeLabel && <small title={account}>{account}</small>}
        </label>
        {!compatible && <small className="field-error">包类型不支持</small>}
        {!initialBindings[store] && <select aria-label={`${storeLabel} · ${account} 使用的安装包`}
          value={region || ""} onChange={e => {
            const next = e.target.value as Region;
            setBindings(old => ({ ...old, [store]: next }));
            const nextKind = info[next]?.kind;
            if (nextKind && (!schema || !accepts(schema, nextKind))) {
              setSelected(old => old.filter(name => name !== store));
            }
            setPreflight("");
          }}>
          <option value="" disabled>选择安装包</option>
          {regions.map(r => <option key={r} value={r}>{regionNames[r]}</option>)}
        </select>}
      </div>;
    }

    return <>
      <div className="grid package-grid">
        {regions.map(region => {
          const metadata = info[region];
          const summary = metadata ? packageMetadataSummary(metadata) : "";
          const packagePath = packages[region].path;
          const group = channels.filter(channel => bindings[channel.store] === region);
          return (
            <section className="card package-group" key={region} aria-labelledby={`package-heading-${region}`}>
              <div className="package-group-header">
                <h3 id={`package-heading-${region}`}>{regionNames[region]}</h3>
                <span className="hint">{group.length} 个账号</span>
              </div>
              <div className="package-group-body">
                <div className="package-file">
                  <div className="package-file-info">
                    {packagePath
                      ? <strong className="package-filename" title={packagePath}>{packagePath.split(/[\\/]/).pop()}</strong>
                      : <span className="hint">选择本地 APK / AAB / APP / HAP</span>}
                    {summary && <p className="hint package-metadata" title={summary}>{summary}</p>}
                  </div>
                  <button onClick={() => perform(() => choose(region))}>{packagePath ? "更换文件" : "选择文件"}</button>
                </div>
                {requiresPackageName(metadata) && <label className="package-manual-name">
                  包名（AAB 解析失败，请手动填写）
                  <input
                    value={packages[region].package_name}
                    placeholder="com.example.app"
                    onChange={e => {
                      const packageName = e.target.value;
                      setPackages(old => ({ ...old, [region]: { ...old[region], package_name: packageName } }));
                      setPreflight("");
                    }}
                  />
                </label>}
                {metadata?.metadata_warning && <p className="field-error" role="status">{metadata.metadata_warning}</p>}
                <div className="package-accounts">
                  {group.length > 0 ? <>
                    <h4>发布到</h4>
                    {group.map(accountRow)}
                  </> : <p className="hint">此分组没有商店账号</p>}
                </div>
              </div>
            </section>
          );
        })}
      </div>
      {unassigned.length > 0 && <section className="card package-unassigned">
        <h3>未分组账号</h3>
        {unassigned.map(accountRow)}
      </section>}
    </>;
  }
  function checkResult(job: Job) {
    return (
      <section className="card">
        <div className="row">
          <h3>{taskTypes[taskType(job)]}</h3>
          <span className={`status ${job.state}`}>{taskState(job)}</span>
        </div>
        {job.error && <p className="error">{job.error}</p>}
        <CheckAttempts attempts={job.attempts} label={label} />
        {job.state === "running" && (
          <button disabled={busy || job.cancelling} onClick={() => perform(async () => {
            await call("CancelPublish", job.id);
            await refresh();
          })}>取消任务</button>
        )}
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
        <nav aria-label="工作台导航">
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
              aria-current={page === key ? "page" : undefined}
              onClick={() => {
                if (page === key) return;
                return perform(() => navigate(key));
              }}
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
      <main className={page === "publish" ? "publish-page" : undefined}>
        <header>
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
          <div className="page-header-actions">
            {page === "publish" && summaries.length > 0 && <>
              <div className="publish-profile-select">
                <select aria-label="商店配置" disabled={busy} value={publishProfile?.id || ""} onChange={e => {
                  const id = e.target.value;
                  return perform(() => selectPublishProfile(id));
                }}>
                  <option disabled value="">选择商店配置</option>
                  {summaries.map(profile => <option key={profile.id} value={profile.id}>{profile.name}</option>)}
                </select>
              </div>
            </>}
            {active && (
              <button disabled={busy} onClick={() => perform(() => navigate("jobs"))}>
                查看正在执行的任务 →
              </button>
            )}
          </div>
        </header>
        {demo && <div className="notice demo-banner"><strong>演示模式 · 不会真实上传</strong><details><summary>演示说明</summary><p>使用独立测试数据库，发布、诊断、审核均为模拟。测试 APK 位于 {dataDir}/演示安装包；失败账号把 DEMO_FAIL 改成 DEMO_OK 后可重试成功。审核每 5 秒查询，华为模拟通过、小米模拟驳回，Google Play 按本次提交的轨道和版本号模拟审核。</p></details></div>}
        {error && !preflightOpen && (
          <div role="alert" className="error banner">
            {error}
            <button onClick={() => setError("")}>关闭</button>
          </div>
        )}
        {notice && <div role="status" className="notice banner">{notice}</div>}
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
                  <button disabled={busy} onClick={() => perform(async () => setProfile(await call<Profile>("EditProfile", p.id)))}>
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
                          if (publishProfile?.id === p.id) resetPublishDraft(null);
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
              <div><h3>商店与账号 <span className="tag">{profile.channels.length} 个账号</span></h3><p className="hint">点击商店添加账号，点击已选商店展开该商店的账号凭证。</p></div>
            </div>
            <div className="profile-store-picker" role="group" aria-label="选择要添加的商店">
              {schemas.filter(s => s.name !== "script").map(s => {
                const accounts = profile.channels.filter(c => baseStore(c.store) === s.name);
                const chosen = accounts.length > 0;
                return <button key={s.name} className={chosen ? "is-selected" : ""} aria-expanded={chosen ? accounts.every(c => !!expandedAccounts[c.store]) : undefined} aria-label={chosen ? `${s.label}（已选中）` : `添加${s.label}`} aria-controls={chosen ? accounts.map(c => `profile-account-${c.store}`).join(" ") : undefined} onClick={() => addChannel(s.name)}><strong>{s.label}</strong><span aria-hidden="true">{chosen ? "✓" : "＋"}</span></button>;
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
                    onClick={() => {
                      update({ ...profile, channels: profile.channels.filter(channel => channel.store !== c.store) });
                      setDiagnoses(old => {
                        const next = { ...old };
                        delete next[c.store];
                        return next;
                      });
                    }}
                  >
                    移除账号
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
                      const id = await saveAccountProfile(profile);
                      setProfile({ ...profile, id }); setDirty(false);
                      const task = await call<string>("DiagnosePackage", id, c.store, diagnosticPackage.trim());
                      setDiagnoses(old => ({ ...old, [c.store]: task }));
                      await refresh();
                    })
                  }
                >
                  保存并诊断凭证
                </button>
                {diagnoses[c.store] && jobs.find(j => j.id === diagnoses[c.store]) && <div className="diagnostic-result">{checkResult(jobs.find(j => j.id === diagnoses[c.store])!)}</div>}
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
                    await saveAccountProfile(profile);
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
        {(page === "publish" || publishProfile) && (
          <div className="publish-form" hidden={page !== "publish"}>
            <fieldset className="workspace-form" disabled={busy}>
              {!summaries.length && <section className="card row">
                <h3>选择商店配置</h3>
                <button className="primary" onClick={() => perform(async () => {
                  await navigate("profiles");
                  setProfile(emptyProfile());
                  setDirty(false);
                })}>＋ 创建配置</button>
              </section>}
              {publishProfile && (
                <>
                  {packageGroups(publishProfile.channels)}
                  {usedRegions.length > 0 && <section className="card">
                    {usedRegions.map(region => {
                      const id = `publish-notes-${region}`;
                      const required = [...new Set(storesRequiringNotes.filter(store => bindings[store] === region).map(label))];
                      const requirements = required.map(store => `${store} 必填`);
                      if (selected.some(store => bindings[store] === region && baseStore(store) === "xiaomi")) {
                        requirements.push("小米更新版本时必填");
                      }
                      const title = region === "domestic" ? "国内更新说明" : "海外更新说明";
                      return <div className="release-notes-field" key={region}>
                        <h3 className="release-notes-heading">
                          <label htmlFor={id}>{title}</label>
                          {requirements.length > 0 && <small id={`${id}-requirements`}>{requirements.join("，")}</small>}
                        </h3>
                        <textarea
                          id={id}
                          aria-describedby={requirements.length ? `${id}-requirements` : undefined}
                          rows={2}
                          required={required.length > 0}
                          placeholder="描述此次版本更新内容"
                          value={notes[region]}
                          onChange={e => {
                            const text = e.target.value;
                            setNotes(current => ({ ...current, [region]: text }));
                            setPreflight("");
                          }}
                        />
                      </div>;
                    })}
                  </section>}
                  <ReleaseSchedule value={schedule} onChange={next => { setSchedule(next); setPreflight(""); }}
                    channelNotice={unsupportedScheduleNotice + googlePlayPublishingNotice} />
                </>
              )}
            </fieldset>
            {publishProfile && (
              <footer className="publish-footer">
                <div className="publish-summary">
                  <strong>已选 {selected.length} 个账号 · 使用 {usedPackages.size} 个安装包</strong>
                  <p className="hint" role="status">
                    {busy ? "正在处理，请稍候…" : preflightRunning ? "正在执行预检查"
                      : activeIssue || publishIssue || (ready ? "预检查已通过" : "")}
                  </p>
                </div>
                <button
                  ref={preflightButton}
                  type="button"
                  className="primary"
                  aria-haspopup="dialog"
                  disabled={busy || (!ready && !preflightRunning && !!(activeIssue || publishIssue))}
                  onClick={openPreflight}
                >
                  {preflightAction}
                </button>
              </footer>
            )}
          </div>
        )}
        {page === "publish" && preflightOpen && (
          <PublishPreflight
            job={pre}
            ready={ready}
            busy={busy}
            error={error}
            blockedReason={publishIssue || activeIssue}
            metadata={info}
            label={label}
            channelNotice={(schedule.enabled ? unsupportedScheduleNotice : "") + googlePlayPublishingNotice}
            demo={demo}
            returnFocus={preflightButton}
            onDismiss={dismissPreflight}
            onCancel={() => perform(async () => {
              if (pre?.state !== "running" || pre.cancelling) return;
              await call("CancelPublish", pre.id);
              await refresh();
            })}
            onPublish={() => perform(async () => {
              if (!ready || active || publishIssue) return;
              await call("StartPublish", request(false));
              await showCreatedTask();
            })}
          />
        )}
        <div hidden={page !== "jobs"}>
          <HistoryWorkspace resetToken={historyRevision} enabled={page === "jobs"} schemas={schemas} busy={busy} active={!!active} perform={perform} refresh={refresh} />
        </div>
        {page === "settings" && (
          <>
          <div className="card settings-card settings-preferences">
            <section>
              <div className="row">
                <h3>运行设置</h3>
                <button className="danger" disabled={busy} onClick={() => perform(() => call("RequestQuit"))}>退出软件</button>
              </div>
              <label className="background-setting">
                <input type="checkbox" checked={closeToTray} disabled={busy} onChange={e => {
                  const enabled = e.target.checked;
                  return perform(async () => {
                    await call("SetCloseToTray", enabled);
                    setCloseToTray(enabled);
                  });
                }} />
                <span>关闭窗口后继续后台运行<small>关闭窗口后，发布和审核监听继续运行。可从菜单栏或系统托盘重新打开。</small></span>
              </label>
            </section>
            <section>
              <h3>飞书通知</h3>
              <p className="hint">推送发布结果和审核状态变化。留空并保存可关闭通知。</p>
              <div className="settings-webhook-heading">
                <label htmlFor="feishu-webhook">飞书机器人 Webhook 地址</label>
                {webhookChanged && <span className="hint">地址尚未保存</span>}
              </div>
              <div className="settings-webhook">
                <input id="feishu-webhook" type="url" autoComplete="off" spellCheck={false} disabled={busy} value={feishuWebhook} placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/…" onChange={e => setFeishuWebhook(e.target.value)} />
                <button disabled={busy || !feishuWebhook.trim()} onClick={() => perform(async () => {
                  await call("TestFeishuWebhook", feishuWebhook.trim());
                  setNotice("测试卡片已发送，请查看飞书。测试不会保存配置。");
                })}>发送测试卡片</button>
                <button
                  className="primary"
                  disabled={busy || !webhookChanged}
                  onClick={() =>
                    perform(async () => {
                      const url = feishuWebhook.trim();
                      await call("SaveFeishuWebhook", url);
                      setFeishuWebhook(url);
                      setSavedFeishuWebhook(url);
                      setNotice("飞书 Webhook 已保存");
                    })
                  }
                >
                  保存 Webhook
                </button>
              </div>
            </section>
          </div>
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
            <p className="hint">保存账号凭证和任务历史。</p>
          </section>
          </>
        )}
      </main>
    </div>
  );
}
