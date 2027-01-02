// App v2 (#161): one confirmed method becomes a general step of a role, after
// a person has read and confirmed what is left of it.
import { useEffect, useState } from "react";
import { Btn, useT } from "./ui";
import { MemoryEditor } from "./memory";
import { AgentNative, type Rom } from "../agents";
import { TEXT_FIELDS, type Memory, type MemoryText } from "../memory";
import { generalLeaks, loadChecks, MAX_CHECKS, roleCheck, saveChecks } from "../role-trial";

export function RoleCheckDraft({ memory, projectNames, onClose, roms: given }: { memory: Memory; projectNames: string[]; onClose: () => void; roms?: Rom[] }) {
  const t = useT();
  const [roms, setRoms] = useState<Rom[] | null>(given ?? null);
  const [rom, setRom] = useState(given?.[0]?.id ?? "");
  const [text, setText] = useState<MemoryText>(() => Object.fromEntries(TEXT_FIELDS.map((k) => [k, memory.body[k]])) as MemoryText);
  const [read, setRead] = useState(false);
  const [done, setDone] = useState<"saved" | "full" | "failed" | null>(null);
  useEffect(() => {
    if (given) return;
    let live = true;
    void new AgentNative().catalog().then(
      (c) => {
        const roles = c.roms.filter((r) => r.role);
        if (live) (setRoms(roles), setRom(roles[0]?.id ?? ""));
      },
      () => live && setRoms([]),
    );
    return () => {
      live = false;
    };
  }, []);
  const from = { repository: memory.body.fit.repository, projectNames };
  const left = generalLeaks(text, from);
  const change = (next: MemoryText) => {
    setText(next);
    setRead(false);
  };
  if (done === "saved")
    return (
      <div className="small">
        {t("已放进这台电脑上的岗位模板。新建这类 Agent 时会写入，之前的试跑要重做。", "Added to the role on this computer. New Agents of this role get it; earlier trials have to run again.")} <Btn size="sm" kind="ghost" label={t("关闭", "Close")} onClick={onClose} />
      </div>
    );
  return (
    <div className="col">
      <div className="small">{t("只带走下面五段文字。来源项目、目标、日志、授权和凭据都不带。请改成对任何项目都适用的说法。", "Only the five texts below go along. The source project, goal, logs, permissions and credentials do not. Word them so that they fit any project.")}</div>
      {roms && !roms.length && <div className="small muted">{t("这台设备上没有岗位模板，请在桌面 App 中操作。", "This device has no role templates; use the desktop App.")}</div>}
      {!!roms?.length && (
        <select className="select" aria-label={t("岗位", "Role")} value={rom} onChange={(e) => setRom(e.target.value)}>
          {roms.map((r) => (
            <option key={r.id} value={r.id}>
              {t(r.role!.title.zh, r.role!.title.en)}
            </option>
          ))}
        </select>
      )}
      <MemoryEditor value={text} onChange={change} />
      {left.some((l) => l.leak === "project") && <div className="note warn">{t("文字里还有来源项目或仓库的名字，请先去掉。", "The text still names the source project or repository; take it out first.")}</div>}
      <label className="check">
        <input type="checkbox" checked={read} disabled={!!left.length} onChange={(e) => setRead(e.target.checked)} />
        {t("我读过以上内容，里面没有这个项目的信息。", "I read the text above and it holds nothing of this project.")}
      </label>
      {done === "full" && <div className="small">{t(`最多 ${MAX_CHECKS} 条，请先移除一条。`, `At most ${MAX_CHECKS}; remove one first.`)}</div>}
      {done === "failed" && <div className="small">{t("没有保存，请再试一次。", "It was not saved; try again.")}</div>}
      <div className="row wrap">
        <Btn
          kind="primary"
          disabled={!read || !rom || !!left.length}
          label={t("放进岗位模板", "Add to the role")}
          onClick={() => {
            try {
              const now = loadChecks(rom);
              if (now.length >= MAX_CHECKS) return setDone("full");
              saveChecks(rom, [...now, roleCheck(memory, text, from, crypto.randomUUID(), Date.now())]);
              setDone("saved");
            } catch {
              setDone("failed");
            }
          }}
        />
        <Btn kind="ghost" label={t("取消", "Cancel")} onClick={onClose} />
      </div>
    </div>
  );
}
