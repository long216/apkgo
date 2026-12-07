import { baseStore, regions } from "./types";
import type { Channel, Job, Package, Region, Request, Schema } from "./types";

export const taskTypes: Record<string, string> = { publish: "正式发布", preflight: "预检查", diagnose: "凭证诊断", audit: "审核查询", listing: "商店资料" };
export function taskType(j: Job) { return j.kind === "publish" && j.request.dry_run ? "preflight" : j.kind; }
export function taskState(j: Job) {
  if (j.cancelling) return "正在取消";
  if (j.kind === "audit") return ({queued:"待查询",running:"查询中",succeeded:"查询成功",failed:"查询失败",partial_failed:"部分查询未完成",cancelled:"已停止查询"} as Record<string,string>)[j.state] || j.state;
  if (j.state === "succeeded" && taskType(j) !== "publish") return "已完成";
  return ({ running: "正在执行", succeeded: "提交完成", partial_failed: "部分失败", failed: "失败", cancelled: "已取消", interrupted: "已中断", queued: "等待执行" } as Record<string, string>)[j.state] || j.state;
}
export function publicationIssue(stores: string[], bindings: Record<string, Region>, packages: Record<Region, Package>, timeout: number, missingNotes: string[]) {
  if (!stores.length) return "请至少选择一个目标账号";
  for (const store of stores) {
    const region = bindings[store];
    if (!region) return "部分账号尚未指定安装包";
    if (!packages[region]?.path) return `${region === "domestic" ? "国内包" : "海外包"}尚未选择`;
    if (!packages[region]?.package_name.trim()) return `${region === "domestic" ? "国内包" : "海外包"}尚未填写包名`;
  }
  if (missingNotes.length) return `请填写 ${missingNotes.join("、")} 更新说明`;
  if (!Number.isInteger(timeout) || timeout < 1 || timeout > 86400) return "任务超时应为 1 到 86400 秒";
  return "";
}

export function notesForRegion(request: Request, region: Region) {
  return region === "overseas" ? request.overseas_notes ?? request.notes : request.notes;
}

export function releaseNotesEntries(request: Request) {
  if (request.overseas_notes === undefined) {
    return request.notes.trim() ? [{ label: "更新说明", text: request.notes }] : [];
  }
  return regions
    .filter(region => request.stores.some(store => request.bindings[store] === region))
    .map(region => ({
      label: region === "domestic" ? "国内更新说明" : "海外更新说明",
      text: notesForRegion(request, region),
    }))
    .filter(entry => entry.text.trim());
}

export function summaryAccounts(channels: Pick<Channel, "store" | "account">[], schemas: Schema[]) {
  return channels.map(c => `${schemas.find(s => s.name === baseStore(c.store))?.label || c.store}${c.account ? ` · ${c.account}` : ""}`).join("、");
}
export function credentialDescription(key: string, store: string) {
  const descriptions: Record<string, string> = {
    service_account: "填写 Service Account JSON 原文或 Base64，也可以从文件导入。",
    service_account_file: "填写或导入 Service Account JSON 正文，软件会在执行时生成临时文件。",
    json_key_file: "填写或导入 Google Play Service Account JSON 正文，不是文件路径。",
    client_id: "商店开发者后台申请的客户端 ID。", client_secret: "与客户端 ID 配套的客户端密钥。",
    private_key: store === "xiaomi" ? "小米 API 私钥（上传接口使用的 password），可以直接填写或导入。" : "填写或导入开发者后台提供的 RSA 私钥 PEM 正文。",
    cert: "填写或导入证书正文（PEM 或 Base64）；留空使用核心内置证书。", cert_file: "填写或导入证书正文，不是文件路径；留空使用核心内置证书。",
    email: "商店开发者账号的邮箱。", app_id: "商店应用 ID；华为、鸿蒙、荣耀可留空按包名查找。应用宝可用下方对照表代替。",
    app_id_map: 'JSON 对照表，例如 {"com.example.app":"123456"}；用于同一账号发布多个应用。',
    user_id: "应用宝开发者用户 ID。", access_key: "vivo 开放平台 Access Key。", access_secret: "商店开放平台申请的 API Access Secret。",
    api_key: "蒲公英开发者后台的 API Key。", api_token: "fir.im 控制台 → 账号 → API Token。",
    service_account_id: "三星 Seller Portal 的 Service Account ID。", content_id: "Galaxy Store 应用对应的 Content ID。",
    track: "选择 Google Play 发布轨道；留空沿用核心默认的正式生产轨道。", command: "可信的本地脚本路径或命令；正式发布时将在这台电脑执行。",
    lang: "更新说明的语言，如 zh-CN；留空沿用 AGC 默认语言。", chinese_mainland_flag: "境外注册开发者可指定是否分发至中国大陆。",
  };
  return descriptions[key] || "填写商店开发者后台提供的对应配置值。";
}
export function jsonCredentialIssue(key: string, value: string) {
  if (!value.trim() || !["service_account", "service_account_file", "json_key_file", "app_id_map"].includes(key)) return "";
  try {
    let body = value.trim();
    if (key === "service_account" && !body.startsWith("{")) body = atob(body);
    const parsed = JSON.parse(body);
    if (!parsed || Array.isArray(parsed) || typeof parsed !== "object") return "请输入 JSON 对象";
    return "";
  } catch { return "JSON 格式不正确，请检查正文或 Base64 内容（不会记录凭证内容）"; }
}
