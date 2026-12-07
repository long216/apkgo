// @vitest-environment jsdom
import React from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import App from "./App";
import type { HistoryQuery, HistorySummary } from "./history-model";

const api=vi.fn();
let created=false;
let checked=false;
let checkedRequest:unknown;
const profile={id:"p",name:"测试配置",channels:[{store:"huawei",account:"测试账号",credentials:{}}]};
const old={id:"old",profile_id:"p",profile_name:"旧任务",kind:"publish",state:"failed",created_at:"2026-10-19T01:00:00Z",activity_at:"2026-10-19T01:00:00Z",accounts:[],records:1,active_id:"",cancelling:false,preflight_id:"",watching:false,attention:true} as HistorySummary;
const fresh={...old,id:"new",profile_name:"新发布任务",state:"running",attention:false};
beforeEach(()=>{
  created=false;
  checked=false;
  api.mockReset();
  api.mockImplementation(async(method:string,...args:unknown[])=>{
    switch(method){
      case "Schemas":return [{name:"huawei",label:"华为",ui_fields:[],can_audit:true,package_types:["apk"]},{name:"xiaomi",label:"小米",ui_fields:[],can_audit:true},{name:"script",label:"自定义脚本",ui_fields:[]}];
      case "GetSettings":return {timeout_seconds:600};
      case "DataDirectory":return "/local/test";
      case "IsDemo":return true;
      case "ListProfiles":return [{id:profile.id,name:profile.name,channels:1}];
      case "WorkspaceJobs":return checked?[{id:"check",kind:"publish",state:"succeeded",request:checkedRequest,attempts:[],created_at:"2026-10-19T02:00:00Z"}]:[];
      case "PublishProfile":return profile;
      case "Confirm":return true;
      case "ChoosePackage":return "/local/test.apk";
      case "ParsePackage":return {kind:"apk",info:{package:"com.example.test",version_name:"1.0",version_code:1}};
      case "StartPublish":{
        const req=args[0] as {dry_run:boolean};
        if(req.dry_run){checked=true;checkedRequest=req;return "check";}
        created=true;return "new";
      }
      case "QueryHistory":{
        const q=args[0] as HistoryQuery;
        // A new publication is neither attention nor on a previous page.
        if(created)return {total:1,items:q.quick || q.kind || q.offset?[]:[fresh]};
        return {total:21,items:[old]};
      }
      default:throw new Error(`Unexpected API: ${method}`);
    }
  });
  window.go={main:{App:new Proxy({}, {get:(_target,method)=>(...args:unknown[])=>api(String(method),...args)})}};
  window.runtime={EventsOn:()=>()=>{}};
});
afterEach(()=>{cleanup();delete window.go;delete window.runtime;});

