import { useEffect, useRef, useState } from "react";
import { call } from "./api";
import { baseStore, wasUnsupportedPlayReview } from "./types";
import { AuditActions } from "./AuditActions";
import type { Job, Schema } from "./types";
import { notesForRegion, releaseNotesEntries, taskTypes } from "./ui";
import { auditOutcome, confirmationJob, currentRetryNames, emptyHistoryQuery, historyState, historyPhase, historyReasons, outcomeCounts } from "./history-model";
import type { HistoryPage, HistoryQuery, HistorySummary } from "./history-model";
import { packageVersion } from "./package-ui";

export function HistoryWorkspace({ enabled, schemas, busy, active, perform, refresh, resetToken = 0 }: {
  enabled: boolean; schemas: Schema[]; busy: boolean; active: boolean;
  perform: (fn:()=>Promise<void>)=>Promise<void>; refresh:()=>Promise<void>;
  resetToken?:number;
}) {
  const [query,setQuery]=useState<HistoryQuery>(emptyHistoryQuery);
  const [page,setPage]=useState<HistoryPage>({items:[],total:0});
  const [open,setOpen]=useState("");
  const [records,setRecords]=useState<Job[]>([]);
  const [detailsLoading,setDetailsLoading]=useState(false);
  const [loading,setLoading]=useState(false);
  const [error,setError]=useState("");
  const [version,setVersion]=useState(0);
  const pageRequest=useRef(0), detailRequest=useRef(0);
  const update=(change:Partial<HistoryQuery>)=>setQuery(old=>({...old,...change,offset:0,keep_id:undefined}));
  useEffect(()=>{setQuery(emptyHistoryQuery);setVersion(v=>v+1);},[resetToken]);
  useEffect(()=>{
    if (!enabled) return;
    let timer:number|undefined;
    const off=window.runtime?.EventsOn("job.changed",()=>{ if(timer!==undefined)window.clearTimeout(timer); timer=window.setTimeout(()=>setVersion(v=>v+1),250); });
    const offProgress=window.runtime?.EventsOn("job.progress",(ev:{job_id:string;store:string;phase:string;bytes:number;total:number})=>{
      const updateProgress=(h:HistorySummary)=>({...h,accounts:h.accounts.map(a=>{
        if(a.attempt.store!==ev.store)return a;
        const progress={phase:ev.phase,bytes:ev.bytes,total:ev.total};
        if(a.retry_check?.job_id===ev.job_id)return {...a,retry_check:{...a.retry_check,attempt:{...a.retry_check.attempt,...progress}}};
        return a.job_id===ev.job_id?{...a,attempt:{...a.attempt,...progress}}:a;
      })});
      setPage(old=>({...old,items:old.items.map(updateProgress),retained:old.retained?updateProgress(old.retained):undefined}));
    });
    const fallback=window.setInterval(()=>setVersion(v=>v+1),10000);
    return()=>{ off?.();offProgress?.();window.clearInterval(fallback);if(timer!==undefined)window.clearTimeout(timer); };
  },[enabled]);
  useEffect(()=>{
    if (!enabled) return;
    const seq=++pageRequest.current;
    setLoading(true);
    call<HistoryPage>("QueryHistory",query).then(result=>{
      if(seq!==pageRequest.current)return;
      if(query.offset>0 && query.offset>=result.total){setQuery(old=>({...old,offset:Math.max(0,Math.ceil(result.total/old.limit)-1)*old.limit}));return;}
      setPage(result);setError("");
    }).catch(e=>{if(seq===pageRequest.current)setError(String(e));}).finally(()=>{if(seq===pageRequest.current)setLoading(false);});
    return()=>{pageRequest.current++;};
  },[enabled,query,version]);
  useEffect(()=>{
    if (!open || !enabled) return;
    const seq=++detailRequest.current;
    setDetailsLoading(true);
    call<Job[]>("HistoryDetails",open).then(result=>{if(seq===detailRequest.current){setRecords(result);setError("");}}).catch(e=>{if(seq===detailRequest.current)setError(String(e));}).finally(()=>{if(seq===detailRequest.current)setDetailsLoading(false);});
    return()=>{detailRequest.current++;};
  },[enabled,open,version]);
  const label=(store:string)=>schemas.find(s=>s.name===baseStore(store))?.label || store;
  const run=async(fn:()=>Promise<void>)=>perform(async()=>{await fn();await refresh();setVersion(v=>v+1);});
  async function retry(h:HistorySummary,names:string[]) {
    await call("RetryHistory",h.id,names);
    setQuery(old=>({...old,keep_id:h.id}));
  }
  async function confirm(h:HistorySummary,store:string,preflightID:string) {
    // Load fresh full parameters before displaying the native confirmation.
    const latest=await call<Job[]>("HistoryDetails",h.id);
    const pre=confirmationJob(latest,preflightID);
    if(!pre)throw new Error("预检查状态已改变，请刷新记录");
    if(!pre.request.stores.includes(store))throw new Error("此账号不在预检查范围内，请刷新记录");
    if(pre.request.listing)throw new Error("此预检查含旧版商店资料，请在新建任务中重新预检查");
    const region=pre.request.bindings[store];
    const pkg=pre.request.packages?.[region];
    if(!await call<boolean>("Confirm",`确认正式提交「${pre.profile_name}」的此账号？\n\n${label(store)} · ${store}\n${pkg?.package_name || ""}\n${pkg?.path || ""}\n更新说明：${notesForRegion(pre.request,region)}\n上架：${pre.request.release_time?new Date(pre.request.release_time).toLocaleString():"正常审核后上架"}\n\n仅提交此账号。将重新检查安装包和凭证。发布钩子及自定义脚本会执行本地命令；提交完成不代表审核通过。`))return;
    await call("StartPublish",{...pre.request,stores:[store],dry_run:false,preflight_id:pre.id});
    setQuery(old=>({...old,keep_id:h.id}));
  }
  return <section className="history-workspace">
    <div className="history-controls">
    <div className="history-quick" role="group" aria-label="任务快捷筛选">
      {([['','全部'],['active','执行中'],['confirm','待确认'],['attention','需处理'],['watching','监听中'],['other','其他记录']] as const).map(([key,title])=>{
        const selected=key==="other"?query.kind==="other":query.kind!=="other" && query.quick===key;
        return <button key={key} aria-pressed={selected} className={selected?"current":""} onClick={()=>update({quick:key==="other"?"":key,kind:key==="other"?"other":""})}>{title}</button>;
      })}
    </div>
    <button className="text-button" disabled={loading} onClick={()=>setVersion(v=>v+1)}>{loading?"更新中…":"刷新"}</button>
    </div>
    {error && <p className="error" role="alert">{error}</p>}
    {[...(page.retained?[page.retained]:[]),...page.items].map(h=>{
      const expanded=h.id===open;
      const retryNames=currentRetryNames(h);
      return <section className={`history-group${expanded?" is-open":""}`} key={h.id}>
        <button className="history-summary-button" aria-expanded={expanded} onClick={()=>{setOpen(expanded?"":h.id);setRecords([]);}}>
          <div><div className="history-title"><strong>{h.profile_name || "历史配置"}</strong><span className="tag">{taskTypes[h.kind] || h.kind}</span></div>
            <p className="history-packages">{[...new Set(h.accounts.map(a=>`${a.package_name || "未指定包名"}${a.attempt.submitted_version_name || a.attempt.submitted_version_code?` · ${packageVersion(a.attempt.submitted_version_name,a.attempt.submitted_version_code)}`:""}`))].join(" / ")}</p>
            <p className="hint">{new Date(h.created_at).toLocaleString()} · {outcomeCounts(h)}{h.activity_at!==h.created_at && ` · 最近活动 ${new Date(h.activity_at).toLocaleString()}`}</p>
          </div><span className={`status ${h.state}`}>{historyState(h)}</span><span className="expand-label">{expanded?"收起 ↑":"详情 ↓"}</span>
        </button>
        {expanded && <div className="history-details">
          {page.retained?.id===h.id && <p className="hint">当前操作的任务已不在本页筛选结果中，暂时保留显示；切换筛选或分页后恢复正常列表。</p>}
          {h.warning && <p className="history-warning" role={h.persistence_error?"alert":undefined}>{h.warning}</p>}
          <div className="history-detail-actions">
            <strong>商店当前结果</strong>
            {h.active_id && <button disabled={busy || h.cancelling} onClick={()=>run(async()=>{await call("CancelPublish",h.active_id);})}>{h.cancelling?"正在取消":"取消任务"}</button>}
          </div>
          <div className="table-scroll" tabIndex={0} role="region" aria-label="各商店任务结果"><table className="history-results"><thead><tr><th>商店 / 账号</th><th>包名 / 版本</th><th>{h.kind==="audit"?"查询执行":"提交 / 检查"}</th><th>审核与操作</th></tr></thead><tbody>{h.accounts.map(row=>{
            const a=row.attempt,r=a.review;
            const preflightID=row.preflight_id;
            const checkOnly=row.preflight_only || h.kind==="preflight";
            const published=h.kind==="publish" && !checkOnly && a.state==="succeeded";
            const check=row.retry_check?.attempt,reasons=historyReasons(row);
            const stopped=!!r && !r.checking && !r.pending && !r.watching && !r.checked_at;
            const queryState=stopped?"已停止查询":r?.checking?"查询中":r?.pending || !r?.checked_at?"待查询":r?.error?"查询失败":"查询成功";
            const stateClass=h.kind==="audit"?(stopped?"cancelled":r?.checking?"running":r?.pending || !r?.checked_at?"queued":r?.error?"failed":"succeeded"):a.state;
            return <tr key={a.store} className={a.state==="failed" || reasons.length?"needs-attention":""}>
              <td><div className="history-account-cell"><div><strong>{label(a.store)}</strong><small>{a.account || a.store}</small></div></div></td>
              <td>{row.package_name}<small>{h.kind==="audit"?"按包名查询，不需要安装包":`${a.region==="overseas"?"海外包":"国内包"} · ${packageVersion(a.submitted_version_name,a.submitted_version_code)}`}</small>{a.track && <small>提交轨道 {a.track}</small>}</td>
              <td><span className={`status ${stateClass}`}>{h.kind==="audit"?queryState:a.state==="succeeded"?(!checkOnly && h.kind==="publish"?"提交完成":preflightID?"检查通过，待提交":"检查完成"):({failed:"失败",running:"执行中",queued:"等待",cancelled:"已取消",interrupted:"已中断"} as Record<string,string>)[a.state] || a.state}</span>
                {a.phase && <small>{historyPhase(a.phase)}</small>}{a.total>0 && a.state==="running" && <><progress aria-label={`${a.store} 上传进度`} value={a.bytes} max={a.total}/><small>{Math.min(100,Math.round(a.bytes/a.total*100))}%{a.bytes>=a.total?" · 等待商店响应，尚未确认提交成功":""}</small></>}
                {check && <div className="history-retry-check"><small><strong>重试预检查</strong> · {({succeeded:"检查通过",failed:"检查失败",running:"检查中",queued:"等待检查",cancelled:"已取消",interrupted:"已中断"} as Record<string,string>)[check.state] || check.state}</small>
                  {check.state==="running" && check.phase && <small>{historyPhase(check.phase)}</small>}
                  {check.state==="running" && check.total>0 && <progress aria-label={`${a.store} 重试预检查进度`} value={check.bytes} max={check.total}/>}
                </div>}
              </td>
              <td className="history-audit-cell">
                {r ? <>
                  <span>{wasUnsupportedPlayReview(a,published) ? "可重新查询" : auditOutcome(a)}</span>
                  <small>{r.checking ? "正在查询" : r.pending ? "等待刷新" : r.watching ? "监听中" : "未监听"}
                    {r.checked_at && ` · ${new Date(r.checked_at).toLocaleString()}`}</small>
                </> : published && <span className="hint">尚未查询</span>}
                {!!reasons.length && <div className="history-reasons">{reasons.map(reason=><small className="field-error" key={reason}>{reason}</small>)}</div>}
                <AuditActions key={row.job_id} jobID={row.job_id} attempt={a} published={published} busy={busy} run={run} />
                {preflightID ? <div className="actions"><button className="primary" disabled={busy || active || !!h.active_id} aria-label={`提交 ${label(a.store)} · ${a.account || a.store}`} onClick={()=>run(()=>confirm(h,a.store,preflightID))}>提交</button></div> : h.kind==="publish" && retryNames.includes(a.store) && <div className="actions"><button disabled={busy || active || !!h.active_id} aria-label={`重试 ${label(a.store)} · ${a.account || a.store}`} title="仅重试此账号，先预检查，再确认提交" onClick={()=>run(()=>retry(h,[a.store]))}>重试</button></div>}
              </td>
            </tr>;
          })}</tbody></table></div>
          {detailsLoading && !records.length && <p className="hint">正在加载任务参数…</p>}
          {!!records.length && (() => {
            const original = [...records].reverse().find(j => j.kind === "publish" && !j.request.dry_run) || records[records.length - 1];
            const { request } = original;
            const packages = Object.entries(request.packages || {});
            const notes = releaseNotesEntries(request);
            const releaseTime = original.kind === "publish" ? request.release_time : undefined;
            if (!packages.length && !notes.length && !releaseTime && !request.listing && !original.listing_result) return null;
            return <details className="history-parameters">
              <summary>查看任务参数</summary>
              <div>
                {packages.map(([region, p]) => <p key={region}><strong>{region === "domestic" ? "国内包" : "海外包"}</strong> · {p?.package_name}<small className="file-path">{p?.path || "无安装包"}</small></p>)}
                {notes.map(({ label, text }) => <div key={label}><h4>{label}</h4><pre>{text}</pre></div>)}
                {releaseTime && <p className="hint">定时上架 {new Date(releaseTime).toLocaleString()}</p>}
                {request.listing && <details><summary>随版本提交的资料 JSON</summary><pre>{JSON.stringify(request.listing, null, 2)}</pre></details>}
                {original.listing_result && <details><summary>历史资料读取结果</summary><pre>{JSON.stringify(original.listing_result, null, 2)}</pre></details>}
              </div>
            </details>;
          })()}
        </div>}
      </section>;
    })}
    {!loading && !error && !page.items.length && !page.retained && <div className="empty">没有符合条件的任务。</div>}
    {(page.total > query.limit || query.offset > 0) && <div className="history-pagination"><button disabled={loading || query.offset===0} onClick={()=>setQuery(old=>({...old,offset:Math.max(0,old.offset-old.limit),keep_id:undefined}))}>上一页</button><span>{Math.floor(query.offset/query.limit)+1} / {Math.max(1,Math.ceil(page.total/query.limit))}</span><button disabled={loading || query.offset+query.limit>=page.total} onClick={()=>setQuery(old=>({...old,offset:old.offset+old.limit,keep_id:undefined}))}>下一页</button></div>}
  </section>;
}
