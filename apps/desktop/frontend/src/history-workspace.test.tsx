// @vitest-environment jsdom
import { afterEach, beforeEach, describe,expect,it,vi } from "vitest";
import { cleanup,fireEvent,render,screen,waitFor } from "@testing-library/react";
import { HistoryWorkspace } from "./HistoryWorkspace";
import type { HistorySummary } from "./history-model";
import type { Attempt, Job, ReviewStatus } from "./types";

const attempt: Attempt = {store:"huawei.company",region:"domestic",account:"公司",state:"failed",phase:"",bytes:0,total:0,error:"凭证被拒绝",duration_ms:0,category:"",external_id:""};
const item = {id:"root",profile_id:"p",profile_name:"测试应用",kind:"publish",state:"partial_failed",created_at:"2026-10-19T00:00:00Z",activity_at:"2026-10-19T00:00:00Z",accounts:[{job_id:"live",package_name:"com.example",attempt}],records:2,active_id:"",cancelling:false,preflight_id:"",watching:false,attention:true} as HistorySummary;
const record = {id:"live",profile_name:"测试应用",kind:"publish",state:"failed",created_at:item.created_at,request:{profile_id:"p",stores:[attempt.store],bindings:{[attempt.store]:"domestic"},packages:{domestic:{package_name:"com.example",path:"/local/file.apk"}},notes:"修复问题",timeout_seconds:600,dry_run:false},attempts:[attempt]} as Job;
const api=vi.fn();
let currentItem:HistorySummary;
beforeEach(()=>{
  currentItem=structuredClone(item);
  api.mockReset();
  api.mockImplementation(async(method:string,...args:unknown[])=>{
    if(method==="QueryHistory"){const q=args[0] as {offset:number};return {total:21,items:q.offset?[{...currentItem,id:"second",profile_name:"第二页任务"}]:[currentItem]};}
    if(method==="HistoryDetails")return [record];
    if(method==="Confirm")return true;
    return "new-job";
  });
  window.go={main:{App:new Proxy({}, {get:(_target,method)=> (...args:unknown[])=>api(String(method),...args)})}};
  window.runtime={EventsOn:()=>()=>{}};
});
afterEach(()=>{cleanup();delete window.go;delete window.runtime;});
const props={enabled:true,profiles:[],schemas:[],busy:false,active:false,perform:async(fn:()=>Promise<void>)=>{await fn();},refresh:async()=>{}};
describe("任务历史按需加载",()=>{
  const oldReview:ReviewStatus = {state:"unsupported", detail:"该商店尚不支持审核状态查询", error:"", watching:false,
    pending:false, checking:false, checked_at:"2026-10-19T00:00:00Z", next_check_at:"", version_code:0, version_name:""};
  async function openOldSubmission(store:string, track?:string, code?:number) {
    currentItem={...item,accounts:[{...item.accounts[0],attempt:{...item.accounts[0].attempt,store,track,
      submitted_version_code:code,state:"succeeded",error:"",review:oldReview}}]};
    render(<HistoryWorkspace {...props}/>);
    fireEvent.click(await screen.findByRole("button",{name:/测试应用/}));
  }
  it("旧 Google Play 记录只补缺失的轨道，账号和原构建号保持不变",async()=>{
    await openOldSubmission("googleplay.company",undefined,42);
    expect(screen.queryByText("不支持审核查询")).toBeNull();
    expect(screen.queryByRole("button",{name:"恢复监听"})).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:"立即查询"}));
    const track=screen.getByLabelText("提交时的轨道") as HTMLInputElement;
    expect(track.value).toBe("");
    expect(screen.queryByRole("spinbutton")).toBeNull();
    const submit=screen.getByRole("button",{name:"保存并查询"}) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);
    fireEvent.change(track,{target:{value:" closed-beta "}});
    fireEvent.click(submit);
    await waitFor(()=>expect(api).toHaveBeenCalledWith("RefreshGooglePlayAudit","live","googleplay.company","closed-beta",42));
    expect(api.mock.calls.some(([op])=>op==="SetAuditWatching")).toBe(false);
  });
  it("已知轨道只补版本号，校验范围，取消时不查询",async()=>{
    await openOldSubmission("googleplay","beta");
    fireEvent.click(screen.getByRole("button",{name:"立即查询"}));
    expect(screen.queryByLabelText("提交时的轨道")).toBeNull();
    const code=screen.getByRole("spinbutton");
    const submit=screen.getByRole("button",{name:"保存并查询"}) as HTMLButtonElement;
    for (const bad of ["0","-2","2.5","2147483648"]) {
      fireEvent.change(code,{target:{value:bad}});
      expect(submit.disabled).toBe(true);
    }
    fireEvent.change(code,{target:{value:"42"}});
    fireEvent.click(screen.getByRole("button",{name:"取消"}));
    expect(api.mock.calls.some(([op])=>op==="RefreshGooglePlayAudit")).toBe(false);
    fireEvent.click(screen.getByRole("button",{name:"立即查询"}));
    fireEvent.change(screen.getByRole("spinbutton"),{target:{value:"43"}});
    fireEvent.click(screen.getByRole("button",{name:"保存并查询"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("RefreshGooglePlayAudit","live","googleplay","beta",43));
  });
  it("已有提交轨道与构建号的 Google Play 记录可直接刷新",async()=>{
    await openOldSubmission("googleplay.company","production",42);
    fireEvent.click(screen.getByRole("button",{name:"立即查询"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("RefreshAudit","live","googleplay.company"));
    expect(screen.queryByRole("form")).toBeNull();
  });
  it("其他渠道的 unsupported 记录保持只读",async()=>{
    await openOldSubmission("fir");
    expect(screen.getByText("不支持审核查询")).toBeTruthy();
    expect(screen.queryByRole("button",{name:"立即查询"})).toBeNull();
  });
  it("待确认中提交最后一个账号后，保留任务和实时进度直到切换筛选",async()=>{
    const pre={...record,id:"pre",state:"succeeded",request:{...record.request,dry_run:true}};
    currentItem={...item,preflight_id:"pre",accounts:[{...item.accounts[0],preflight_id:"pre",retry_check:{job_id:pre.id,attempt:{...attempt,state:"succeeded",error:""}}}]};
    let progress:((e:unknown)=>void)|undefined;
    window.runtime={EventsOn:(name:string,handler:(e:unknown)=>void)=>{if(name==="job.progress")progress=handler;return ()=>{};}};
    api.mockImplementation(async(method:string,...args:unknown[])=>{
      if(method==="QueryHistory"){
        const q=args[0] as {quick:string;keep_id?:string};
        if(q.quick==="confirm" && !currentItem.preflight_id)return {total:0,items:[],retained:q.keep_id===item.id?currentItem:undefined};
        return {total:1,items:[currentItem]};
      }
      if(method==="HistoryDetails")return [pre,record];
      if(method==="Confirm")return true;
      if(method==="StartPublish"){
        currentItem={...currentItem,kind:"publish",state:"running",preflight_id:"",active_id:"new-live",accounts:[{...item.accounts[0],job_id:"new-live",attempt:{...item.accounts[0].attempt,state:"running",error:""}}]};
        return "new-live";
      }
      return undefined;
    });
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");fireEvent.click(screen.getByRole("button",{name:"待确认"}));
    fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    fireEvent.click(await screen.findByRole("button",{name:/提交 huawei/}));
    await screen.findByText(/当前操作的任务已不在本页筛选结果中/);
    expect(screen.getByRole("button",{name:/测试应用/}).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByRole("button",{name:"取消任务"})).toBeTruthy();
    progress?.({job_id:"new-live",store:attempt.store,phase:"uploading",bytes:10,total:20});
    await waitFor(()=>expect(screen.getByRole("progressbar").getAttribute("value")).toBe("10"));
    fireEvent.click(screen.getByRole("button",{name:"全部"}));
    await waitFor(()=>expect(screen.queryByText(/当前操作的任务已不在本页筛选结果中/)).toBeNull());
    expect(screen.getAllByRole("button",{name:/测试应用/})).toHaveLength(1);
  });
  it("成功旧发布即使没有审核缓存，也可以查询或开始监听",async()=>{
    currentItem={...item,state:"succeeded",accounts:[{job_id:"live",package_name:"com.example",attempt:{...attempt,state:"succeeded"}}]} as HistorySummary;
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");
    fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    expect(screen.getAllByRole("columnheader")).toHaveLength(4);
    expect(screen.getByRole("columnheader",{name:"审核与操作"})).toBeTruthy();
    expect(screen.getByRole("button",{name:"立即查询"}).closest("td")).toBe(screen.getByText("尚未查询").closest("td"));
    expect(screen.getByRole("button",{name:"开始监听"}).closest("td")).toBe(screen.getByText("尚未查询").closest("td"));
    fireEvent.click(screen.getByRole("button",{name:"开始监听"}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("SetAuditWatching","live",attempt.store,true));
  });
  it("列表只读摘要，展开保留参数与操作，不显示执行过程",async()=>{
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");
    expect(api.mock.calls.some(c=>c[0]==="HistoryDetails")).toBe(false);
    expect(screen.queryByRole("textbox")).toBeNull();
    expect(screen.queryByRole("combobox")).toBeNull();
    expect(screen.queryByRole("button",{name:"重置"})).toBeNull();
    expect(screen.queryByText(/\d+ 个任务/)).toBeNull();
    expect(screen.queryByText("读取商店资料")).toBeNull();
    fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    fireEvent.click(await screen.findByText("查看任务参数"));
    expect(screen.getByText("修复问题")).toBeTruthy();
    expect(screen.queryByText(/超时.*秒|正常审核后上架/)).toBeNull();
    expect(api.mock.calls.filter(c=>c[0]==="HistoryDetails")).toHaveLength(1);
    expect(screen.queryByText(/查看执行过程/)).toBeNull();
    expect(document.querySelector(".history-timeline")).toBeNull();
    expect(screen.queryByRole("checkbox")).toBeNull();
    expect(screen.queryByRole("button",{name:/重试失败账号/})).toBeNull();
    expect(screen.queryByRole("columnheader",{name:"操作"})).toBeNull();
    expect(screen.getAllByRole("columnheader")).toHaveLength(4);
    expect(screen.queryByText("提交成功后可查询")).toBeNull();
    expect(screen.getByRole("button",{name:/重试 huawei/}).closest("td")?.cellIndex).toBe(3);
    fireEvent.click(screen.getByRole("button",{name:/重试 huawei/}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("RetryHistory","root",[attempt.store]));
    expect(screen.getByRole("button",{name:/测试应用/}).getAttribute("aria-expanded")).toBe("true");
    expect(screen.getByText("查看任务参数")).toBeTruthy();
  });
  it.each([undefined, "2026-10-20T12:30:00Z"])("只展示实际配置的定时上架时间（%s）", async releaseTime => {
    const detail = { ...record, request: { ...record.request, notes: "", packages: null, release_time: releaseTime } };
    const impl = api.getMockImplementation()!;
    api.mockImplementation((method: string, ...args: unknown[]) => method === "HistoryDetails" ? Promise.resolve([detail]) : impl(method, ...args));
    render(<HistoryWorkspace {...props} />);
    fireEvent.click(await screen.findByRole("button", {name: /测试应用/}));
    if (releaseTime) {
      fireEvent.click(await screen.findByText("查看任务参数"));
      expect(screen.getByText(`定时上架 ${new Date(releaseTime).toLocaleString()}`)).toBeTruthy();
      expect(screen.queryByText(/超时.*秒/)).toBeNull();
    } else {
      await waitFor(() => expect(api).toHaveBeenCalledWith("HistoryDetails", "root"));
      await waitFor(() => expect(screen.queryByText("正在加载任务参数…")).toBeNull());
      expect(screen.queryByText("查看任务参数")).toBeNull();
    }
  });
  it("分页请求仅请求当前页，切换后没有旧详情残留",async()=>{
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");
    fireEvent.click(screen.getByRole("button",{name:"下一页"}));
    await screen.findByText("第二页任务");
    expect(screen.queryByText("测试应用")).toBeNull();
    expect(api.mock.calls.some(c=>c[0]==="QueryHistory" && c[1].offset===20 && c[1].limit===20)).toBe(true);
  });
  it("已发布任务在重试检查后沿用完整原参数提交",async()=>{
    const pre={...record,id:"pre",state:"succeeded",request:{...record.request,dry_run:true}};
    currentItem={...item,preflight_id:"pre",accounts:[{...item.accounts[0],preflight_id:"pre",retry_check:{job_id:pre.id,attempt:{...attempt,state:"succeeded",error:""}}}]};
    api.mockImplementation(async(method:string)=>method==="QueryHistory"?{total:1,items:[currentItem]}:method==="HistoryDetails"?[pre,record]:true);
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");
    fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    expect(screen.queryByRole("button",{name:"确认正式提交"})).toBeNull();
    const submit=await screen.findByRole("button",{name:/提交 huawei/});
    expect(submit.closest("td")?.cellIndex).toBe(3);
    fireEvent.click(submit);
    await waitFor(()=>expect(api).toHaveBeenCalledWith("StartPublish",{...pre.request,stores:[attempt.store],dry_run:false,preflight_id:"pre"}));
    expect(screen.getByRole("button",{name:/测试应用/}).getAttribute("aria-expanded")).toBe("true");
  });
  it("最后一列展示驳回原因及脚本警告，不改变成功提交结果",async()=>{
    currentItem={...item,state:"succeeded",accounts:[{job_id:"live",package_name:"com.example",attempt:{...attempt,state:"succeeded",error:"",hook_warnings:["发布后脚本执行失败"],review:{state:"rejected",detail:"缺少隐私政策",error:"",scope:"submission",checked_at:item.created_at}}}]} as HistorySummary;
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    expect(screen.getAllByText("提交完成")).toHaveLength(2);
    const cell=screen.getByText("本次审核驳回：缺少隐私政策").closest("td");
    expect(cell?.cellIndex).toBe(3);
    expect(screen.getByText("发布后脚本执行失败").closest("td")).toBe(cell);
    expect(screen.getByText("本次提交：审核驳回").closest("td")).toBe(cell);
    expect(screen.getByRole("button",{name:"立即查询"}).closest("td")).toBe(cell);
    expect(screen.queryByRole("columnheader",{name:"原因 / 提示"})).toBeNull();
    expect(screen.getByText("本次审核驳回：缺少隐私政策").compareDocumentPosition(screen.getByRole("button",{name:"立即查询"})) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(document.querySelector(".history-timeline")).toBeNull();
  });
  it("多账号各自行内提交，取消确认不会提交或收起",async()=>{
    const second="xiaomi.company";
    currentItem={...item,preflight_id:"pre",accounts:[
      {...item.accounts[0],attempt:{...attempt,store:"oppo",state:"succeeded",error:""}},
      {...item.accounts[0],preflight_id:"pre",preflight_only:true,attempt:{...item.accounts[0].attempt,state:"succeeded",error:""}},
      {...item.accounts[0],preflight_id:"pre",preflight_only:true,attempt:{...item.accounts[0].attempt,store:second,state:"succeeded",error:""}},
    ]};
    const pre={...record,id:"pre",state:"succeeded",request:{...record.request,dry_run:true,stores:[attempt.store,second],bindings:{[attempt.store]:"domestic",[second]:"domestic"}}};
    let accept=false;
    api.mockImplementation(async(method:string)=>method==="QueryHistory"?{total:1,items:[currentItem]}:method==="HistoryDetails"?[record,pre]:method==="Confirm"?accept:"new-job");
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    fireEvent.click(await screen.findByRole("button",{name:/提交 huawei/}));
    await waitFor(()=>expect(api.mock.calls.some(c=>c[0]==="Confirm")).toBe(true));
    expect(api.mock.calls.some(c=>c[0]==="StartPublish")).toBe(false);
    expect(screen.getByRole("button",{name:/测试应用/}).getAttribute("aria-expanded")).toBe("true");
    accept=true;
    fireEvent.click(screen.getByRole("button",{name:/提交 xiaomi/}));
    await waitFor(()=>expect(api).toHaveBeenCalledWith("StartPublish",expect.objectContaining({stores:[second],preflight_id:"pre",dry_run:false})));
  });
  it("重试检查失败与原上传失败分开显示，进度匹配新检查ID",async()=>{
    let progressHandler:((e:unknown)=>void)|undefined;
    window.runtime={EventsOn:(name:string,handler:(e:unknown)=>void)=>{if(name==="job.progress")progressHandler=handler;return ()=>{};}};
    currentItem={...item,active_id:"check",active_kind:"preflight",accounts:[{...item.accounts[0],retry_check:{job_id:"check",attempt:{...item.accounts[0].attempt,state:"running",phase:"auth",error:"新的检查错误"}}}]};
    render(<HistoryWorkspace {...props}/>);
    await screen.findByText("测试应用");fireEvent.click(screen.getByRole("button",{name:/测试应用/}));
    expect(screen.getByText("重试检查中")).toBeTruthy();
    expect(screen.getByText("提交 / 检查：凭证被拒绝").closest("td")?.cellIndex).toBe(3);
    expect(screen.getByText("重试预检查：新的检查错误")).toBeTruthy();
    progressHandler?.({job_id:"check",store:attempt.store,phase:"validating",bytes:10,total:20});
    await waitFor(()=>expect(screen.getByText("校验")).toBeTruthy());
    expect(screen.getByRole("progressbar",{name:`${attempt.store} 重试预检查进度`}).getAttribute("value")).toBe("10");
  });
});
