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

  it.each([false,true])("选择海外 AAB 自动回填或明确提供手动回退（回退=%s）",async(fallback)=>{
    const profile={id:"p",name:"海外应用",hooks:{},channels:[{store:"googleplay",account:"海外账号",credentials:{}},{store:"huawei",account:"国内账号",credentials:{}}]};
    const metadata=fallback?{...parsed,info:{...parsed.info,package:"",version_name:"",version_code:0},metadata_warning:"AAB 清单格式无法解析，请手动填写包名；版本信息由商店读取。"}:parsed;
    const api=vi.fn(async(method:string,..._args:unknown[])=>{
      switch(method){
        case "Schemas":return [{name:"googleplay",label:"Google Play",ui_fields:[],accepts_aab:true},{name:"huawei",label:"华为",ui_fields:[]}];
        case "GetSettings":return {timeout_seconds:913};
        case "ListProfiles":return [{id:"p",name:"海外应用",stores:["googleplay"]}];
        case "WorkspaceJobs":return [];
        case "PublishProfile":return profile;
        case "ChoosePackage":return "/local/release.aab";
        case "ParsePackage":return metadata;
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
    fireEvent.click(huawei);
    const schedule = screen.getByRole("switch", {name:"定时上架"});
    const subtitle = screen.getByText(/Google Play 将根据发布概览的配置发布/);
    expect(schedule.getAttribute("aria-describedby")).toBe(subtitle.id);
    expect(subtitle.textContent).not.toContain("将立即发布");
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
    const notes = screen.getByRole("textbox", { name: "更新说明" });
    expect(notes).toHaveProperty("value", "优化部分细节,提升用户体验。");
    if (fallback) fireEvent.change(notes, { target: { value: "" } });
    const preflight=screen.getByRole("button",{name:"执行预检查"});
    await waitFor(()=>expect((preflight as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(preflight);
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="StartPublish")).toBe(true));
    const call=api.mock.calls.find(c=>c[0]==="StartPublish") as unknown as [string,{packages:{overseas:{package_name:string}}}];
    expect(call[1]).toMatchObject({bindings:{googleplay:"overseas",huawei:"domestic"},stores:["googleplay"],timeout_seconds:913, notes:fallback?"":"优化部分细节,提升用户体验。"});
    expect(call[1].packages.overseas.package_name).toBe(fallback?"com.example.manual":"com.example.overseas");
  });
});
