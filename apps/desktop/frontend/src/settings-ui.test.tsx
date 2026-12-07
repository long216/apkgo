// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import App from "./App";

const originalURL = "https://open.feishu.cn/open-apis/bot/v2/hook/original";
const newURL = "https://open.feishu.cn/open-apis/bot/v2/hook/new";
const api = vi.fn();
beforeEach(() => {
  api.mockReset();
  api.mockImplementation(async (method: string) => {
    switch (method) {
      case "Schemas": return [];
      case "GetSettings": return {timeout_seconds: 913, close_to_tray: true, feishu_webhook_url: originalURL};
      case "DataDirectory": return "/test";
      case "IsDemo": return false;
      case "ListProfiles": case "WorkspaceJobs": return [];
      case "SetCloseToTray": case "SaveFeishuWebhook": case "TestFeishuWebhook": return;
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
  expect(screen.queryByText("当前设置已保存")).toBeNull();
  fireEvent.change(input, {target: {value: ` ${newURL} `}});
  expect(screen.getByText("地址尚未保存")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", {name: "保存 Webhook"}));
  await screen.findByText("飞书 Webhook 已保存");
  expect(api).toHaveBeenCalledWith("SaveFeishuWebhook", newURL);
  expect(screen.queryByText("地址尚未保存")).toBeNull();
  expect(input.value).toBe(newURL);
  fireEvent.change(input, {target: {value: ""}});
  expect((screen.getByRole("button", {name: "发送测试卡片"}) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(screen.getByRole("button", {name: "保存 Webhook"}));
  await waitFor(() => expect(api).toHaveBeenCalledWith("SaveFeishuWebhook", ""));
  expect(api.mock.calls.some(c => c[0] === "SetCloseToTray")).toBe(false);
});

it("保留精简设置，后台运行开关自动保存且保留飞书草稿", async () => {
  const input = await openSettings();
  expect(screen.queryByRole("spinbutton")).toBeNull();
  expect(screen.queryByText("默认任务超时（秒）")).toBeNull();
  expect(screen.queryByRole("heading", {name:"关于软件"})).toBeNull();
  const runtime = screen.getByRole("heading", {name:"运行设置"}).closest("section");
  expect(within(runtime!).getByRole("button", {name:"退出软件"})).toBeTruthy();
  const toggle = screen.getByRole("checkbox", {name: /关闭窗口后继续后台运行/});
  fireEvent.change(input, {target: {value: newURL}});
  fireEvent.click(toggle);
  await waitFor(() => expect(toggle).toHaveProperty("checked", false));
  expect(api).toHaveBeenCalledWith("SetCloseToTray", false);
  expect(input.value).toBe(newURL);
  expect(screen.getByText("地址尚未保存")).toBeTruthy();
  expect(api.mock.calls.some(c => c[0] === "SaveFeishuWebhook")).toBe(false);
});

it("后台运行设置保存失败时保留原有状态", async () => {
  await openSettings();
  const impl = api.getMockImplementation()!;
  api.mockImplementation((method: string, ...args: unknown[]) => method === "SetCloseToTray" ? Promise.reject(new Error("无法保存运行设置")) : impl(method, ...args));
  const toggle = screen.getByRole("checkbox", {name: /关闭窗口后继续后台运行/});
  fireEvent.click(toggle);
  expect((await screen.findByRole("alert")).textContent).toContain("无法保存运行设置");
  expect(toggle).toHaveProperty("checked", true);
});

it("测试使用当前地址但不保存，离开丢弃未保存地址", async () => {
  const input = await openSettings();
  fireEvent.change(input, {target: {value: newURL}});
  fireEvent.click(screen.getByRole("button", {name: "发送测试卡片"}));
  await screen.findByText("测试卡片已发送，请查看飞书。测试不会保存配置。");
  expect(api).toHaveBeenCalledWith("TestFeishuWebhook", newURL);
  expect(api.mock.calls.some(c => c[0] === "SaveFeishuWebhook")).toBe(false);
  fireEvent.click(screen.getByRole("button", {name: "新建任务"}));
  await waitFor(() => expect(api).toHaveBeenCalledWith("Confirm", "Webhook 地址尚未保存，离开将丢弃修改。是否继续？"));
  await screen.findByText("选择商店配置");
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
  expect(api.mock.calls.some(c => c[0] === "SaveFeishuWebhook")).toBe(false);
});
