import { useEffect, useState } from "react";
import { call } from "./api";

export function ImagePreview({ path, title }: { path: string; title: string }) {
  const [url, setURL] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    let stopped = false;
    setURL(""); setError("");
    if (path) call<string>("ImagePreview", path).then(url => { if (!stopped) setURL(url); }).catch(() => { if (!stopped) setError("无法预览，发布前将校验原图"); });
    return () => { stopped = true; };
  }, [path]);
  return <div className="image-preview">{url ? <img src={url} alt={title} /> : <span>{error || "正在生成预览…"}</span>}</div>;
}
