// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import App from "./App";
import { packageMetadataSummary, packageVersion, requiresPackageName } from "./package-ui";
import { mockNativeDialog } from "./test-dialog";
import type { PackageInfo } from "./types";

mockNativeDialog();

const parsed: PackageInfo = {kind:"aab",info:{package:"com.example.overseas",version_name:"2.3.4",version_code:42,app_name:""},abis:[],size_bytes:24 * 1024 * 1024};
afterEach(()=>{cleanup();delete window.go;delete window.runtime;});

describe("AAB 包信息",()=>{
  it("成功解析后无需手填，缺失包名才允许回退，不猜测版本",()=>{
    expect(requiresPackageName(parsed)).toBe(false);
    expect(requiresPackageName({...parsed,info:{...parsed.info,package:""}})).toBe(true);
    expect(packageMetadataSummary(parsed)).toBe("com.example.overseas · 2.3.4 (42) · 24.0 MB");
    expect(packageVersion("",42)).toBe("版本号 42");
    expect(packageVersion()).toBe("未解析版本");
  });

  it.each([{fallback:false,mixed:false},{fallback:true,mixed:false},{fallback:false,mixed:true}])(
    "选择 AAB 后按实际分组发送更新说明（回退=$fallback，混合=$mixed）",async({fallback,mixed})=>{
    const profile={id:"p",name:"海外应用",hooks:{},channels:[{store:"googleplay",account:"海外账号",credentials:{}},{store:"huawei",account:"国内账号",credentials:{}}]};
    const metadata=fallback?{...parsed,info:{...parsed.info,package:"",version_name:"",version_code:0},metadata_warning:"AAB 清单格式无法解析，请手动填写包名；版本信息由商店读取。"}:parsed;
    let chosenFiles = 0;
    const api=vi.fn(async(method:string,...args:unknown[])=>{
      switch(method){
        case "Schemas":return [{name:"googleplay",label:"Google Play",ui_fields:[],accepts_aab:true},{name:"huawei",label:"华为",ui_fields:[]}];
        case "GetSettings":return {timeout_seconds:913};
        case "ListProfiles":return [{id:"p",name:"海外应用",stores:["googleplay"]}];
        case "WorkspaceJobs":return [];
        case "PublishProfile":return profile;
        case "ChoosePackage":return ++chosenFiles === 1 ? "/local/release.aab" : "/local/domestic.apk";
        case "ParsePackage":return args[0] === "/local/domestic.apk" ? { ...parsed, kind:"apk", info:{ ...parsed.info, package:"com.example.domestic" } } : metadata;
        case "Confirm":return true;
        default:return "";
      }
    });
    window.go={main:{App:new Proxy({}, {get:(_target,method)=>(...args:unknown[])=>api(String(method),...args)})}};
    window.runtime={EventsOn:()=>()=>{}};
    render(<App/>);
    const domestic = await screen.findByRole("region", {name:"国内包"});
    const overseas = screen.getByRole("region", {name:"海外包"});
    const huawei = within(domestic).getByRole("checkbox", {name:/华为/});
    expect(within(overseas).getByRole("checkbox", {name:/Google Play/})).toHaveProperty("checked", true);
    expect(within(domestic).queryByRole("combobox")).toBeNull();
    expect(within(overseas).queryByRole("combobox")).toBeNull();
    expect(screen.getByRole("textbox", {name:"国内更新说明"})).toBeTruthy();
    expect(screen.getByRole("textbox", {name:"海外更新说明"})).toBeTruthy();
    if (!mixed) fireEvent.click(huawei);
    const schedule = screen.getByRole("switch", {name:"定时上架"});
    const subtitle = screen.getByText(/Google Play 将根据发布概览的配置发布/);
    expect(schedule.getAttribute("aria-describedby")).toBe(subtitle.id);
    expect(subtitle.textContent?.includes("华为 不支持定时，将立即发布。")).toBe(mixed);
    expect(screen.queryByLabelText("任务超时（秒）")).toBeNull();
    expect(screen.getByText(/使用 0 个安装包/)).toBeTruthy();
    fireEvent.click(within(overseas).getByRole("button",{name:"选择文件"}));
    await within(overseas).findByTitle("/local/release.aab");
    expect(screen.getByText(/使用 1 个安装包/)).toBeTruthy();
    if (fallback) {
      const input = within(overseas).getByLabelText("包名（AAB 解析失败，请手动填写）") as HTMLInputElement;
      expect(input.readOnly).toBe(false);
      expect(input.value).toBe("");
      expect(within(overseas).getByText(metadata.metadata_warning!)).toBeTruthy();
      fireEvent.change(input, { target: { value: "com.example.manual" } });
    } else {
      expect(within(overseas).queryByRole("textbox")).toBeNull();
      expect(within(overseas).getByText("com.example.overseas · 2.3.4 (42) · 24.0 MB")).toBeTruthy();
    }
    if (mixed) {
      fireEvent.click(within(domestic).getByRole("button", {name:"选择文件"}));
      await within(domestic).findByTitle("/local/domestic.apk");
      expect(screen.getByRole("textbox", {name:"国内更新说明"})).toHaveProperty("value", "优化部分细节,提升用户体验。");
    }
    const english = "User experience improves and bug fixes.";
    const notes = screen.getByRole("textbox", { name: "海外更新说明" });
    expect(notes).toHaveProperty("value", english);
    if (fallback) fireEvent.change(notes, { target: { value: "" } });
    const preflight=screen.getByRole("button",{name:"执行预检查"});
    await waitFor(()=>expect((preflight as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(preflight);
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="StartPublish")).toBe(true));
    const call=api.mock.calls.find(c=>c[0]==="StartPublish") as unknown as [string,{packages:{overseas:{package_name:string}}}];
    expect(call[1]).toMatchObject({
      bindings:{googleplay:"overseas",huawei:"domestic"}, stores:mixed?["googleplay","huawei"]:["googleplay"], timeout_seconds:913,
      notes:mixed?"优化部分细节,提升用户体验。":fallback?"":english, overseas_notes:mixed?english:undefined,
    });
    expect(call[1].packages.overseas.package_name).toBe(fallback?"com.example.manual":"com.example.overseas");
  });
});
