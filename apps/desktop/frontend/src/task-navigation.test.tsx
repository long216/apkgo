// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import App from "./App";
import type { HistoryQuery, HistorySummary } from "./history-model";
import { mockNativeDialog } from "./test-dialog";

mockNativeDialog();

const api=vi.fn();
let created=false;
let checked=false;
let checkedRequest:unknown;
const profile={id:"p",name:"测试配置",channels:[{store:"huawei",account:"测试账号",credentials:{}}]};
const old={id:"old",profile_id:"p",profile_name:"旧任务",kind:"publish",state:"failed",created_at:"2026-10-19T01:00:00Z",activity_at:"2026-10-19T01:00:00Z",accounts:[],records:1,active_id:"",cancelling:false,preflight_id:"",watching:false,attention:true} as HistorySummary;
const fresh={...old,id:"new",profile_name:"新发布任务",state:"running",attention:false};
const passedAttempt = {store:"huawei",account:"测试账号",state:"succeeded"};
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
      case "WorkspaceJobs":return checked?[{id:"check",kind:"publish",state:"succeeded",request:checkedRequest,attempts:[passedAttempt],created_at:"2026-10-19T02:00:00Z"}]:[];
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

async function openProfiles() {
  const button = screen.getByRole("button", {name:"商店配置"});
  await waitFor(() => expect(button).toHaveProperty("disabled", false));
  fireEvent.click(button);
}

