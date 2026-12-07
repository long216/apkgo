import type { PackageInfo } from "./types";

export function requiresPackageName(info?: PackageInfo): boolean {
  return info?.kind === "aab" && !info.info.package;
}

export function packageVersion(name?: string, code?: number): string {
  if (name) return `${name}${code ? ` (${code})` : ""}`;
  return code ? `版本号 ${code}` : "未解析版本";
}

export function packageMetadataSummary({ info, size_bytes }: PackageInfo): string {
  const size = size_bytes ? `${(size_bytes / 1024 / 1024).toFixed(1)} MB` : "";
  return [info.package, packageVersion(info.version_name, info.version_code), size].filter(Boolean).join(" · ");
}
