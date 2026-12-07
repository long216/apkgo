import { useState } from "react";
import { call } from "./api";
import { baseStore, type Attempt } from "./types";

export function AuditActions({ jobID, attempt, published, busy, run }: {
  jobID: string;
  attempt: Attempt;
  published: boolean;
  busy: boolean;
  run: (action: () => Promise<void>) => Promise<void>;
}) {
  const [editing, setEditing] = useState(false);
  const [trackInput, setTrackInput] = useState("");
  const [codeInput, setCodeInput] = useState("");
  const { store, review, track, submitted_version_code: versionCode } = attempt;
  const play = published && baseStore(store) === "googleplay";
  if ((!review && !published) || (review?.state === "unsupported" && !play)) return null;

  const needsTarget = play && (!track || !versionCode);
  const selectedTrack = track || trackInput.trim();
  const selectedCode = versionCode || Number(codeInput);
  const validCode = Number.isInteger(selectedCode) && selectedCode > 0 && selectedCode <= 2147483647;
  const querying = busy || !!review?.pending || !!review?.checking;

  if (editing && needsTarget) return (
    <form aria-label="补全 Google Play 提交信息" onSubmit={event => {
      event.preventDefault();
      if (querying || !selectedTrack || !validCode) return;
      void run(async () => {
        await call("RefreshGooglePlayAudit", jobID, store, selectedTrack, selectedCode);
        setEditing(false);
      });
    }}>
      <p className="hint">填写这次提交的信息。保存后会立即查询，后续沿用同一轨道和版本号。</p>
      {!track && <label>提交时的轨道
        <input value={trackInput} onChange={e => setTrackInput(e.target.value)} placeholder="例如 production 或自定义轨道" required />
      </label>}
      {!versionCode && <label>提交时的版本号（versionCode）
        <input type="number" min={1} max={2147483647} step={1} value={codeInput} onChange={e => setCodeInput(e.target.value)} required />
      </label>}
      <div className="actions">
        <button type="submit" disabled={querying || !selectedTrack || !validCode}>保存并查询</button>
        <button type="button" disabled={busy} onClick={() => setEditing(false)}>取消</button>
      </div>
    </form>
  );

  return <div className="actions">
    <button disabled={querying} onClick={() => {
      if (needsTarget) {
        setTrackInput("");
        setCodeInput("");
        setEditing(true);
      } else {
        void run(() => call("RefreshAudit", jobID, store));
      }
    }}>立即查询</button>
    {(!needsTarget || review?.watching) && <button disabled={busy} onClick={() =>
      run(() => call("SetAuditWatching", jobID, store, !review?.watching))
    }>{review?.watching ? "停止监听" : review ? "恢复监听" : "开始监听"}</button>}
  </div>;
}
