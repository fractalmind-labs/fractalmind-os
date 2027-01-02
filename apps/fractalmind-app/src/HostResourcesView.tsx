// CPU and memory of a Host as it last reported them, with the time (#51).
import { age } from "./host-fleet";
import { isCurrent, memoryPercent, trend, type HostResources } from "./host-resources";

type Translate = (zh: string, en: string) => string;
const SIZE = { width: 240, height: 40 };
const percent = (v: number | null) => (v === null ? "—" : `${Math.round(v)}%`);
const gib = (bytes: number) => (bytes / 1024 ** 3).toFixed(1);

/** One line for the table. An old sample always shows its age. */
export function ResourceCell({ last, online, now, t }: { last: HostResources | null; online: boolean; now: number; t: Translate }) {
  if (!last) return null;
  const current = isCurrent(last, online, now);
  return (
    <div className={`tiny${current ? "" : " muted"}`}>
      CPU {percent(last.cpuPercent)} · {t("内存", "memory")} {percent(memoryPercent(last))}
      {!current && <div>{t(`最后样本 ${age(last.sampledAtMs, now, t)}`, `last sample ${age(last.sampledAtMs, now, t)}`)}</div>}
    </div>
  );
}

function Line({ label, samples, value }: { label: string; samples: HostResources[]; value: (r: HostResources) => number | null }) {
  const lines = trend(samples, value, SIZE);
  if (!lines.length) return null;
  return (
    <svg viewBox={`0 -1 ${SIZE.width} ${SIZE.height + 2}`} width="100%" height={SIZE.height} preserveAspectRatio="none" role="img" aria-label={label}>
      <line x1="0" y1={SIZE.height} x2={SIZE.width} y2={SIZE.height} stroke="var(--border)" vectorEffect="non-scaling-stroke" />
      {lines.map((points) => (
        <polyline key={points} points={points} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
      ))}
    </svg>
  );
}

export function ResourceDetail({ samples, online, now, t }: { samples: HostResources[]; online: boolean; now: number; t: Translate }) {
  const last = samples.at(-1);
  if (!last)
    return (
      <p className="tiny muted mt-12">
        {t("还没有读到使用率。主机和它的连接入口都需要支持上报。", "No usage has been read. Both the Host and its entry need a version that reports it.")}
      </p>
    );
  const current = isCurrent(last, online, now);
  const time = new Date(last.sampledAtMs).toLocaleString();
  const first = new Date(samples[0].sampledAtMs).toLocaleString();
  return (
    <div className="mt-12">
      <p className={`small${current ? "" : " warn"}`} role={current ? undefined : "status"}>
        {current ? t(`采样于 ${time}`, `Sampled ${time}`) : t(`这是 ${time} 的最后样本，不是现在的情况。`, `This is the last sample, from ${time}. It does not show the present.`)}
      </p>
      <dl className="kv">
        <dt>CPU</dt>
        <dd>
          {percent(last.cpuPercent)}
          {last.cpuWindowMs !== null && <span className="tiny muted"> {t(`${Math.round(last.cpuWindowMs / 1000)} 秒平均`, `average over ${Math.round(last.cpuWindowMs / 1000)} s`)}</span>}
          <Line label={t("CPU 使用率趋势", "CPU usage over time")} samples={samples} value={(r) => r.cpuPercent} />
        </dd>
        <dt>{t("内存", "Memory")}</dt>
        <dd>
          {percent(memoryPercent(last))}{" "}
          <span className="tiny muted">
            {gib(last.memoryUsed)} / {gib(last.memoryTotal)} GiB
          </span>
          <Line label={t("内存使用率趋势", "Memory usage over time")} samples={samples} value={memoryPercent} />
        </dd>
      </dl>
      {samples.length > 1 && (
        <p className="tiny muted">
          {t(`趋势来自这台设备从 ${first} 起读到的 ${samples.length} 个样本，纵轴 0 到 100%，空白处没有样本。`, `From ${samples.length} samples this device read since ${first}. The scale is 0 to 100%; a gap has no samples.`)}
        </p>
      )}
    </div>
  );
}