async function fillPublishForm(){
  fireEvent.click(screen.getByRole("button",{name:"新建任务"}));
  expect(screen.queryByRole("tab",{name:"审核查询"})).toBeNull();
  const [chooseFile] = await screen.findAllByRole("button", {name:"选择文件"});
  await waitFor(() => expect(chooseFile).toHaveProperty("disabled", false));
  fireEvent.click(chooseFile);
  expect(screen.queryByRole("list",{name:"发布流程"})).toBeNull();
  await screen.findByText("com.example.test · 1.0 (1)");
  fireEvent.change(screen.getByPlaceholderText("描述此次版本更新内容"),{target:{value:"测试更新"}});
}
async function openPublishForm(){
  await fillPublishForm();
  fireEvent.click(screen.getByRole("button",{name:"执行预检查"}));
  return screen.findByRole("dialog", {name:"发布前最终核对"});
}
describe("新任务进入历史",()=>{
  it("在新建任务页再次点击侧栏保留发布表单和已通过的预检查", async () => {
    render(<App/>);
    const dialog = await openPublishForm();
    fireEvent.click(within(dialog).getByRole("button", {name:"返回修改"}));
    fireEvent.click(screen.getByRole("button", {name: "新建任务", current: "page"}));
    expect(screen.getByRole("combobox", {name: "商店配置"})).toHaveProperty("value", "p");
    expect(screen.getByTitle("/local/test.apk")).toBeTruthy();
    expect(screen.getByDisplayValue("测试更新")).toBeTruthy();
    expect(screen.getByRole("button", {name: "查看预检查结果"})).toHaveProperty("disabled", false);
    expect(api.mock.calls.some(([method]) => method === "Confirm")).toBe(false);
  });
  it("关闭结果后可打开原检查，修改说明后才启动新检查", async () => {
    render(<App/>);
    const result = await openPublishForm();
    fireEvent(result, new Event("cancel", {cancelable: true}));
    expect(screen.queryByRole("dialog")).toBeNull();
    const reopen = screen.getByRole("button", {name:"查看预检查结果"});
    expect(document.activeElement).toBe(reopen);
    expect(within(reopen.closest("footer")!).getAllByRole("button")).toEqual([reopen]);
    fireEvent.click(reopen);
    const reopened = await screen.findByRole("dialog", {name:"发布前最终核对"});
    expect(document.activeElement).toBe(within(reopened).getByRole("heading", {name:"发布前最终核对"}));
    expect(api.mock.calls.filter(([method]) => method === "StartPublish")).toHaveLength(1);
    fireEvent.click(within(reopened).getByRole("button", {name:"返回修改"}));
    fireEvent.change(screen.getByRole("textbox", {name:"国内更新说明"}), {target:{value:"修改后的说明"}});
    expect(screen.queryByRole("button", {name:"查看预检查结果"})).toBeNull();
    fireEvent.click(screen.getByRole("button", {name:"执行预检查"}));
    await screen.findByRole("dialog", {name:"发布前最终核对"});
    expect(api.mock.calls.filter(([method]) => method === "StartPublish")).toHaveLength(2);
    expect(checkedRequest).toMatchObject({notes:"修改后的说明",dry_run:true});
  });
  it("执行中的检查显示进度，关闭再打开后仍能取消", async () => {
    const impl = api.getMockImplementation()!;
    let state = "running";
    api.mockImplementation((method: string, ...args: unknown[]) => {
      if (method === "WorkspaceJobs" && checked) {
        return Promise.resolve([{
          id:"check", kind:"publish", state, request:checkedRequest,
          attempts:[{...passedAttempt,state}],
        }]);
      }
      if (method === "CancelPublish") {
        state = "cancelled";
        return Promise.resolve();
      }
      return impl(method, ...args);
    });
    render(<App/>);
    await fillPublishForm();
    fireEvent.click(screen.getByRole("button", {name:"执行预检查"}));
    const progress = await screen.findByRole("dialog", {name:"正在执行预检查"});
    await within(progress).findByText("已检查 0 / 1 个账号");
    expect(within(progress).getByRole("progressbar", {name:"预检查进度"})).toBeTruthy();
    fireEvent.click(within(progress).getByRole("button", {name:"关闭预检查弹框"}));
    fireEvent.click(screen.getByRole("button", {name:"查看预检查进度"}));
    fireEvent.click(within(await screen.findByRole("dialog", {name:"正在执行预检查"})).getByRole("button", {name:"取消预检查"}));
    const cancelled = await screen.findByRole("dialog", {name:"预检查已取消"});
    expect(api).toHaveBeenCalledWith("CancelPublish", "check");
    expect(within(cancelled).queryByRole("button", {name:"确认并发布"})).toBeNull();
    fireEvent.click(within(cancelled).getByRole("button", {name:"返回修改"}));
    expect(screen.getByRole("button", {name:"重新预检查"})).toHaveProperty("disabled", false);
  });
  it("通过侧栏往返三个页面后保留安装包、目标账号、上架时间和预检查", async () => {
    render(<App/>);
    await fillPublishForm();
    const toggle = screen.getByRole("switch", {name: "定时上架"});
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    expect(screen.queryByRole("grid")).toBeNull();
    const subtitle = /可为支持定时的商店设置上架时间。华为 不支持定时，将立即发布。/;
    expect(screen.getByText(subtitle)).toBeTruthy();
    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(toggle.getAttribute("aria-describedby")).toBe(screen.getByText(subtitle).id);
    expect(screen.getByRole("button", {name: "执行预检查"})).toHaveProperty("disabled", true);
    expect(screen.queryByRole("grid")).toBeNull();
    const date = screen.getByRole("button", {name: "上架日期"});
    fireEvent.click(date);
    fireEvent.keyDown(screen.getByRole("dialog", {name: "选择上架日期"}), {key: "Escape"});
    expect(screen.queryByRole("grid")).toBeNull();
    expect(document.activeElement).toBe(date);
    fireEvent.click(date);
    fireEvent.click(screen.getByRole("button", {name: "前往下个月"}));
    const nextMonth = new Date();
    nextMonth.setDate(1);
    nextMonth.setMonth(nextMonth.getMonth() + 1);
    nextMonth.setHours(10, 35, 0, 0);
    fireEvent.click(within(screen.getByRole("grid")).getAllByRole("button")[0]);
    expect(screen.queryByRole("grid")).toBeNull();
    fireEvent.change(screen.getByLabelText(/上架时间/), {target: {value: "10:35"}});
    fireEvent.click(screen.getByRole("button", {name: "执行预检查"}));
    fireEvent.click(within(await screen.findByRole("dialog", {name:"发布前最终核对"})).getByRole("button", {name:"返回修改"}));
    for (const page of ["商店配置", "任务与历史", "设置"]) {
      fireEvent.click(screen.getByRole("button", {name: page}));
      await screen.findByRole("heading", {name: page, level: 1});
      expect(screen.queryByRole("dialog", {name: "发布前最终核对"})).toBeNull();
      fireEvent.click(screen.getByRole("button", {name: "新建任务"}));
      await screen.findByRole("heading", {name: "新建任务", level: 1});
      expect(screen.getByRole("combobox", {name: "商店配置"})).toHaveProperty("value", "p");
      expect(screen.getByRole("checkbox", {name: /选择发布账号/})).toHaveProperty("checked", true);
      expect(screen.getByTitle("/local/test.apk")).toBeTruthy();
      expect(screen.getByDisplayValue("测试更新")).toBeTruthy();
      expect(screen.getByLabelText(/上架时间/)).toHaveProperty("value", "10:35");
      expect(screen.getByRole("button", {name: "查看预检查结果"})).toHaveProperty("disabled", false);
    }
    expect(checkedRequest).toMatchObject({release_time: nextMonth.toISOString()});
    fireEvent.click(screen.getByRole("button", {name:"收起定时设置"}));
    expect(toggle.getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByLabelText(/上架时间/)).toBeNull();
    expect(screen.getByRole("button", {name:"查看预检查结果"})).toHaveProperty("disabled", false);
    fireEvent.click(screen.getByRole("button", {name:"展开定时设置"}));
    expect(screen.getByLabelText(/上架时间/)).toHaveProperty("value", "10:35");
    fireEvent.click(toggle);
    expect(screen.getByText(subtitle)).toBeTruthy();
    expect(screen.queryByRole("grid")).toBeNull();
    expect(screen.queryByRole("button", {name: "查看预检查结果"})).toBeNull();
    fireEvent.click(screen.getByRole("button", {name: "执行预检查"}));
    await waitFor(() => expect(checkedRequest).toMatchObject({release_time: ""}));
    expect(api.mock.calls.filter(([method]) => method === "PublishProfile")).toHaveLength(1);
    expect(api.mock.calls.some(([method]) => method === "Confirm")).toBe(false);
  });
  it("在管理配置中保存当前账号后保留草稿，按最新配置重新预检查", async () => {
    const impl = api.getMockImplementation()!;
    api.mockImplementation((method: string, ...args: unknown[]) => {
      if (method === "EditProfile") return Promise.resolve(profile);
      if (method === "SaveProfile") return Promise.resolve(profile.id);
      return impl(method, ...args);
    });
    render(<App/>);
    const dialog = await openPublishForm();
    fireEvent.click(within(dialog).getByRole("button", {name:"返回修改"}));
    await openProfiles();
    fireEvent.click(await screen.findByRole("button", {name: "编辑"}));
    fireEvent.click(await screen.findByRole("button", {name: "添加小米"}));
    fireEvent.click(screen.getByRole("button", {name: "保存配置"}));
    await screen.findByRole("button", {name: "编辑"});
    fireEvent.click(screen.getByRole("button", {name: "新建任务"}));
    expect(await screen.findByRole("checkbox", {name: /选择发布账号 小米/})).toHaveProperty("checked", false);
    expect(screen.getByRole("checkbox", {name: /选择发布账号 华为/})).toHaveProperty("checked", true);
    expect(screen.getByTitle("/local/test.apk")).toBeTruthy();
    expect(screen.getByDisplayValue("测试更新")).toBeTruthy();
    expect(screen.getByRole("button", {name: "执行预检查"})).toHaveProperty("disabled", false);
  });
  it("新建任务仅提交安装包和发布参数", async () => {
    render(<App/>);
    const review = await openPublishForm();
    expect(screen.queryByText("高级发布选项")).toBeNull();
    expect(screen.queryByText("商店资料")).toBeNull();
    expect(within(review).getByText("1 个账号预检查通过")).toBeTruthy();
    expect(screen.queryByRole("heading", {name:"预检查"})).toBeNull();
    const details = within(review).getByText("查看账号、包名与预检查明细").closest("details")!;
    expect(details.open).toBe(false);
    fireEvent.click(details.querySelector("summary")!);
    expect(details.open).toBe(true);
    expect(within(details).getByText("检查完成")).toBeTruthy();
    expect(checkedRequest).not.toHaveProperty("listing");
    fireEvent.click(within(review).getByRole("button",{name:"确认并发布"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("StartPublish",expect.objectContaining({dry_run:false,preflight_id:"check"})));
    expect(api.mock.calls.some(([method]) => method === "Confirm")).toBe(false);
    expect(api.mock.calls.filter(([name])=>name==="StartPublish").every(([,req])=>!("listing" in req))).toBe(true);
  });
  it("预检查部分失败时直接列出失败账号及原因", async () => {
    const impl = api.getMockImplementation()!;
    api.mockImplementation((method: string, ...args: unknown[]) => {
      if (method === "PublishProfile") {
        const channels = [...profile.channels, {store:"xiaomi",account:"另一账号",credentials:{}}];
        return Promise.resolve({...profile, channels});
      }
      if (method === "WorkspaceJobs" && checked) {
        const failure = {store:"xiaomi",account:"另一账号",state:"failed",error:"凭证已失效"};
        return Promise.resolve([{id:"check",kind:"publish",state:"partial_failed",request:checkedRequest,attempts:[passedAttempt,failure]}]);
      }
      return impl(method, ...args);
    });
    render(<App/>);
    await fillPublishForm();
    fireEvent.click(screen.getByRole("button", {name:"执行预检查"}));
    const result = await screen.findByRole("dialog", {name:"预检查未通过"});
    expect(within(result).getByText("凭证已失效")).toBeTruthy();
    expect(within(result).getByText("另一账号")).toBeTruthy();
    const passed = within(result).getByText("查看 1 个通过账号").closest("details")!;
    expect(passed.open).toBe(false);
    expect(within(passed).getByText("测试账号")).toBeTruthy();
    expect(screen.queryByRole("heading", {name:"发布前最终核对"})).toBeNull();
    expect(within(result).queryByRole("button", {name:"确认并发布"})).toBeNull();
    fireEvent.click(within(result).getByRole("button", {name:"返回修改"}));
    expect(screen.getByRole("button", {name:"重新预检查"})).toHaveProperty("disabled", false);
    expect(api.mock.calls.filter(([method]) => method === "StartPublish")).toHaveLength(1);
  });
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
    await screen.findByRole("combobox",{name:"商店配置"});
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
  it("后台运行设置默认开启，切换后自动保存",async()=>{
    const impl=api.getMockImplementation()!;
    api.mockImplementation((method:string,...args:unknown[])=>method==="SetCloseToTray"?Promise.resolve():impl(method,...args));
    render(<App/>);
    await screen.findByRole("combobox",{name:"商店配置"});
    await waitFor(()=>expect(screen.getByRole("button",{name:"设置"})).toHaveProperty("disabled",false));
    fireEvent.click(screen.getByRole("button",{name:"设置"}));
    const toggle=await screen.findByRole("checkbox",{name:/关闭窗口后继续后台运行/});
    expect(toggle).toHaveProperty("checked",true);
    fireEvent.click(toggle);
    await waitFor(()=>expect(toggle).toHaveProperty("checked",false));
    expect(api).toHaveBeenCalledWith("SetCloseToTray",false);
    fireEvent.click(screen.getByRole("button",{name:"新建任务"}));
    await screen.findByRole("combobox",{name:"商店配置"});
    fireEvent.click(screen.getByRole("button",{name:"设置"}));
    expect(await screen.findByRole("checkbox",{name:/关闭窗口后继续后台运行/})).toHaveProperty("checked",false);
    expect(screen.getByRole("button",{name:"退出软件"})).toBeTruthy();
  });
  it("切换商店配置时保留未确认丢弃的草稿",async()=>{
    const impl=api.getMockImplementation()!;
    let allowSwitch=false;
    api.mockImplementation((method:string,...args:unknown[])=>{
      if(method==="ListProfiles")return Promise.resolve([{id:"p",name:"测试配置",channels:1},{id:"p2",name:"另一配置",channels:1}]);
      if(method==="PublishProfile")return Promise.resolve({...profile,id:args[0],name:args[0]==="p"?"测试配置":"另一配置"});
      if(method==="Confirm")return Promise.resolve(allowSwitch);
      return impl(method,...args);
    });
    render(<App/>);
    const picker = await screen.findByRole("combobox", {name:"商店配置"});
    await screen.findByPlaceholderText("描述此次版本更新内容");
    expect(picker).toHaveProperty("value", "p");
    expect(api).toHaveBeenCalledWith("PublishProfile", "p");
    fireEvent.change(picker, {target:{value:"p2"}});
    await waitFor(()=>expect(picker).toHaveProperty("disabled",false));
    expect(picker).toHaveProperty("value","p2");
    expect(api.mock.calls.some(([method])=>method==="Confirm")).toBe(false);
    fireEvent.change(picker, {target:{value:"p"}});
    await waitFor(()=>expect(picker).toHaveProperty("disabled",false));
    expect(picker).toHaveProperty("value","p");
    fireEvent.change(screen.getByPlaceholderText("描述此次版本更新内容"),{target:{value:"保留发布内容"}});
    fireEvent.change(picker, {target:{value:"p2"}});
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="Confirm")).toBe(true));
    await waitFor(()=>expect(picker).toHaveProperty("disabled",false));
    expect(picker).toHaveProperty("value","p");
    expect(screen.getByDisplayValue("保留发布内容")).toBeTruthy();
    allowSwitch=true;
    fireEvent.change(picker, {target:{value:"p2"}});
    await waitFor(()=>expect(picker).toHaveProperty("disabled",false));
    expect(picker).toHaveProperty("value","p2");
    expect(screen.queryByDisplayValue("保留发布内容")).toBeNull();
    expect(screen.getByPlaceholderText("描述此次版本更新内容")).toHaveProperty("value", "优化部分细节,提升用户体验。");
    await openProfiles();
    await screen.findByRole("heading", {name:"商店配置", level:1});
    fireEvent.click(screen.getByRole("button", {name:"新建任务"}));
    expect(await screen.findByRole("combobox", {name:"商店配置"})).toHaveProperty("value","p2");
  });
  it("商店配置列表没有发布及单项导出入口，设置保留导入导出",async()=>{
    render(<App/>);
    await openProfiles();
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
    await openProfiles();
    fireEvent.click(await screen.findByRole("button",{name:"删除"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("Confirm","删除此配置及其中的凭证？历史记录将保留。"));
    expect(api.mock.calls.some(c=>c[0]==="DeleteProfile")).toBe(false);
    expect(screen.getByRole("button",{name:"编辑"})).toBeTruthy();
  });
  it("新增商店后重复点击保留账号，明确移除后可重新添加", async () => {
    render(<App/>);
    await openProfiles();
    fireEvent.click(await screen.findByRole("button", {name: "＋ 创建商店配置"}));
    expect(screen.queryByRole("button", {name: "添加自定义脚本"})).toBeNull();
    fireEvent.click(screen.getByRole("button", {name: "添加华为"}));
    fireEvent.change(screen.getByRole("textbox", {name: "账号备注"}), {target: {value: "公司账号"}});
    fireEvent.click(screen.getByRole("button", {name: "华为（已选中）"}));
    expect(screen.getByDisplayValue("公司账号")).toBeTruthy();
    expect(screen.getByRole("heading", {name:"商店与账号 1 个账号"})).toBeTruthy();
    fireEvent.click(screen.getByRole("button", {name: "移除账号"}));
    expect(screen.getByRole("heading", {name:"商店与账号 0 个账号"})).toBeTruthy();
    fireEvent.click(screen.getByRole("button", {name: "添加华为"}));
    expect(screen.getByRole("textbox", {name: "账号备注"})).toHaveProperty("value", "");
    expect(api.mock.calls.some(c => c[0] === "SaveProfile")).toBe(false);
  });
  it("点击已选商店展开所有账号，不触发确认；单独移除并保存后保留另一账号及凭证", async () => {
    const impl = api.getMockImplementation()!;
    const channels = [
      {store: "huawei.old", account: "旧账号甲", credentials: {client_id: "OLD_A"}},
      {store: "huawei.other", account: "旧账号乙", credentials: {client_id: "OLD_B"}},
    ];
    api.mockImplementation((method: string, ...args: unknown[]) => {
      if (method === "EditProfile") return Promise.resolve({...profile, channels});
      if (method === "SaveProfile") return Promise.resolve(profile.id);
      return impl(method, ...args);
    });
    render(<App/>);
    await openProfiles();
    fireEvent.click(await screen.findByRole("button", {name: "编辑"}));
    const store = await screen.findByRole("button", {name: "华为（已选中）"});
    expect(store.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(store);
    const [first, second] = channels.map(c => document.getElementById(`profile-account-${c.store}`)!);
    expect(first).toHaveProperty("open", true);
    expect(second).toHaveProperty("open", true);
    expect(screen.getByText("配置已保存")).toBeTruthy();
    expect(api.mock.calls.some(c => c[0] === "Confirm")).toBe(false);
    fireEvent.click(within(first).getByRole("button", {name: "移除账号"}));
    expect(first.isConnected).toBe(false);
    expect(second.isConnected).toBe(true);
    expect(api.mock.calls.some(c => c[0] === "SaveProfile")).toBe(false);
    fireEvent.click(screen.getByRole("button", {name: "保存配置"}));
    await waitFor(() => expect(api).toHaveBeenCalledWith("SaveProfile", {...profile, channels: [channels[1]]}));
  });
  it("预检查失败显示对应渠道与失败原因，禁止正式发布", async () => {
    const impl = api.getMockImplementation()!;
    api.mockImplementation((method: string, ...args: unknown[]) => {
      if (method === "WorkspaceJobs" && checked) return Promise.resolve([{
        id: "check", kind: "publish", request: checkedRequest, state: "failed",
        attempts: [{store: "huawei", account: "测试账号", state: "failed", category: "auth_failed", error: "商店拒绝访问"}],
      }]);
      return impl(method, ...args);
    });
    render(<App/>);
    await fillPublishForm();
    fireEvent.click(screen.getByRole("button", {name: "执行预检查"}));
    const card = await screen.findByRole("dialog", {name: "预检查未通过"});
    expect(within(card).getByText("华为")).toBeTruthy();
    expect(within(card).getByText("测试账号")).toBeTruthy();
    expect(within(card).getByText("商店拒绝访问")).toBeTruthy();
    expect(within(card).queryByRole("button", {name: "确认并发布"})).toBeNull();
    expect(within(card).getByRole("button", {name: "返回修改"})).toBeTruthy();
  });
  it("诊断结果支持取消，并在结束后展示账号的检查原因", async () => {
    const impl = api.getMockImplementation()!;
    let state = "running";
    api.mockImplementation((method: string, ...args: unknown[]) => {
      if (method === "EditProfile") return Promise.resolve(profile);
      if (method === "SaveProfile") return Promise.resolve(profile.id);
      if (method === "DiagnosePackage") return Promise.resolve("diag");
      if (method === "CancelPublish") { state = "cancelled"; return Promise.resolve(); }
      if (method === "WorkspaceJobs" && (args[0] as string[]).includes("diag")) {
        return Promise.resolve([{id: "diag", kind: "diagnose", state, request: {}, attempts: [
          {store: "huawei", account: "测试账号", state, error: state === "cancelled" ? "用户已取消检查" : ""},
        ]}]);
      }
      return impl(method, ...args);
    });
    render(<App/>);
    await openProfiles();
    fireEvent.click(await screen.findByRole("button", {name: "编辑"}));
    fireEvent.click(await screen.findByRole("button", {name: "华为（已选中）"}));
    fireEvent.click(screen.getByRole("button", {name: "保存并诊断凭证"}));
    const cancel = await screen.findByRole("button", {name: "取消任务"});
    fireEvent.click(cancel);
    await screen.findByText("用户已取消检查");
    expect(api).toHaveBeenCalledWith("CancelPublish", "diag");
    expect(screen.queryByRole("button", {name: "取消任务"})).toBeNull();
  });
  it("已选账号独立展开折叠，内容保留",async()=>{
    render(<App/>);
    await openProfiles();
    fireEvent.click(await screen.findByRole("button",{name:"＋ 创建商店配置"}));
    fireEvent.click(screen.getByRole("button",{name:"添加华为"}));
    const huawei=document.getElementById("profile-account-huawei") as HTMLDetailsElement;
    expect(huawei.open).toBe(true);
    fireEvent.change(screen.getByRole("textbox",{name:"账号备注"}),{target:{value:"保留备注"}});
    fireEvent.click(huawei.querySelector("summary")!);
    expect(huawei.open).toBe(false);
    expect(screen.getByRole("button",{name:"华为（已选中）"}).getAttribute("aria-expanded")).toBe("false");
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
  it("新建任务只显示配置选择器，侧栏可进入商店配置",async()=>{
    render(<App/>);
    await screen.findByRole("combobox",{name:"商店配置"});
    expect(screen.queryByRole("list",{name:"发布流程"})).toBeNull();
    expect(screen.queryByRole("button", {name:"管理配置"})).toBeNull();
    await openProfiles();
    await screen.findByRole("button",{name:"＋ 创建商店配置"});
  });
  it("成功创建后清除旧筛选和分页，新任务立即可见",async()=>{
    render(<App/>);
    await screen.findByRole("combobox",{name:"商店配置"});
    await waitFor(()=>expect(api).toHaveBeenCalledWith("ListProfiles"));
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    fireEvent.click(screen.getByRole("button",{name:"需处理"}));
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="QueryHistory" && c[1].quick==="attention")).toBe(true));
    fireEvent.click(screen.getByRole("button",{name:"下一页"}));
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="QueryHistory" && c[1].offset===20)).toBe(true));
    const dialog = await openPublishForm();
    fireEvent.click(within(dialog).getByRole("button",{name:"确认并发布"}));
    await screen.findByRole("button",{name:/新发布任务/});
    expect(screen.getByRole("button",{name:"全部"}).getAttribute("aria-pressed")).toBe("true");
    expect(api.mock.calls.filter(c=>c[0]==="QueryHistory").at(-1)?.[1]).toMatchObject({quick:"",kind:"",offset:0});
    expect(api).toHaveBeenCalledWith("StartPublish",expect.objectContaining({profile_id:"p",dry_run:false,stores:["huawei"]}));
    fireEvent.click(screen.getByRole("button", {name:"新建任务"}));
    const picker = await screen.findByRole("combobox", {name:"商店配置"});
    await waitFor(()=>expect(picker).toHaveProperty("value","p"));
    expect(screen.queryByTitle("/local/test.apk")).toBeNull();
  });
  it("普通页面切换和创建失败不清空历史筛选",async()=>{
    render(<App/>);
    await screen.findByRole("combobox",{name:"商店配置"});
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    fireEvent.click(screen.getByRole("button",{name:"需处理"}));
    const dialog = await openPublishForm();
    api.mockImplementationOnce(async()=>{throw new Error("创建失败");});
    fireEvent.click(within(dialog).getByRole("button",{name:"确认并发布"}));
    expect((await within(dialog).findByRole("alert")).textContent).toContain("创建失败");
    fireEvent.click(within(dialog).getByRole("button", {name:"返回修改"}));
    expect(screen.getByRole("button", {name:"执行预检查"})).toHaveProperty("disabled", false);
    fireEvent.click(screen.getByRole("button",{name:"任务与历史"}));
    await screen.findByRole("button",{name:/旧任务/});
    expect(screen.getByRole("button",{name:"需处理"}).getAttribute("aria-pressed")).toBe("true");
    expect(created).toBe(false);
  });
});
