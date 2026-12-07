import { describe, expect, it } from "vitest";
import { emptyPackages } from "./types";
import type { Job, Request } from "./types";
import { publicationIssue, taskState, jsonCredentialIssue, notesForRegion, releaseNotesEntries } from "./ui";

const job = (id: string, parent = "", preflight = "", dry = false, date = "2026-10-19T00:00:00Z"): Job => ({ id, parent_id: parent, created_at: date, kind: "publish", state: "succeeded", request: { dry_run: dry, preflight_id: preflight } } as Job);
describe("桌面交互规则", () => {
  it("预检查禁用原因按实际安装包绑定检查，不要求未使用的包", () => {
    const packages = emptyPackages();
    expect(publicationIssue([], {}, packages, 600, [])).toContain("目标账号");
    expect(publicationIssue(["googleplay"], {}, packages, 600, [])).toContain("指定安装包");
    const bindings = { googleplay: "overseas" as const };
    expect(publicationIssue(["googleplay"], bindings, packages, 600, [])).toContain("海外包尚未选择");
    packages.overseas.path = "/tmp/app.aab";
    expect(publicationIssue(["googleplay"], bindings, packages, 600, [])).toContain("包名");
    packages.overseas.package_name = "com.example.global";
    expect(publicationIssue(["googleplay"], bindings, packages, 600, [])).toBe("");
    expect(publicationIssue(["oppo.team"], {"oppo.team":"overseas"}, packages, 600, ["OPPO"])).toBe("请填写 OPPO 更新说明");
    expect(publicationIssue(["googleplay"], bindings, packages, NaN, [])).toContain("超时");
  });
  it("取消未完成前仍显示正在取消，资料与诊断完成不叫提交完成", () => {
    expect(taskState({ ...job("a"), state: "running", cancelling: true })).toBe("正在取消");
    expect(taskState({ ...job("a"), kind: "listing" })).toBe("已完成");
    expect(taskState(job("a"))).toBe("提交完成");
  });
  it("历史能沿用旧说明，并按账号展示新版发布保存的说明", () => {
    const request = {
      ...job("a").request, notes: "国内更新", overseas_notes: "New overseas release.",
      stores: ["huawei", "googleplay"], bindings: {huawei: "domestic", googleplay: "overseas"},
    } satisfies Request;
    expect(releaseNotesEntries(request)).toEqual([
      {label: "国内更新说明", text: "国内更新"},
      {label: "海外更新说明", text: "New overseas release."},
    ]);
    expect(releaseNotesEntries({...request, stores: ["googleplay"]})).toEqual([
      {label: "海外更新说明", text: "New overseas release."},
    ]);
    expect(notesForRegion({...request, overseas_notes: undefined}, "overseas")).toBe("国内更新");
    expect(notesForRegion({...request, overseas_notes: ""}, "overseas")).toBe("");
  });
  it("凭证格式提示不暴露正文，只有 Service Account 正文字段接受 Base64", () => {
    const secret = "SECRET_BAD_JSON";
    expect(jsonCredentialIssue("json_key_file", secret)).not.toContain(secret);
    expect(jsonCredentialIssue("json_key_file", '{"type":"service_account"}')).toBe("");
    expect(jsonCredentialIssue("service_account", btoa('{"type":"service_account"}'))).toBe("");
    expect(jsonCredentialIssue("json_key_file", btoa('{"type":"service_account"}'))).not.toBe("");
    expect(jsonCredentialIssue("app_id_map", "[]")).not.toBe("");
    expect(jsonCredentialIssue("private_key", "PEM")).toBe("");
  });
});