async function openPublishForm(){
  fireEvent.click(screen.getByRole("button",{name:"新建任务"}));
  expect(screen.queryByRole("tab",{name:"审核查询"})).toBeNull();
  fireEvent.click(await screen.findByRole("radio",{name:"测试配置"}));
  fireEvent.click((await screen.findAllByRole("button",{name:"选择文件"}))[0]);
  expect(screen.queryByRole("list",{name:"发布流程"})).toBeNull();
  await screen.findByDisplayValue("com.example.test");
  fireEvent.change(screen.getByPlaceholderText("描述此次版本更新内容"),{target:{value:"测试更新"}});
  fireEvent.click(screen.getByRole("button",{name:"执行预检查"}));
  await waitFor(()=>expect((screen.getByRole("button",{name:"确认并正式发布"}) as HTMLButtonElement).disabled).toBe(false));
}
describe("新任务进入历史",()=>{
  it("历史单账号重试和提交不重建列表，保持当前展开与筛选",async()=>{
    const impl=api.getMockImplementation()!;
    const store="huawei";
    const attempt={store,region:"domestic",account:"测试账号",state:"failed",phase:"",bytes:0,total:0,error:"上传失败",duration_ms:0,category:"",external_id:""};
    const pre={id:"retry-pre",profile_name:"旧任务",kind:"publish",state:"succeeded",created_at:old.created_at,request:{profile_id:"p",stores:[store],bindings:{[store]:"domestic"},packages:{domestic:{path:"/local/test.apk",package_name:"com.example.test"}},notes:"更新",timeout_seconds:600,dry_run:true},attempts:[{...attempt,state:"succeeded",error:""}]};
    let retried=false;
    api.mockImplementation((method:string,...args:unknown[])=>{
      if(method==="QueryHistory")return Promise.resolve({total:1,items:[{...old,preflight_id:retried?pre.id:"",accounts:[{job_id:"original",package_name:"com.example.test",attempt,preflight_id:retried?pre.id:"",retry_check:retried?{job_id:pre.id,attempt:pre.attempts[0]}:undefined}]}]});
      if(method==="HistoryDetails")return Promise.resolve([pre]);
      if(method==="RetryHistory"){retried=true;return Promise.resolve(pre.id);}
      return impl(method,...args);
    });
    render(<App/>);
    await screen.findByRole("button",{name:"管理配置"});
    await waitFor(()=>expect(screen.getByRole("button",{name:"任务与历史"})).toHaveProperty("disabled",false));
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    fireEvent.click(screen.getByRole("button",{name:"需处理"}));
    fireEvent.click(screen.getByRole("button",{name:/旧任务/}));
    fireEvent.click(await screen.findByRole("button",{name:"重试 华为 · 测试账号"}));
    const submit=await screen.findByRole("button",{name:"提交 华为 · 测试账号"});
    expect(screen.getByRole("button",{name:/旧任务/}).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("button",{name:"需处理"}).getAttribute("aria-pressed")).toBe("true");
    await waitFor(()=>expect(submit).toHaveProperty("disabled",false));
    fireEvent.click(submit);
    await waitFor(()=>expect(api).toHaveBeenCalledWith("StartPublish",expect.objectContaining({stores:[store],preflight_id:pre.id,dry_run:false})));
    expect(screen.getByRole("button",{name:/旧任务/}).getAttribute("aria-expanded")).toBe("true");
  });
  it("后台运行设置默认开启，保存后页面切换保留选择",async()=>{
    const impl=api.getMockImplementation()!;
    api.mockImplementation((method:string,...args:unknown[])=>method==="SaveSettings"?Promise.resolve():impl(method,...args));
    render(<App/>);
    await screen.findByRole("button",{name:"管理配置"});
    await waitFor(()=>expect(screen.getByRole("button",{name:"设置"})).toHaveProperty("disabled",false));
    fireEvent.click(screen.getByRole("button",{name:"设置"}));
    const toggle=await screen.findByRole("checkbox",{name:/关闭窗口后继续后台运行/});
    expect(toggle).toHaveProperty("checked",true);
    fireEvent.click(toggle);
    fireEvent.click(screen.getByRole("button",{name:"保存设置"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("SaveSettings",{timeout_seconds:600,close_to_tray:false,feishu_webhook_url:""}));
    await screen.findByText("设置已保存");
    fireEvent.click(screen.getByRole("button",{name:"新建任务"}));
    await screen.findByRole("button",{name:"管理配置"});
    fireEvent.click(screen.getByRole("button",{name:"设置"}));
    expect(await screen.findByRole("checkbox",{name:/关闭窗口后继续后台运行/})).toHaveProperty("checked",false);
    expect(screen.getByRole("button",{name:"退出软件"})).toBeTruthy();
  });
  it("发布配置使用单选卡片，重复选择不重载，切换取消保留表单",async()=>{
    const impl=api.getMockImplementation()!;
    let allowSwitch=false;
    api.mockImplementation((method:string,...args:unknown[])=>{
      if(method==="ListProfiles")return Promise.resolve([{id:"p",name:"测试配置",channels:1},{id:"p2",name:"另一配置",channels:1}]);
      if(method==="PublishProfile")return Promise.resolve({...profile,id:args[0],name:args[0]==="p"?"测试配置":"另一配置"});
      if(method==="Confirm")return Promise.resolve(allowSwitch);
      return impl(method,...args);
    });
    render(<App/>);
    const first=await screen.findByRole("radio",{name:"测试配置"});
    const second=screen.getByRole("radio",{name:"另一配置"});
    expect(screen.queryByRole("combobox",{name:"商店配置"})).toBeNull();
    fireEvent.click(first);
    await screen.findByPlaceholderText("描述此次版本更新内容");
    expect(first).toHaveProperty("checked",true);
    expect(second).toHaveProperty("checked",false);
    fireEvent.click(first);
    expect(api.mock.calls.filter(c=>c[0]==="PublishProfile")).toHaveLength(1);
    fireEvent.change(screen.getByPlaceholderText("描述此次版本更新内容"),{target:{value:"保留发布内容"}});
    fireEvent.click(second);
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="Confirm")).toBe(true));
    await waitFor(()=>expect(second).toHaveProperty("disabled",false));
    expect(first).toHaveProperty("checked",true);
    expect(second).toHaveProperty("checked",false);
    expect(screen.getByDisplayValue("保留发布内容")).toBeTruthy();
    allowSwitch=true;
    fireEvent.click(second);
    await waitFor(()=>expect(second).toHaveProperty("checked",true));
    expect(first).toHaveProperty("checked",false);
    expect(screen.queryByDisplayValue("保留发布内容")).toBeNull();
  });
  it("商店配置列表没有发布及单项导出入口，设置保留导入导出",async()=>{
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:"管理配置"}));
    await screen.findByRole("button",{name:"编辑"});
    expect(screen.queryByRole("button",{name:"发布",hidden:true})).toBeNull();
    expect(screen.queryByRole("button",{name:"导出 JSON",hidden:true})).toBeNull();
    expect(screen.getByRole("button",{name:"删除"})).toBeTruthy();
    expect(screen.queryByText("更多")).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"设置"}));
    expect(await screen.findByRole("button",{name:"导出全部配置"})).toBeTruthy();
    expect(screen.getByRole("button",{name:"导入配置"})).toBeTruthy();
  });
  it("列表直接删除仍需确认，取消不删除配置",async()=>{
    const impl=api.getMockImplementation()!;
    api.mockImplementation((method:string,...args:unknown[])=>method==="Confirm"?Promise.resolve(false):impl(method,...args));
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:"管理配置"}));
    fireEvent.click(await screen.findByRole("button",{name:"删除"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("Confirm","删除此配置及其中的凭证？历史记录将保留。"));
    expect(api.mock.calls.some(c=>c[0]==="DeleteProfile")).toBe(false);
    expect(screen.getByRole("button",{name:"编辑"})).toBeTruthy();
  });
  it("商店选择始终显示，再次点击取消选择，并可重新选择",async()=>{
    render(<App/>);
    await screen.findByRole("button",{name:"管理配置"});
    fireEvent.click(screen.getByRole("button",{name:"管理配置"}));
    fireEvent.click(await screen.findByRole("button",{name:"＋ 创建商店配置"}));
    expect(screen.getByRole("group",{name:"选择要添加的商店"})).toBeTruthy();
    expect(screen.queryByRole("button",{name:"添加自定义脚本"})).toBeNull();
    expect(screen.getByRole("button",{name:"添加小米"})).toBeTruthy();
    expect(screen.queryByText("从上方添加商店，填写账号和凭证。")).toBeNull();
    fireEvent.change(screen.getByRole("textbox",{name:"配置名称"}),{target:{value:"测试新配置"}});
    fireEvent.click(screen.getByRole("button",{name:"添加华为"}));
    expect(screen.getByRole("group",{name:"选择要添加的商店"})).toBeTruthy();
    expect(screen.queryByRole("combobox",{name:"添加商店"})).toBeNull();
    expect(screen.getByText("1 个账号")).toBeTruthy();
    expect(screen.getByRole("button",{name:"华为（已选中）"}).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button",{name:"华为（已选中）"}));
    await screen.findByText("0 个账号");
    await waitFor(()=>expect(screen.getByRole("button",{name:"添加华为"})).toHaveProperty("disabled",false));
    expect(document.getElementById("profile-account-huawei")).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"添加华为"}));
    expect(screen.getByText("1 个账号")).toBeTruthy();
    expect(screen.getByRole("textbox",{name:"配置名称"})).toHaveProperty("value","测试新配置");
    fireEvent.click(screen.getByRole("button",{name:"移除"}));
    expect(screen.getByRole("group",{name:"选择要添加的商店"})).toBeTruthy();
    expect(screen.getByRole("button",{name:"添加华为"}).getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(screen.getByRole("button",{name:"添加华为"}));
    expect(screen.getByText("1 个账号")).toBeTruthy();
    expect(api.mock.calls.some(c=>c[0]==="SaveProfile")).toBe(false);
  });
  it("有凭证的旧账号取消选择需确认，拒绝时保留，确认后仅修改表单",async()=>{
    const impl=api.getMockImplementation()!;
    api.mockImplementation((method:string,...args:unknown[])=>method==="EditProfile"?Promise.resolve({...profile,channels:[
      {store:"huawei.old",account:"旧账号甲",credentials:{client_id:"OLD_A"}},
      {store:"huawei.other",account:"旧账号乙",credentials:{client_id:"OLD_B"}},
    ]}):method==="Confirm"?Promise.resolve(false):impl(method,...args));
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:"管理配置"}));
    fireEvent.click(await screen.findByRole("button",{name:"编辑"}));
    await screen.findByText("2 个账号");
    expect(screen.getByText("旧账号甲")).toBeTruthy();
    expect(screen.getByText("旧账号乙")).toBeTruthy();
    expect(screen.getByRole("button",{name:"华为（已选中）"}).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button",{name:"华为（已选中）"}));
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="Confirm" && c[1].includes("2 个账号"))).toBe(true));
    expect(screen.getByText("2 个账号")).toBeTruthy();
    await waitFor(()=>expect(screen.getByRole("button",{name:"华为（已选中）"})).toHaveProperty("disabled",false));
    api.mockImplementationOnce(()=>Promise.resolve(true));
    fireEvent.click(screen.getByRole("button",{name:"华为（已选中）"}));
    await screen.findByText("0 个账号");
    expect(screen.getByRole("button",{name:"添加华为"}).getAttribute("aria-pressed")).toBe("false");
    expect(api.mock.calls.some(c=>c[0]==="SaveProfile")).toBe(false);
  });
  it("已选账号独立展开折叠，内容保留",async()=>{
    render(<App/>);
    fireEvent.click(await screen.findByRole("button",{name:"管理配置"}));
    fireEvent.click(await screen.findByRole("button",{name:"＋ 创建商店配置"}));
    fireEvent.click(screen.getByRole("button",{name:"添加华为"}));
    const huawei=document.getElementById("profile-account-huawei") as HTMLDetailsElement;
    expect(huawei.open).toBe(true);
    fireEvent.change(screen.getByRole("textbox",{name:"账号备注"}),{target:{value:"保留备注"}});
    fireEvent.click(huawei.querySelector("summary")!);
    expect(huawei.open).toBe(false);
    expect(screen.getByRole("button",{name:"华为（已选中）"}).getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button",{name:"添加小米"}));
    const xiaomi=document.getElementById("profile-account-xiaomi") as HTMLDetailsElement;
    expect(xiaomi.open).toBe(true);
    expect(huawei.open).toBe(false);
    fireEvent.click(huawei.querySelector("summary")!);
    expect(huawei.open).toBe(true);
    expect(xiaomi.open).toBe(true);
    expect(screen.getByDisplayValue("保留备注")).toBeTruthy();
    expect(screen.getByText("2 个账号")).toBeTruthy();
    expect(api.mock.calls.some(c=>c[0]==="SaveProfile")).toBe(false);
  });
  it("未选择配置时不展示流程，管理入口跳转商店配置",async()=>{
    render(<App/>);
    await screen.findByRole("button",{name:"管理配置"});
    expect(screen.queryByRole("list",{name:"发布流程"})).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"管理配置"}));
    await screen.findByRole("button",{name:"＋ 创建商店配置"});
  });
  it("成功创建后清除旧筛选和分页，新任务立即可见",async()=>{
    render(<App/>);
    await screen.findByRole("radiogroup",{name:"商店配置"});
    await waitFor(()=>expect(api).toHaveBeenCalledWith("ListProfiles"));
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    fireEvent.click(screen.getByRole("button",{name:"需处理"}));
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="QueryHistory" && c[1].quick==="attention")).toBe(true));
    fireEvent.click(screen.getByRole("button",{name:"下一页"}));
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="QueryHistory" && c[1].offset===20)).toBe(true));
    await openPublishForm();
    fireEvent.click(screen.getByRole("button",{name:"确认并正式发布"}));
    await screen.findByRole("button",{name:/新发布任务/});
    expect(screen.getByRole("button",{name:"全部"}).getAttribute("aria-pressed")).toBe("true");
    expect(api.mock.calls.filter(c=>c[0]==="QueryHistory").at(-1)?.[1]).toMatchObject({quick:"",kind:"",offset:0});
    expect(api).toHaveBeenCalledWith("StartPublish",expect.objectContaining({profile_id:"p",dry_run:false,stores:["huawei"]}));
  });
  it("普通页面切换和创建失败不清空历史筛选",async()=>{
    render(<App/>);
    await screen.findByRole("radiogroup",{name:"商店配置"});
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    fireEvent.click(screen.getByRole("button",{name:"需处理"}));
    await openPublishForm();
    api.mockImplementationOnce(async()=>{throw new Error("创建失败");});
    fireEvent.click(screen.getByRole("button",{name:"确认并正式发布"}));
    await screen.findByText(/创建失败/);
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    expect(screen.getByRole("button",{name:"需处理"}).getAttribute("aria-pressed")).toBe("true");
    expect(created).toBe(false);
  });
});
