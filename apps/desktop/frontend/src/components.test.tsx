import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { CredentialEditor } from "./CredentialEditor";
import { ListingEditor } from "./ListingEditor";
import App from "./App";
import type { Schema } from "./types";

const perform = async (fn: () => Promise<void>) => { await fn(); };
const schema: Schema = { name: "huawei", label: "华为", console_url: "https://example.invalid/docs", ui_fields: [
  { key: "service_account", label: "Service Account JSON 正文", description: "", type: "multiline", required: false },
  { key: "service_account_file", label: "文件", description: "", type: "multiline", required: false },
  { key: "client_id", label: "客户端 ID", description: "", type: "text", required: false },
  { key: "client_secret", label: "客户端密钥", description: "", type: "text", required: false },
] };
describe("页面组件回归", () => {
  it("配置入口统一命名为商店配置", () => {
    const html = renderToStaticMarkup(<App />);
    expect(html).toContain("商店配置");
    expect(html).not.toContain("发布配置");
    expect(html).toContain("shengshu");
    expect(html).not.toContain("SHENGSHU DESKTOP");
    expect(html).not.toContain("shengshu<");
    expect(html).toContain('alt="shengshu 标志"');
    expect(html).toContain("应用发布工作台");
    expect(html).not.toMatch(/apkgo/i);
  });
  it("新建任务只提供发布，不提供独立审核查询或任务类型切换", () => {
    const html = renderToStaticMarkup(<App />);
    expect(html).toContain("选择安装包与商店账号");
    expect(html).not.toContain("新建任务类型");
    expect(html).not.toContain("查询审核状态");
    expect(html).not.toContain("读取商店资料");
  });
  it("发布起始区提供配置创建，不展示流程说明和重复空状态", () => {
    const html = renderToStaticMarkup(<App />);
    expect(html).toContain("先选择商店配置");
    expect(html).toContain("＋ 创建配置");
    expect(html).not.toContain('aria-label="发布流程"');
    expect(html).not.toContain("预检查通过后正式发布");
    expect(html).not.toContain("选择商店账号配置，再选择本次安装包");
  });
  it("文件导入与正文只显示一个控件，完整回填已有文件型凭证", () => {
    const credentials = { service_account_file: '{"type":"service_account","private_key":"TEST_SECRET"}' };
    const html = renderToStaticMarkup(<CredentialEditor channel={{ store: "huawei.company", account: "公司", credentials }} schema={schema} onChange={() => {}} perform={perform} busy={false} />);
    expect((html.match(/<textarea/g) || []).length).toBe(1);
    expect(html).toContain("TEST_SECRET");
    expect(html).toContain("认证方式");
    expect(html).not.toContain('placeholder="商店开发者后台申请的客户端 ID');
    expect(credentials.service_account_file).toContain("TEST_SECRET");
  });
  it("旧版方式显示客户端凭证，冲突数据不隐藏或自动删除", () => {
    const html = renderToStaticMarkup(<CredentialEditor channel={{ store: "huawei", account: "", credentials: { client_id: "ID", client_secret: "SECRET" } }} schema={schema} onChange={() => {}} perform={perform} busy={false} />);
    expect(html).toContain('value="SECRET"');
    expect(html).not.toContain("<textarea");
    const conflict = renderToStaticMarkup(<CredentialEditor channel={{ store: "huawei", account: "", credentials: { service_account: "BODY_A", service_account_file: "BODY_B" } }} schema={schema} onChange={() => {}} perform={perform} busy={false} />);
    expect(conflict).toContain("BODY_A"); expect(conflict).toContain("BODY_B");
    expect(conflict).toContain("重复配置");
  });
  it("资料编辑不显示原始规格 JSON，截图有预览及顺序操作", () => {
    const html = renderToStaticMarkup(<ListingEditor value={{ screenshots: ["/tmp/a.png", "/tmp/b.png"] }} onChange={() => {}} names={["huawei"]} schemas={[schema]} perform={perform} />);
    expect(html).toContain("image-preview");
    expect(html).toContain("截图 1 后移");
    expect(html).toContain("删除截图 2");
    expect(html).not.toContain("JSON.stringify");
    expect(html).toContain("预检查将逐项校验");
  });
});
