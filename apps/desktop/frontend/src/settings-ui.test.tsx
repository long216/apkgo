// @vitest-environment jsdom
import React from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import App from "./App";

const originalURL = "https://open.feishu.cn/open-apis/bot/v2/hook/original";
const newURL = "https://open.feishu.cn/open-apis/bot/v2/hook/new";
const api = vi.fn();
beforeEach(() => {
  api.mockReset();
  api.mockImplementation(async (method: string) => {
    switch (method) {
      case "Schemas": return [];
      case "GetSettings": return {timeout_seconds: 600, close_to_tray: true, feishu_webhook_url: originalURL};
      case "DataDirectory": return "/test";
      case "IsDemo": return false;
      case "ListProfiles": case "WorkspaceJobs": return [];
      case "SaveSettings": case "TestFeishuWebhook": return;
      case "Confirm": return true;
      default: throw new Error(`Unexpected API: ${method}`);
    }
  });
  window.go = {main: {App: new Proxy({}, {get: (_target, method) => (...args: unknown[]) => api(String(method), ...args)})}};
  window.runtime = {EventsOn: () => () => {}};
});
afterEach(() => {cleanup(); delete window.go; delete window.runtime;});

async function openSettings() {
  render(<App />);
  await waitFor(() => expect(api).toHaveBeenCalledWith("DataDirectory"));
  fireEvent.click(screen.getByRole("button", {name: "设置"}));
  const input = await screen.findByLabelText("飞书机器人 Webhook 地址") as HTMLInputElement;
  await waitFor(() => expect(input.disabled).toBe(false));
  expect(input.value).toBe(originalURL);
  expect(screen.queryByText("全局发布脚本")).toBeNull();
  return input;
}

it("设置完整回填、保存和清空飞书地址", async () => {
  const input = await openSettings();
  fireEvent.change(input, {target: {value: ` ${newURL} `}});
  fireEvent.click(screen.getByRole("button", {name: "保存设置"}));
  await waitFor(() => expect(api).toHaveBeenCalledWith("SaveSettings", {timeout_seconds:600, close_to_tray:true, feishu_webhook_url:newURL}));
  await screen.findByText("设置已保存");
  expect(input.value).toBe(newURL);
  fireEvent.change(input, {target: {value: ""}});
  expect((screen.getByRole("button", {name: "发送测试卡片"}) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", {name: "保存设置"}));
  await waitFor(() => expect(api).toHaveBeenCalledWith("SaveSettings", {timeout_seconds:600, close_to_tray:true, feishu_webhook_url:""}));
});

it("测试使用当前地址但不保存，离开丢弃未保存地址", async () => {
  const input = await openSettings();
  fireEvent.change(input, {target: {value: newURL}});
  fireEvent.click(screen.getByRole("button", {name: "发送测试卡片"}));
  await screen.findByText("测试卡片已发送，请查看飞书。测试不会保存配置。");
  expect(api).toHaveBeenCalledWith("TestFeishuWebhook", newURL);
  expect(api.mock.calls.some(c => c[0] === "SaveSettings")).toBe(false);
  fireEvent.click(screen.getByRole("button", {name: "新建任务"}));
  await waitFor(() => expect(api).toHaveBeenCalledWith("Confirm", "设置尚未保存，离开将丢弃修改。是否继续？"));
  await screen.findByText("先选择商店配置");
  fireEvent.click(screen.getByRole("button", {name: "设置"}));
  expect((await screen.findByLabelText("飞书机器人 Webhook 地址") as HTMLInputElement).value).toBe(originalURL);
});

it("测试发送失败显示错误，保留输入且不保存", async () => {
  const input = await openSettings();
  const impl = api.getMockImplementation()!;
  api.mockImplementation((method: string, ...args: unknown[]) => method === "TestFeishuWebhook" ? Promise.reject(new Error("飞书机器人拒绝了通知")) : impl(method, ...args));
  fireEvent.click(screen.getByRole("button", {name: "发送测试卡片"}));
  await screen.findByRole("alert");
  expect(input.value).toBe(originalURL);
  expect(api.mock.calls.some(c => c[0] === "SaveSettings")).toBe(false);
});
