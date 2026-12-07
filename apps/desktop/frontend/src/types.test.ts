import { describe, it, expect } from "vitest";
import { accepts, emptyProfile, emptyPackages, defaultBindings, preflightSubmitted, baseStore, categoryNames } from "./types";
import type { Schema, Job } from "./types";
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
});
describe("高级能力", () => {
  it("账号实例仍映射到原商店", () => {
    expect(baseStore("huawei.company")).toBe("huawei");
    expect(baseStore("huawei.other")).toBe("huawei");
    expect(baseStore("googleplay")).toBe("googleplay");
  });
  it("发布结果类别有对应的中文说明", () => {
    expect(categoryNames.already_done).toContain("未重复提交");
    expect(categoryNames.auth_failed).toContain("凭证");
  });
});

describe("任务历史安全展示", () => {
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
