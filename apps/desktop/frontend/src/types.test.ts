import { describe, it, expect } from "vitest";
import { accepts, emptyProfile, emptyPackages, defaultBindings, retryable, taskPackageName, preflightSubmitted, canReview, reviewNames, reviewTitle, baseStore, categoryNames } from "./types";
import type { Schema, Attempt, Request, Job, ReviewStatus } from "./types";
describe("包与商店绑定", () => {
  it("国内商店默认国内包，海外商店默认海外包，按实例分别绑定", () => {
    const domestic = ["huawei", "harmony", "honor", "xiaomi", "oppo", "vivo", "meizu", "tencent", "pgyer", "fir", "huawei.company"];
    const overseas = ["googleplay", "samsung", "googleplay.global"];
    const channels = [...domestic, ...overseas, "script", "unknown"].map(store => ({ store, account: "海外备注不影响分类", credentials: {} }));
    const original = structuredClone(channels);
    const bindings = defaultBindings(channels);
    for (const store of domestic) expect(bindings[store]).toBe("domestic");
    for (const store of overseas) expect(bindings[store]).toBe("overseas");
    expect(bindings).not.toHaveProperty("script");
    expect(bindings).not.toHaveProperty("unknown");
    expect(channels).toEqual(original);
    bindings.huawei = "overseas";
    expect(bindings.huawei).toBe("overseas");
    expect(defaultBindings(channels).huawei).toBe("domestic");
    expect(defaultBindings([])).toEqual({});
  });
  it("区分平台与 AAB 能力", () => {
    const s = { platform: "", accepts_aab: false } as Schema;
    expect(accepts(s, "apk")).toBe(true);
    expect(accepts(s, "aab")).toBe(false);
    expect(accepts(s, "harmony")).toBe(false);
    expect(accepts({ ...s, platform: "harmony" }, "harmony")).toBe(true);
    expect(accepts({ ...s, accepts_aab: true }, "aab")).toBe(true);
  });
  it("国内海外包独立编辑", () => {
    const p = emptyPackages();
    p.domestic.package_name = "com.cn";
    p.overseas.package_name = "com.global";
    expect(p.domestic.package_name).toBe("com.cn");
    expect(emptyPackages().domestic.package_name).toBe("");
    expect(emptyProfile()).not.toHaveProperty("packages");
    expect(emptyPackages().domestic).not.toHaveProperty("path64");
  });
  it("只重试失败或中断渠道", () => {
    expect(retryable({ state: "failed" } as Attempt)).toBe(true);
    expect(retryable({ state: "interrupted" } as Attempt)).toBe(true);
    expect(retryable({ state: "succeeded" } as Attempt)).toBe(false);
  });
});
describe("高级能力", () => {
  it("账号实例仍映射到原商店", () => {
    expect(baseStore("huawei.company")).toBe("huawei");
    expect(baseStore("huawei.other")).toBe("huawei");
    expect(baseStore("googleplay")).toBe("googleplay");
  });
  it("独立查询不依赖发布记录，资料任务不提供审核按钮", () => {
    const request = {dry_run: false} as Request;
    expect(canReview({kind: "audit", request} as Job, {state: "succeeded"} as Attempt)).toBe(true);
    expect(canReview({kind: "listing", request} as Job, {state: "succeeded"} as Attempt)).toBe(false);
    expect(categoryNames.already_done).toContain("未重复提交");
    expect(categoryNames.auth_failed).toContain("凭证");
  });
});

describe("任务历史安全展示", () => {
  it("当前应用状态不显示成本次提交通过", () => {
    const r = {scope: "application", state: "unknown", application_state: "approved"} as ReviewStatus;
    expect(reviewTitle(r)).toBe("本次提交：无法确认审核结果");
    expect(reviewTitle(r)).not.toContain("审核通过");
    expect(reviewTitle({...r, scope: "submission", state: "approved"})).toBe("审核状态：审核通过");
    expect(reviewTitle(null)).toBe("审核状态：等待查询");
  });
  it("审核与上传状态分开，只有正式提交成功才能查询", () => {
    const j = {kind: "publish", request: {dry_run: false}} as Job;
    expect(canReview(j, {state: "succeeded"} as Attempt)).toBe(true);
    expect(canReview(j, {state: "failed"} as Attempt)).toBe(false);
    expect(canReview({...j, kind: "diagnose"}, {state: "succeeded"} as Attempt)).toBe(false);
    expect(canReview({...j, request: {...j.request, dry_run: true}}, {state: "succeeded"} as Attempt)).toBe(false);
    expect(reviewNames.approved).toBe("审核通过");
    expect(reviewNames.rejected).toBe("审核驳回");
    expect(reviewNames.unsupported).toBe("不支持审核查询");
  });
  it("诊断及旧历史缺少安装包时不抛异常", () => {
    expect(taskPackageName({ packages: null } as Request, "domestic")).toBe("");
    expect(taskPackageName({} as Request, "overseas")).toBe("");
    expect(taskPackageName({ packages: {} } as Request, "domestic")).toBe("");
    expect(taskPackageName({ packages: { overseas: { path: "a.aab", package_name: "com.global" } } } as Request, "overseas")).toBe("com.global");
  });
  it("提交过的预检查不再提供确认入口，无论提交是否成功", () => {
    const pre = { id: "pre", kind: "publish", request: { dry_run: true, preflight_id: "" } } as Job;
    expect(preflightSubmitted("pre", [pre])).toBe(false);
    for (const state of ["running", "succeeded", "partial_failed", "failed", "cancelled", "interrupted"]) {
      const live = { id: "live", kind: "publish", state, request: { dry_run: false, preflight_id: "pre" } } as Job;
      expect(preflightSubmitted("pre", [pre, live])).toBe(true);
      expect(preflightSubmitted("other", [live])).toBe(false);
    }
  });
});
