import { useLayoutEffect, useRef } from "react";
import type { RefObject } from "react";
import { packageVersion } from "./package-ui";
import { categoryNames, regionNames, regions } from "./types";
import type { Attempt, Job, PackageInfo, Region } from "./types";
import { releaseNotesEntries, taskState } from "./ui";

const checkStates: Record<string, string> = {
  running: "正在执行",
  succeeded: "检查完成",
  partial_failed: "部分失败",
  failed: "失败",
  cancelled: "已取消",
  interrupted: "已中断",
  queued: "等待执行",
};

export function CheckAttempts({ attempts, label }: { attempts: Attempt[]; label: (store: string) => string }) {
  return <div className="attempts">
    {attempts.map(attempt => (
      <div className="attempt" key={attempt.store}>
        <div className="attempt-heading">
          <div className="attempt-identity">
            <strong>{label(attempt.store)}</strong>
            <span className="attempt-account">{attempt.account || attempt.store}</span>
          </div>
          <span className={`status ${attempt.state}`}>{checkStates[attempt.state] || attempt.state}</span>
        </div>
        {attempt.error && <pre>{attempt.error}</pre>}
        {attempt.state === "failed" && attempt.category && <p className="hint">{categoryNames[attempt.category] || attempt.category}</p>}
      </div>
    ))}
  </div>;
}

type Props = {
  job?: Job;
  ready: boolean;
  busy: boolean;
  error: string;
  blockedReason: string;
  metadata: Partial<Record<Region, PackageInfo>>;
  label: (store: string) => string;
  channelNotice: string;
  demo: boolean;
  returnFocus: RefObject<HTMLButtonElement | null>;
  onDismiss: () => void;
  onCancel: () => void;
  onPublish: () => void;
};

export function PublishPreflight({
  job, ready, busy, error, blockedReason, metadata, label, channelNotice, demo, returnFocus,
  onDismiss, onCancel, onPublish,
}: Props) {
  const dialog = useRef<HTMLDialogElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const checking = job?.state === "running" || (!job && !error);
  const attempts = job?.attempts ?? [];
  const passed = attempts.filter(attempt => attempt.state === "succeeded");
  const failed = attempts.filter(attempt => attempt.state === "failed");
  const unfinished = attempts.filter(attempt => attempt.state !== "succeeded" && attempt.state !== "failed");
  const headingText = checking ? "正在执行预检查" : ready ? "发布前最终核对"
    : !job ? "无法开始预检查" : job.state === "cancelled" ? "预检查已取消"
    : job.state === "interrupted" ? "预检查已中断" : job.state === "succeeded" ? "预检查已使用"
    : "预检查未通过";

  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => {
      element.close();
      returnFocus.current?.focus({ preventScroll: true });
    };
  }, [returnFocus]);
  useLayoutEffect(() => {
    heading.current?.focus();
  }, [headingText]);

  const groups = job ? regions.flatMap(region => {
    const pkg = job.request.packages?.[region];
    const accounts = job.request.stores.filter(store => job.request.bindings[store] === region);
    return pkg && accounts.length ? [{ region, pkg, accounts }] : [];
  }) : [];
  const notes = ready && job ? releaseNotesEntries(job.request) : [];

  return (
    <dialog ref={dialog} className="publish-check-dialog" aria-labelledby="publish-check-title" onCancel={event => {
      event.preventDefault();
      if (!busy) onDismiss();
    }}>
      <div className="publish-check-panel">
        <div className="publish-check-header">
          <h2 id="publish-check-title" ref={heading} tabIndex={-1}>{headingText}</h2>
          <button className="publish-check-close" aria-label="关闭预检查弹框" disabled={busy} onClick={onDismiss}>×</button>
        </div>
        <div className="publish-check-body">
          {demo && <p className="publish-check-demo">演示模式 · 不会真实上传</p>}
          {error && <p className="publish-check-error" role="alert">{error}</p>}
          {checking && <>
            <p className="publish-check-progress" role="status">
              {job?.cancelling ? "正在取消…" : job ? `已检查 ${passed.length + failed.length} / ${attempts.length} 个账号` : "正在准备检查凭证和安装包…"}
            </p>
            <progress aria-label="预检查进度" max={attempts.length || undefined} value={attempts.length ? passed.length + failed.length : undefined} />
            {job && <CheckAttempts attempts={attempts} label={label} />}
          </>}
          {ready && job && <>
            <p className="publish-check-success">{job.request.stores.length} 个账号预检查通过</p>
            <ul className="publish-check-packages">
              {groups.map(({ region, accounts }) => (
                <li key={region}>
                  <strong>{regionNames[region]} · {accounts.length === 1 ? label(accounts[0]) : `${accounts.length} 个账号`}</strong>
                  <span>{packageVersion(metadata[region]?.info.version_name, metadata[region]?.info.version_code)}</span>
                </li>
              ))}
            </ul>
            <p><strong>上架方式</strong> <span className="publish-check-release">{job.request.release_time
              ? new Date(job.request.release_time).toLocaleString() : "商店正常审核后上架"}</span></p>
            {channelNotice && <p className="hint">{channelNotice}</p>}
            <details className="publish-check-details">
              <summary>查看账号、包名与预检查明细</summary>
              {groups.map(({ region, pkg, accounts }) => (
                <section key={region} className="publish-check-package-detail">
                  <h3>{regionNames[region]}</h3>
                  <p className="hint">{pkg.path.split(/[\\/]/).pop()} · {pkg.package_name}</p>
                  <CheckAttempts attempts={attempts.filter(attempt => accounts.includes(attempt.store))} label={label} />
                </section>
              ))}
              {notes.map(({ label, text }) => <section className="publish-check-package-detail" key={label}>
                <h3>{label}</h3>
                <pre>{text}</pre>
              </section>)}
            </details>
            <p className="hint publish-check-note">确认发布后会向 {job.request.stores.length} 个账号提交。提交完成不代表审核通过。已配置的发布钩子和自定义脚本会执行本地命令。</p>
            {blockedReason && <p className="publish-check-error" role="status">{blockedReason}</p>}
          </>}
          {!checking && !ready && job && <>
            {job.state === "succeeded" ? <p>请重新执行预检查再发布。</p> : <>
              <p className="publish-check-summary">{failed.length} 个失败 · {passed.length} 个通过{unfinished.length > 0 ? ` · ${unfinished.length} 个未完成` : ""}</p>
              {job.error && <p className="publish-check-error">{job.error}</p>}
              {(failed.length > 0 || unfinished.length > 0) && <div className="publish-check-issues">
                <CheckAttempts attempts={[...failed, ...unfinished]} label={label} />
              </div>}
              {passed.length > 0 && <details className="publish-check-details">
                <summary>查看 {passed.length} 个通过账号</summary>
                <CheckAttempts attempts={passed} label={label} />
              </details>}
              <p className="hint publish-check-note">返回后可重新执行预检查。</p>
            </>}
          </>}
        </div>
        <div className="publish-check-actions">
          {!checking && <button className={ready ? undefined : "primary"} disabled={busy} onClick={onDismiss}>返回修改</button>}
          {checking && <button disabled={busy || !job || job.cancelling} onClick={onCancel}>
            {job?.cancelling ? "正在取消…" : "取消预检查"}
          </button>}
          {ready && <button className="primary" disabled={busy || !!blockedReason} onClick={onPublish}>
            {busy ? "正在创建发布任务…" : "确认并发布"}
          </button>}
        </div>
      </div>
    </dialog>
  );
}
