import { describe,expect,it } from "vitest";
import { auditOutcome, currentRetryNames, historyState, historyReasons, outcomeCounts } from "./history-model";
import type { HistoryAccount, HistorySummary } from "./history-model";
import type { Attempt } from "./types";

const summary = {kind:"publish",state:"partial_failed",accounts:[{attempt:{store:"a",state:"succeeded"}},{attempt:{store:"b",state:"succeeded"}},{attempt:{store:"c",state:"failed"}}]} as HistorySummary;
describe("历史显示语义",()=>{
  it("审核通知失败独立展示，不覆盖审核状态或查询错误",()=>{
    const row={attempt:{review:{scope:"submission",state:"approved",error:"",notification_error:"审核状态飞书通知失败；将自动重试"}}} as HistoryAccount;
    expect(historyReasons(row)).toEqual(["审核状态飞书通知失败；将自动重试"]);
    expect(auditOutcome({...row.attempt,review:{...row.attempt.review!,checked_at:"today"}})).toBe("本次提交：审核通过");
  });
  it("待确认不覆盖原提交计数，重试只选择当前失败账号",()=>{
    expect(outcomeCounts(summary)).toBe("3 个账号 · 已提交 2 · 未完成 1");
    expect(currentRetryNames(summary)).toEqual(["c"]);
    expect(historyState({...summary,preflight_id:"pre"})).toBe("检查通过，待确认");
    expect(historyState({...summary,cancelling:true})).toBe("正在取消");
  });
  it("审核执行和应用审核状态是不同维度",()=>{
    expect(historyState({...summary,kind:"audit",state:"queued"})).toBe("待查询");
    expect(historyState({...summary,kind:"audit",state:"succeeded"})).toBe("查询成功");
    expect(auditOutcome({review:{scope:"application",checked_at:"today",state:"unknown",application_state:"approved"}} as Attempt)).toBe("当前应用：审核通过");
    expect(auditOutcome({review:{scope:"submission",checked_at:"today",state:"approved"}} as Attempt)).toBe("本次提交：审核通过");
    expect(auditOutcome({review:{state:"pending"}} as Attempt)).toBe("尚未查询");
    expect(auditOutcome({review:{state:"unsupported"}} as Attempt)).toBe("不支持审核查询");
  });
  it("只有已归属本次提交的驳回原因才标记本次审核",()=>{
    const row={attempt:{review:{scope:"application",state:"rejected",detail:"按包名查询当前应用状态，不关联某次提交。",application_state:"rejected",application_detail:"隐私政策不完整"}}} as HistoryAccount;
    expect(historyReasons(row)).toEqual(["当前应用驳回：隐私政策不完整"]);
    expect(historyReasons({...row,attempt:{...row.attempt,review:{...row.attempt.review!,scope:"submission",application_state:"",detail:"本次版本缺少说明"}}})).toEqual(["本次审核驳回：本次版本缺少说明"]);
    expect(historyReasons({...row,attempt:{...row.attempt,review:{...row.attempt.review!,scope:undefined,application_state:""}}})).toEqual([]);
  });
});
