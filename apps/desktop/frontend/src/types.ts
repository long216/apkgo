export type Region = "domestic" | "overseas";
export type Package = { path: string; package_name: string };
export type Channel = {
  store: string;
  account: string;
  credentials: Record<string, string>;
};
export type Profile = {
  id: string;
  name: string;
  channels: Channel[];
};
export type Summary = { id: string; name: string; channels: number; accounts?: Pick<Channel, "store" | "account">[] };
export type Field = {
  key: string;
  required: boolean;
  description: string;
  type: string;
  label: string;
};
export type Schema = {
  name: string;
  label: string;
  console_url: string;
  accepts_aab?: boolean;
  platform?: string;
  ui_fields: Field[];
  scheduled?: boolean;
  listing?: Record<string, unknown>;
  can_audit?: boolean;
  can_read_listing?: boolean;
};
export type PackageInfo = {
  kind: string;
  metadata_warning?: string;
  size_bytes?: number;
  info: {
    package: string;
    version_name: string;
    version_code: number;
    app_name: string;
  };
  abis: string[];
};
export type Request = {
  profile_id: string;
  packages: Partial<Record<Region, Package>> | null;
  bindings: Record<string, Region>;
  stores: string[];
  notes: string;
  timeout_seconds: number;
  dry_run: boolean;
  preflight_id: string;
  release_time?: string;
  listing?: Listing | null;
};
export type Attempt = {
  store: string;
  region: Region;
  account: string;
  state: string;
  phase: string;
  bytes: number;
  total: number;
  error: string;
  category: string;
  duration_ms: number;
  external_id: string;
  submitted_version_name?: string;
  submitted_version_code?: number;
  track?: string;
  review?: ReviewStatus | null;
  listing?: string[];
  hook_warnings?: string[];
};
export type ReviewStatus = {
  notification_error?: string;
  scope?: string;
  application_state?: string;
  application_detail?: string;
  state: string;
  detail: string;
  error: string;
  watching: boolean;
  pending: boolean;
  checking: boolean;
  checked_at: string;
  next_check_at: string;
  version_name: string;
  version_code: number;
};
export const reviewNames: Record<string, string> = {
  pending: "等待查询", reviewing: "审核中", approved: "审核通过",
  rejected: "审核驳回", withdrawn: "已撤回", unknown: "状态未知",
  unsupported: "不支持审核查询",
};
export function reviewTitle(r?: ReviewStatus | null) {
  return r?.scope === "application"
    ? "本次提交：无法确认审核结果"
    : `审核状态：${reviewNames[r?.state || "pending"] || "状态未知"}`;
}
export function canReview(j: Job, a: Attempt) {
  return (j.kind === "publish" || j.kind === "audit") && !j.request.dry_run && a.state === "succeeded";
}
export function wasUnsupportedPlayReview(a: Attempt, published: boolean) {
  return published && a.review?.state === "unsupported" && baseStore(a.store) === "googleplay";
}
export type Job = {
  id: string;
  parent_id: string;
  profile_name: string;
  kind: string;
  state: string;
  cancelling: boolean;
  created_at: string;
  request: Request;
  attempts: Attempt[];
  error: string;
  listing_result?: { file?: string; stores: { store: string; supported: boolean; error?: string; notes?: string[]; fields: ListingFields }[] };
};
export const regions: Region[] = ["domestic", "overseas"];
export const regionNames = { domestic: "国内包", overseas: "海外包" };
export function emptyProfile(): Profile {
  return {
    id: "",
    name: "",
    channels: [],
  };
}
export function emptyPackages(): Record<Region, Package> {
  return {
    domestic: { path: "", package_name: "" },
    overseas: { path: "", package_name: "" },
  };
}
export function accepts(schema: Schema, kind: string) {
  return kind === "harmony"
    ? schema.platform === "harmony"
    : schema.platform !== "harmony" &&
        (kind !== "aab" || schema.accepts_aab === true);
}
export function retryable(a: Attempt) {
  return ["failed", "interrupted", "cancelled"].includes(a.state);
}
export function taskPackageName(request: Request, region: Region) {
  return request.packages?.[region]?.package_name || "";
}
export function preflightSubmitted(id: string, jobs: Job[]) {
  return jobs.some((j) => j.kind === "publish" && !j.request.dry_run && j.request.preflight_id === id);
}
export type ListingFields = { brief?: string; description?: string; icon?: string; screenshots?: string[] };
export type Listing = ListingFields & { stores?: Record<string, ListingFields> };
export function baseStore(name: string) { return name.split(".")[0]; }
// 只提供新建发布的初始值，不写入账号配置，也不覆盖用户手动选择。
export function defaultBindings(channels: Channel[]): Record<string, Region> {
  const domestic = new Set(["huawei", "harmony", "honor", "xiaomi", "oppo", "vivo", "meizu", "tencent", "pgyer", "fir"]);
  const overseas = new Set(["googleplay", "samsung"]);
  const bindings: Record<string, Region> = {};
  for (const channel of channels) {
    const store = baseStore(channel.store);
    if (domestic.has(store)) bindings[channel.store] = "domestic";
    else if (overseas.has(store)) bindings[channel.store] = "overseas";
  }
  return bindings;
}
export const categoryNames: Record<string, string> = {
  success: "成功", already_done: "该版本已存在，未重复提交", auth_failed: "认证失败，请检查凭证", network_retry: "网络异常，可手动重试", store_busy: "商店忙或已有任务在处理", policy_block: "商店规则拒绝，请处理原因", config_invalid: "商店应用资料不完整", unknown: "未分类错误",
};
