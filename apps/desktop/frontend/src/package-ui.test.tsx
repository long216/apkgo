// @vitest-environment jsdom
import React from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import App from "./App";
import { packageMetadataSummary, packageVersion, requiresPackageName } from "./package-ui";
import type { PackageInfo } from "./types";

const parsed: PackageInfo = {kind:"aab",info:{package:"com.example.overseas",version_name:"2.3.4",version_code:42,app_name:""},abis:[],size_bytes:1024};
afterEach(()=>{cleanup();delete window.go;delete window.runtime;});

describe("AAB 包信息",()=>{
  it("成功解析后无需手填，缺失包名才允许回退，不猜测版本",()=>{
    expect(requiresPackageName(parsed)).toBe(false);
    expect(requiresPackageName({...parsed,info:{...parsed.info,package:""}})).toBe(true);
    expect(packageMetadataSummary(parsed)).toBe("2.3.4 (42)");
    expect(packageVersion("",42)).toBe("版本号 42");
    expect(packageVersion()).toBe("未解析版本");
  });

  it.each([false,true])("选择海外 AAB 自动回填或明确提供手动回退（回退=%s）",async(fallback)=>{
    const profile={id:"p",name:"海外应用",hooks:{},channels:[{store:"googleplay",account:"海外账号",credentials:{}}]};
    const metadata=fallback?{...parsed,info:{...parsed.info,package:"",version_name:"",version_code:0},metadata_warning:"AAB 清单格式无法解析，请手动填写包名；版本信息由商店读取。"}:parsed;
    const api=vi.fn(async(method:string,..._args:unknown[])=>{
      switch(method){
        case "Schemas":return [{name:"googleplay",label:"Google Play",ui_fields:[],accepts_aab:true}];
        case "GetSettings":return {timeout_seconds:600};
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
    fireEvent.click(await screen.findByRole("radio",{name:"海外应用"}));
    await screen.findByText("目标商店与账号");
    const overseas=screen.getByRole("heading",{name:"海外包"}).closest("section")!;
    fireEvent.click(within(overseas).getByRole("button",{name:"选择文件"}));
    const input=await within(overseas).findByLabelText(fallback?"包名（AAB 解析失败，请手动填写）":"包名（从安装包解析）") as HTMLInputElement;
    expect(input.readOnly).toBe(!fallback);
    expect(input.value).toBe(fallback?"":"com.example.overseas");
    if(fallback){
      expect(within(overseas).getByText(metadata.metadata_warning!)).toBeTruthy();
      fireEvent.change(input,{target:{value:"com.example.manual"}});
    }else{
      expect(within(overseas).getByText(/2.3.4 \(42\)/)).toBeTruthy();
    }
    fireEvent.change(screen.getByPlaceholderText("描述此次版本更新内容"),{target:{value:"测试更新"}});
    const preflight=screen.getByRole("button",{name:"执行预检查"});
    await waitFor(()=>expect((preflight as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(preflight);
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="StartPublish")).toBe(true));
    const call=api.mock.calls.find(c=>c[0]==="StartPublish") as unknown as [string,{packages:{overseas:{package_name:string}}}];
    expect(call[1].packages.overseas.package_name).toBe(fallback?"com.example.manual":"com.example.overseas");
  });
});
