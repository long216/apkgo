import type { Listing } from "./types";

export type TextSpec = { min?: number; max?: number; unit?: string };
export type ImageSpec = { formats?: string[]; sizes?: { width: number; height: number }[]; min_edge?: number; max_edge?: number; min_width?: number; min_height?: number; square?: boolean; aspect?: { width: number; height: number }; max_aspect?: { width: number; height: number }; max_bytes?: number; max_bytes_by_format?: Record<string, number> };
export type ListingSpec = { brief?: TextSpec; description?: TextSpec; icon?: ImageSpec; screenshot?: ImageSpec; min_screenshots?: number; max_screenshots?: number };
export function hasListingChanges(listing: Listing) {
  return [listing, ...Object.values(listing.stores || {})].some(layer => !!(layer.brief || layer.description || layer.icon || layer.screenshots?.length));
}
export function textLimit(spec?: TextSpec) {
  if (!spec) return "限制将在预检查中校验";
  const unit = spec.unit === "bytes" ? "字节" : spec.unit === "width" ? "宽度单位（汉字计 2）" : "字符";
  return spec.min && spec.max ? `${spec.min}–${spec.max} ${unit}` : spec.max ? `最多 ${spec.max} ${unit}` : spec.min ? `至少 ${spec.min} ${unit}` : "无固定长度限制，仍需符合商店规则";
}
export function imageLimits(spec?: ImageSpec) {
  if (!spec) return "预检查将校验原图";
  const rules: string[] = [];
  if (spec.formats?.length) rules.push(spec.formats.join(" / ").toUpperCase());
  if (spec.sizes?.length) rules.push(spec.sizes.map(s => `${s.width}×${s.height}`).join(" / ") + " 像素");
  if (spec.square) rules.push("正方形");
  if (spec.min_edge) rules.push(`边长至少 ${spec.min_edge} 像素`);
  if (spec.max_edge) rules.push(`边长不超过 ${spec.max_edge} 像素`);
  if (spec.min_width) rules.push(`宽度至少 ${spec.min_width} 像素`);
  if (spec.min_height) rules.push(`高度至少 ${spec.min_height} 像素`);
  if (spec.aspect) rules.push(`宽高比 ${spec.aspect.width}:${spec.aspect.height}`);
  if (spec.max_aspect) rules.push(`长短边比例最多 ${spec.max_aspect.width}:${spec.max_aspect.height}`);
  if (spec.max_bytes) rules.push(`不超过 ${(spec.max_bytes / 1024 / 1024).toFixed(1)} MB`);
  if (spec.max_bytes_by_format) rules.push(...Object.entries(spec.max_bytes_by_format).map(([format, size]) => `${format.toUpperCase()} 不超过 ${(size / 1024 / 1024).toFixed(1)} MB`));
  return rules.join(" · ") || "预检查将校验原图和商店规则";
}
export function moveImage(paths: string[], index: number, step: number) {
  const next = [...paths];
  const target = index + step;
  if (index < 0 || index >= next.length || target < 0 || target >= next.length) return next;
  [next[index], next[target]] = [next[target], next[index]];
  return next;
}
