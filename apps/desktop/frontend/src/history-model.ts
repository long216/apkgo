import { reviewNames } from "./types";
import type { Attempt, Job } from "./types";

export type HistoryCheck = { job_id: string; attempt: Attempt; error?: string };
export type HistoryAccount = { job_id: string; package_name: string; package_kind?: string; attempt: Attempt; retry_check?: HistoryCheck; preflight_id?: string; preflight_only?: boolean };
export type HistorySummary = {
  id: string; profile_id: string; profile_name: string; kind: string; state: string;
  created_at: string; activity_at: string; accounts: HistoryAccount[]; records: number;
  active_id: string; active_kind?: string; cancelling: boolean; preflight_id: string; watching: boolean; attention: boolean;
  warning?: string; persistence_error?: string;
};
export type HistoryPage = { items: HistorySummary[]; total: number; retained?: HistorySummary };
export type HistoryQuery = { profile: string; keyword: string; kind: string; state: string; quick: string; from: string; to: string; offset: number; limit: number; keep_id?: string };
export const emptyHistoryQuery: HistoryQuery = { profile:"", keyword:"", kind:"", state:"", quick:"", from:"", to:"", offset:0, limit:20 };
export function historyState(h: HistorySummary) {
  if (h.cancelling) return "正在取消";
  if (h.active_id) return h.active_kind === "preflight" ? (h.kind === "publish" ? "重试检查中" : "预检查中") : "发布执行中";
  if (h.preflight_id) return "检查通过，待确认";
  if (h.kind === "audit") return ({ queued:"待查询", running:"查询中", succeeded:"查询成功", failed:"查询失败", partial_failed:"部分查询未完成", cancelled:"已停止查询" } as Record<string,string>)[h.state] || h.state;
  if (h.kind === "preflight" && h.state === "succeeded") return "检查通过";
  const label = ({ running:"执行中", succeeded: h.kind === "publish" ? "提交完成" : "已完成", failed:"失败", partial_failed:"部分失败", cancelled:"已取消", interrupted:"已中断" } as Record<string,string>)[h.state] || h.state;
  return h.warning && h.state === "succeeded" ? `${label}（有提示）` : label;
}
export function outcomeCounts(h: HistorySummary) {
  if (h.kind === "audit") return h.watching ? "持续监听中" : "未监听";
  const success = h.accounts.filter(a=>a.attempt.state==="succeeded" && (h.kind!=="publish" || !a.preflight_only)).length;
  const failed = h.accounts.filter(a=>["failed","cancelled","interrupted"].includes(a.attempt.state)).length;
  const parts = [`${h.accounts.length} 个账号`];
  if (success) parts.push(`${h.kind === "publish" ? "已提交" : "检查完成"} ${success}`);
  if (failed) parts.push(`未完成 ${failed}`);
  return parts.join(" · ");
}
export function auditOutcome(a: Attempt) {
  const r = a.review;
  if (r?.state === "unsupported") return "不支持审核查询";
  if (!r || (!r.checked_at && r.state!=="unsupported")) return "尚未查询";
  const value = reviewNames[r.application_state || r.state] || "状态未知";
  if (r.scope === "application") return `当前应用：${value}`;
  return `本次提交：${value}`;
}
export function currentRetryNames(h: HistorySummary) {
  return h.kind === "publish" ? h.accounts.filter(a=>!a.preflight_only && ["failed","cancelled","interrupted"].includes(a.attempt.state)).map(a=>a.attempt.store) : [];
}
export function confirmationJob(jobs: Job[], id: string) { return jobs.find(j=>j.id===id && j.kind==="publish" && j.request.dry_run && j.state==="succeeded"); }
export function historyPhase(phase:string) { return ({auth:"认证",upload:"上传安装包",uploading:"上传安装包",publishing:"提交发布",polling:"等待商店处理",validating:"校验"} as Record<string,string>)[phase] || phase; }

export function historyReasons(row:HistoryAccount) {
  const a=row.attempt,r=a.review,check=row.retry_check;
  const reasons:string[]=[];
  if(a.error)reasons.push(`提交 / 检查：${a.error}`);
  if(check?.attempt.error || check?.error)reasons.push(`重试预检查：${check.attempt.error || check.error}`);
  if(r?.error)reasons.push(`审核查询：${r.error}`);
  if(r?.notification_error)reasons.push(r.notification_error);
  if(r?.scope==="submission" && r.state==="rejected" && r.detail)reasons.push(`本次审核驳回：${r.detail}`);
  if(r?.application_state==="rejected" && r.application_detail)reasons.push(`当前应用驳回：${r.application_detail}`);
  reasons.push(...(a.hook_warnings || []));
  return [...new Set(reasons)];
}
