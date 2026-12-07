import type { PackageInfo } from "./types";

export function requiresPackageName(info?: PackageInfo): boolean {
  return info?.kind === "aab" && !info.info.package;
}

export function packageVersion(name?: string, code?: number): string {
  if (name) return `${name}${code ? ` (${code})` : ""}`;
  return code ? `版本号 ${code}` : "未解析版本";
}

export function packageMetadataSummary(info: PackageInfo): string {
  return [info.info.app_name, packageVersion(info.info.version_name, info.info.version_code)].filter(Boolean).join(" · ");
}
