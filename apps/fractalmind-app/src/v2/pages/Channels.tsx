// Chat channels (#42) in Settings: bots, the Host that runs each, and the chat
// accounts that speak for a person. Facts come from the chain and the Hosts;
// this page keeps only what is being typed.
import { useCallback, useEffect, useRef, useState } from "react";
import { invoke, isTauri } from "@tauri-apps/api/core";
import type { SelfPayFeeQuote, SelfPayTransactionOutcome } from "@fractalmind-labs/fractalmind-sdk";
import { ChainReadSession } from "../../chain";
import {
  CHANNEL_ACTIONS,
  CHANNEL_KINDS,
  ChannelSettings,
  ChannelSettingsError,
  type ChannelAction,
  type ChannelKind,
  type ChannelLinkProof,
  type ChannelRow,
  type ChannelState,
  type ChannelView,
  type LinkAttempt,
} from "../../channel-settings";
import { channelPorts, channelsConfigured } from "../../channel-settings-native";
import { NativeDeviceSigner } from "../../native-device";
import { useApp } from "../store";
import { Btn, Dialog, Icon, sui, until, useT, type Translate } from "../ui";

export const CHANNEL_NAMES: Record<ChannelKind, string> = { telegram: "Telegram", feishu: "飞书 / Lark", slack: "Slack", discord: "Discord", imessage: "iMessage" };
type Field = { name: string; zh: string; en: string; secret?: boolean; hint?: [string, string] };
export const CHANNEL_FORMS: Record<ChannelKind, Field[]> = {
  telegram: [{ name: "bot_token", zh: "机器人 Token", en: "Bot token", secret: true, hint: ["在 Telegram 里向 @BotFather 申请。", "Ask @BotFather in Telegram for one."] }],
  feishu: [
    { name: "app_id", zh: "App ID", en: "App ID" },
    { name: "app_secret", zh: "App Secret", en: "App secret", secret: true },
  ],
  slack: [
    { name: "bot_token", zh: "Bot Token（xoxb-）", en: "Bot token (xoxb-)", secret: true },
    { name: "app_token", zh: "App Token（xapp-）", en: "App token (xapp-)", secret: true },
  ],
  discord: [{ name: "bot_token", zh: "机器人 Token", en: "Bot token", secret: true }],
  imessage: [{ name: "recipient", zh: "你的手机号或邮箱", en: "Your phone number or address", hint: ["只读取这个号码发来的消息。需要一台登录了“信息”的 Mac。", "Only messages from this address are read. Needs a Mac that is signed in to Messages."] }],
};
export function channelStateText(state: ChannelState, t: Translate): { text: string; tone: string; next?: string } {
  switch (state) {
    case "running":
      return { text: t("运行中", "Running"), tone: "ok" };
    case "off":
      return { text: t("已停用", "Off"), tone: "outline" };
    case "ready":
      return { text: t("凭据已送达，网关未运行", "Credentials arrived, gateway not running"), tone: "warn", next: t("在这台主机的 envd 配置里设置 channels.gateway_command。", "Set channels.gateway_command in this Host's envd configuration.") };
    case "waiting_for_credentials":
      return { text: t("主机还没有凭据", "The Host has no credentials yet"), tone: "warn" };
    case "credentials_rejected":
    case "credentials_unreadable":
      return { text: t("主机打不开凭据", "The Host cannot open the credentials"), tone: "warn", next: t("请更换凭据。", "Replace the credentials.") };
    case "not_running":
      return { text: t("网关在运行，渠道没有连上", "The gateway runs but the channel is not connected"), tone: "warn", next: t("请检查 token 是否仍有效，以及主机的网络。", "Check that the token still works, and the Host's network.") };
    case "one_per_kind":
      return { text: t("这台主机已在运行另一个同类渠道", "This Host already runs another channel of this kind"), tone: "warn", next: t("请换到另一台主机。", "Move it to another Host.") };
    default:
      return { text: t("主机没有回答", "The Host does not answer"), tone: "outline" };
  }
}
export function channelErrorText(error: unknown, t: Translate): string {
  const code = error instanceof ChannelSettingsError ? error.code : "unavailable";
  return {
    invalid_credentials: t("凭据的格式不对，请重新复制。", "These credentials do not have the right form. Copy them again."),
    invalid_input: t("名称需为 1 到 60 个字。", "The name needs 1 to 60 characters."),
    invalid_note: t("读不到渠道的私密记录，没有改动任何东西。", "The private record of the channels cannot be read. Nothing was changed."),
    invalid_answer: t("主机的回答无法核对，没有绑定任何账号。", "The Host's answer could not be verified. Nothing was linked."),
    host_unavailable: t("主机没有回答。请确认它在线，再试一次。", "The Host does not answer. Check that it is online and try again."),
    already_bound: t("这个机器人已经在列表里。", "This bot is already in the list."),
    other_channel: t("这是另一个机器人的凭据。请新建渠道，旧渠道可以停用。", "These credentials belong to another bot. Add it as a new channel; the old one can be turned off."),
    channel_missing: t("找不到这个渠道，或本设备没有它的凭据。请更换凭据。", "This channel was not found, or this device does not hold its credentials. Replace them."),
    state_changed: t("状态已变化，请刷新后重试。", "Something changed. Refresh and try again."),
    invalid_quote: t("报价已失效，请重新获取。", "This quote is no longer valid. Get a new one."),
    unavailable: t("暂时无法读取或签名，请检查本设备的权限和网络。", "Reading or signing is not possible now. Check this device's permissions and the network."),
  }[code];
}
const ACTION_TEXT: Record<ChannelAction, [string, string]> = {
  read: ["查看状态", "See status"],
  ask: ["提问", "Ask questions"],
  supplement: ["补充信息", "Add information"],
  pause: ["暂停", "Pause"],
  converse: ["对话", "Talk"],
};

type Step = SelfPayFeeQuote | null;
/** One signed change: quote, sign, and what follows once it is confirmed. */
function useChange(settings: () => Promise<ChannelSettings>, onConfirmed: (s: ChannelSettings) => Promise<void>) {
  const t = useT();
  const request = useRef(`channel:${crypto.randomUUID()}`);
  const [quote, setQuote] = useState<Step>(null), [busy, setBusy] = useState(false), [error, setError] = useState<string | null>(null);
  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await work();
    } catch (e) {
      setError(channelErrorText(e, t));
    } finally {
      setBusy(false);
    }
  };
  const settle = async (outcome: SelfPayTransactionOutcome, s: ChannelSettings) => {
    setQuote(null);
    if (outcome.status === "confirmed") return onConfirmed(s);
    if (outcome.status === "failed") {
      // That attempt is over; the next one is a new one.
      request.current = `channel:${crypto.randomUUID()}`;
      setError(t("交易没有成功，链上没有变化。", "The transaction failed and changed nothing on the chain."));
    } else setError(t("提交结果还不确定。请稍后再点一次，不会重复提交。", "The result is not known yet. Press again later; it will not be sent twice."));
  };
  return {
    quote, busy, error, setError, run,
    reset: () => setQuote(null),
    prepare: (build: (s: ChannelSettings, requestId: string) => Promise<SelfPayFeeQuote | SelfPayTransactionOutcome>) =>
      run(async () => {
        const s = await settings();
        const result = await build(s, request.current);
        if ("status" in result) await settle(result, s);
        else setQuote(result);
      }),
    submit: () => run(async () => { const s = await settings(); if (quote) await settle(await s.submit(quote), s); }),
  };
}
type Change = ReturnType<typeof useChange>;
function Footer({ change, ready, onQuote, onClose }: { change: Change; ready: boolean; onQuote: () => void; onClose: () => void }) {
  const t = useT();
  return (
    <div className="row wrap">
      {change.quote ? (
        <>
          <span className="small muted">{t(`预计手续费：${sui(change.quote.estimatedGas)}`, `Estimated fee: ${sui(change.quote.estimatedGas)}`)}</span>
          <Btn kind="primary" icon="check" label={t("签名并提交", "Sign and submit")} disabled={change.busy} onClick={() => void change.submit()} />
        </>
      ) : (
        <Btn kind="primary" icon="shield" label={t("获取费用报价", "Get fee quote")} disabled={change.busy || !ready} onClick={onQuote} />
      )}
      <Btn kind="ghost" label={t("取消", "Cancel")} disabled={change.busy} onClick={onClose} />
    </div>
  );
}
const Problem = ({ text }: { text: string | null }) => (text ? <div className="note warn" role="alert"><Icon name="help" /><div>{text}</div></div> : null);

type Common = { view: ChannelView; settings: () => Promise<ChannelSettings>; onClose: () => void; done: () => void };

function CredentialsDialog({ view, settings, onClose, done, row }: Common & { row?: ChannelRow }) {
  const t = useT();
  const [kind, setKind] = useState<ChannelKind>(row?.kind ?? "telegram");
  const [label, setLabel] = useState(row?.label ?? "");
  const [membershipId, setMembershipId] = useState(row?.host?.membershipId ?? view.hosts[0]?.membershipId ?? "");
  const [values, setValues] = useState<Record<string, string>>(kind === "feishu" ? { domain: "feishu" } : {});
  const bindingId = useRef(row?.binding.id);
  const [undelivered, setUndelivered] = useState(false);
  const change = useChange(settings, async (s) => {
    // Nothing typed here is needed any more.
    setValues({});
    bindingId.current ??= (await s.bound(kind, label))?.binding.id;
    setUndelivered(true);
    if (bindingId.current) await s.deliver(bindingId.current);
    done();
    onClose();
  });
  const fields = CHANNEL_FORMS[kind];
  const edit = (name: string, value: string) => { setValues((v) => ({ ...v, [name]: value.trim() })); change.reset(); };
  return (
    <Dialog
      title={row ? t("更换主机或凭据", "Change Host or credentials") : t("添加聊天渠道", "Add a chat channel")}
      sub={t("凭据在本设备上加密，只有所选主机能打开。链上只有它的摘要。", "Credentials are sealed on this device; only the chosen Host can open them. The chain holds just their hash.")}
      onClose={onClose}
      footer={undelivered ? (
        <div className="row wrap">
          <Btn kind="primary" icon="refresh" label={t("再送一次凭据", "Send the credentials again")} disabled={change.busy} onClick={() => void change.run(async () => { const s = await settings(); const id = bindingId.current ?? (await s.bound(kind, label))?.binding.id; if (!id) throw new ChannelSettingsError("state_changed"); await s.deliver(id); done(); onClose(); })} />
          <Btn kind="ghost" label={t("以后再送", "Later")} onClick={() => { done(); onClose(); }} />
        </div>
      ) : (
        <Footer change={change} ready={Boolean(membershipId && label.trim() && fields.every((f) => values[f.name]))} onClose={onClose}
          onQuote={() => void change.prepare((s, requestId) => s.prepareCredentials(requestId, { kind, credentials: values as never, membershipId, label, ...(row ? { existing: { bindingId: row.binding.id, version: row.binding.version } } : {}) }))} />
      )}
    >
      {undelivered ? (
        <div className="note info"><Icon name="check" /><div>{t("链上已更新。凭据还要送到主机，渠道才能运行。", "The chain is up to date. The Host still needs the credentials before the channel can run.")}</div></div>
      ) : (
        <>
          {!row && (
            <label className="field"><span className="label">{t("聊天软件", "Chat app")}</span>
              <select className="select" value={kind} onChange={(e) => { const next = e.target.value as ChannelKind; setKind(next); setValues(next === "feishu" ? { domain: "feishu" } : {}); change.reset(); }}>
                {CHANNEL_KINDS.map((k) => <option key={k} value={k}>{CHANNEL_NAMES[k]}</option>)}
              </select>
            </label>
          )}
          <label className="field"><span className="label">{t("名称", "Name")}</span><input className="input" value={label} maxLength={60} placeholder={t("例如：团队机器人", "For example: team bot")} onChange={(e) => { setLabel(e.target.value); change.reset(); }} /></label>
          <label className="field"><span className="label">{t("由哪台主机运行", "Runs on")}</span>
            <select className="select" value={membershipId} onChange={(e) => { setMembershipId(e.target.value); change.reset(); }}>
              {!view.hosts.length && <option value="">{t("没有可用的主机", "No Host available")}</option>}
              {view.hosts.map((h) => <option key={h.membershipId} value={h.membershipId}>{h.name}</option>)}
            </select>
          </label>
          {kind === "feishu" && (
            <label className="field"><span className="label">{t("版本", "Edition")}</span>
              <select className="select" value={values.domain} onChange={(e) => edit("domain", e.target.value)}><option value="feishu">飞书</option><option value="lark">Lark</option></select>
            </label>
          )}
          {fields.map((f) => (
            <label className="field" key={f.name}><span className="label">{t(f.zh, f.en)}</span>
              <input className="input" type={f.secret ? "password" : "text"} autoComplete="off" spellCheck={false} value={values[f.name] ?? ""} onChange={(e) => edit(f.name, e.target.value)} />
              {f.hint && <span className="hint">{t(...f.hint)}</span>}
            </label>
          ))}
          {row && <p className="small muted">{t("旧主机会立刻停止运行这个渠道。如果怀疑旧主机被控制，请先在聊天软件里重新生成凭据。已绑定的账号不受影响。", "The old Host stops running this channel at once. If you suspect that Host, renew the credentials in the chat app first. Linked accounts stay linked.")}</p>}
        </>
      )}
      <Problem text={change.error} />
    </Dialog>
  );
}

function ConfirmDialog({ settings, onClose, done, title, text, build }: Common & { title: string; text: string; build: (s: ChannelSettings, requestId: string) => Promise<SelfPayFeeQuote | SelfPayTransactionOutcome> }) {
  const change = useChange(settings, async () => { done(); onClose(); });
  return (
    <Dialog title={title} onClose={onClose} footer={<Footer change={change} ready onClose={onClose} onQuote={() => void change.prepare(build)} />}>
      <p>{text}</p>
      <Problem text={change.error} />
    </Dialog>
  );
}

const POLL_MS = 3_000;
function LinkDialog({ settings, onClose, done, row }: Common & { row: ChannelRow }) {
  const t = useT();
  const [attempt, setAttempt] = useState<LinkAttempt | null>(null);
  const [proof, setProof] = useState<ChannelLinkProof | null>(null);
  const [label, setLabel] = useState("");
  const [actions, setActions] = useState<ChannelAction[]>([...CHANNEL_ACTIONS]);
  const [now, setNow] = useState(Date.now());
  const change = useChange(settings, async () => { done(); onClose(); });
  const expired = attempt !== null && attempt.expiresAtMs <= now;
  useEffect(() => { const timer = setInterval(() => setNow(Date.now()), 1_000); return () => clearInterval(timer); }, []);
  useEffect(() => {
    if (!attempt || proof || expired) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    const look = async () => {
      try {
        const found = await (await settings()).arrived(attempt);
        if (!live) return;
        change.setError(null);
        if (found) return setProof(found);
      } catch (e) {
        if (!live) return;
        change.setError(channelErrorText(e, t));
        // A wrong answer is not asked for again.
        if (e instanceof ChannelSettingsError && e.code === "invalid_answer") return;
      }
      timer = setTimeout(() => void look(), POLL_MS);
    };
    timer = setTimeout(() => void look(), POLL_MS);
    return () => { live = false; clearTimeout(timer); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [attempt, proof, expired]);
  const start = () => void change.run(async () => { setProof(null); setAttempt(await (await settings()).startLink(row)); });
  const toggle = (a: ChannelAction) => { setActions((list) => (list.includes(a) ? list.filter((x) => x !== a) : CHANNEL_ACTIONS.filter((x) => x === a || list.includes(x)))); change.reset(); };
  return (
    <Dialog title={t("绑定我的聊天账号", "Link my chat account")} sub={`${row.label || CHANNEL_NAMES[row.kind]} · ${CHANNEL_NAMES[row.kind]}`} onClose={onClose}
      footer={attempt && proof && !expired ? (
        <Footer change={change} ready={Boolean(label.trim() && actions.length)} onClose={onClose} onQuote={() => void change.prepare((s, requestId) => s.prepareLink(requestId, attempt, proof, { label, actions }))} />
      ) : (
        <div className="row wrap">
          {(!attempt || expired) && <Btn kind="primary" icon="link" label={attempt ? t("重新生成绑定码", "Make a new code") : t("生成绑定码", "Make a code")} disabled={change.busy} onClick={start} />}
          <Btn kind="ghost" label={t("取消", "Cancel")} onClick={onClose} />
        </div>
      )}>
      {!attempt ? (
        <p>{t("用要绑定的账号，在私聊里把绑定码发给机器人。绑定后，从这个账号发来的消息就代表你。", "Send the code to the bot from the account you want to link, in a private chat. After that, messages from this account count as yours.")}</p>
      ) : expired ? (
        <div className="note warn"><Icon name="clock" /><div>{t("绑定码已过期。", "The code has expired.")}</div></div>
      ) : !proof ? (
        <>
          <p>{t("在私聊里把这一行发给机器人：", "Send this line to the bot in a private chat:")}</p>
          <div className="row"><code className="mono">{attempt.code}</code><Btn size="icon sm" kind="ghost" icon="copy" aria={t("复制绑定码", "Copy the code")} onClick={() => void navigator.clipboard?.writeText(attempt.code).catch(() => {})} /></div>
          <p className="small muted">{t("不要发到群里，也不要给别人。", "Do not send it to a group or give it to anyone.")} {until(attempt.expiresAtMs, t, now)}</p>
          <p className="small muted" role="status">{t("正在等主机收到绑定码…", "Waiting for the Host to receive the code…")}</p>
        </>
      ) : (
        <>
          <div className="note ok" role="status"><Icon name="check" /><div>{t("主机收到了绑定码。请先看一眼聊天：只有当机器人回复的是你，才继续。", "The Host received the code. Look at the chat first, and go on only if the bot answered you there.")}</div></div>
          <label className="field"><span className="label">{t("这个账号的名称", "Name for this account")}</span><input className="input" value={label} maxLength={60} placeholder={t("例如：我的 Telegram", "For example: my Telegram")} onChange={(e) => { setLabel(e.target.value); change.reset(); }} /></label>
          <div className="strong small">{t("可以做什么", "May do")}</div>
          {CHANNEL_ACTIONS.map((a) => (
            <label className="check" key={a}><input type="checkbox" checked={actions.includes(a)} onChange={() => toggle(a)} /> <span>{t(...ACTION_TEXT[a])}</span></label>
          ))}
          <p className="small muted">{t("聊天账号不能批准、验收、执行或管理。聊天里回“同意”也不算批准。", "A chat account cannot approve, accept results, run or manage anything. “OK” in a chat is not an approval.")}</p>
        </>
      )}
      <Problem text={change.error} />
    </Dialog>
  );
}

export function ChannelCard({ row, state, canDeliver, allowed, act }: {
  row: ChannelRow; state: ChannelState; canDeliver: boolean; allowed: boolean;
  act: (what: "deliver" | "credentials" | "toggle" | "link" | { unlink: ChannelRow["accounts"][number] }) => void;
}) {
  const t = useT();
  const enabled = row.binding.enabled;
  const shown = channelStateText(!enabled ? "off" : row.host ? state : "unknown", t);
  const why = t("需要本设备有管理主机和审批的权限", "This device needs the permissions to manage Hosts and to approve");
  return (
    <article className="card">
      <div className="row between top">
        <div><div className="strong">{row.label || t("未命名的渠道", "Unnamed channel")}</div><div className="small muted">{CHANNEL_NAMES[row.kind]} · {row.host?.name ?? t("主机已失效", "Host no longer valid")}</div></div>
        <span className={`chip ${shown.tone}`}>{shown.text}</span>
      </div>
      {enabled && !row.host && <p className="small muted mt-8">{t("原来的主机已离开组织，渠道已停止。请换一台主机。", "Its Host left the organization, so the channel has stopped. Choose another Host.")}</p>}
      {enabled && row.host && shown.next && <p className="small muted mt-8">{shown.next}</p>}
      <div className="mt-12">
        <div className="small strong">{t("已绑定的账号", "Linked accounts")}</div>
        {row.accounts.length ? row.accounts.map((a) => (
          <div className="row between mt-8" key={a.link.id}>
            <span>{a.label || t("未命名的账号", "Unnamed account")} {a.mine && <span className="chip outline">{t("我", "Me")}</span>}<br /><span className="small muted">{a.link.actions.map((x) => (x in ACTION_TEXT ? t(...ACTION_TEXT[x as ChannelAction]) : x)).join(" · ")}</span></span>
            <Btn size="sm" kind="ghost" icon="x" label={t("解除", "Unlink")} disabled={!allowed} why={why} onClick={() => act({ unlink: a })} />
          </div>
        )) : <p className="small muted">{t("还没有账号，所有消息都会被拒绝。", "None yet, so every message is refused.")}</p>}
      </div>
      <div className="row wrap mt-12">
        <Btn size="sm" icon="link" label={t("绑定我的账号", "Link my account")} disabled={!allowed || !enabled || !row.host} why={why} onClick={() => act("link")} />
        {canDeliver && enabled && row.host && <Btn size="sm" icon="refresh" label={t("送出凭据", "Send credentials")} disabled={!allowed} why={why} onClick={() => act("deliver")} />}
        <Btn size="sm" label={t("更换主机或凭据", "Change Host or credentials")} disabled={!allowed} why={why} onClick={() => act("credentials")} />
        <Btn size="sm" kind={enabled ? "danger" : ""} label={enabled ? t("停用", "Turn off") : t("启用", "Turn on")} disabled={!allowed} why={why} onClick={() => act("toggle")} />
      </div>
    </article>
  );
}

type Open = { kind: "add" } | { kind: "credentials" | "toggle" | "link"; row: ChannelRow } | { kind: "unlink"; row: ChannelRow; account: ChannelRow["accounts"][number] };
export default function Channels() {
  const app = useApp();
  const t = useT();
  const session = useRef<{ key: string; settings: Promise<ChannelSettings> } | null>(null);
  const [view, setView] = useState<ChannelView | null>(null);
  const [states, setStates] = useState<Map<string, ChannelState>>(new Map());
  const [deliverable, setDeliverable] = useState<Set<string>>(new Set());
  const [error, setError] = useState<string | null>(null), [busy, setBusy] = useState(false), [open, setOpen] = useState<Open | null>(null), [sequence, setSequence] = useState(0);
  const allowed = Boolean(isTauri() && app.permission?.manageHosts && app.permission.approve);
  const key = app.profile && app.deviceProfile && app.organizationId ? JSON.stringify([app.profile, app.deviceProfile, app.organizationId]) : "";
  const settings = useCallback((): Promise<ChannelSettings> => {
    const { profile, deviceProfile, organizationId } = app;
    if (!profile || !deviceProfile || !organizationId) return Promise.reject(new ChannelSettingsError("state_changed"));
    if (session.current?.key !== key) {
      const native = (command: Parameters<typeof invoke>[0], args?: Record<string, unknown>) => invoke(command, args);
      const opened = (async () => new ChannelSettings(await channelPorts(new ChainReadSession(profile), await NativeDeviceSigner.load(native, deviceProfile), organizationId, native)))();
      session.current = { key, settings: opened };
      // A failed start must not stay.
      opened.catch(() => { if (session.current?.settings === opened) session.current = null; });
    }
    return session.current.settings;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  const usable = Boolean(key && allowed && channelsConfigured(app.profile));
  useEffect(() => {
    setView(null);
    setStates(new Map());
    setError(null);
    if (!usable) return;
    let live = true;
    void (async () => {
      const s = await settings();
      const next = await s.view();
      if (!live) return;
      setView(next);
      setDeliverable(new Set(next.rows.filter((r) => s.canDeliver(r)).map((r) => r.binding.id)));
      const found = await s.states(next);
      if (live) setStates(found);
    })().catch((e) => { if (live) setError(channelErrorText(e, t)); });
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [usable, settings, sequence]);
  const done = () => setSequence((n) => n + 1);
  const deliver = async (row: ChannelRow) => {
    setBusy(true);
    try {
      await (await settings()).deliver(row.binding.id);
      done();
    } catch (e) {
      setError(channelErrorText(e, t));
    } finally {
      setBusy(false);
    }
  };
  const common = { view: view!, settings, onClose: () => setOpen(null), done };
  return (
    <section className="sec" aria-label={t("聊天渠道", "Chat channels")}>
      <div className="sec-h">
        <div><h2>{t("聊天渠道", "Chat channels")}</h2><p className="small muted">{t("从 Telegram、飞书等联系 Agent。批准和验收仍只在 App 里。", "Reach Agents from Telegram, Feishu and others. Approving and accepting results stay in the App.")}</p></div>
        {usable && <div className="row"><Btn size="sm" icon="refresh" label={t("刷新", "Refresh")} onClick={done} /><Btn size="sm" kind="primary" icon="plus" label={t("添加渠道", "Add a channel")} disabled={!view} onClick={() => setOpen({ kind: "add" })} /></div>}
      </div>
      {!channelsConfigured(app.profile) ? (
        <div className="note info"><Icon name="help" /><div>{t("当前网络还没有发布聊天渠道的合约。", "The contract for chat channels is not published on this network yet.")}</div></div>
      ) : !usable ? (
        <div className="note info"><Icon name="lock" /><div>{t("请在已解锁、并有管理主机和审批权限的 App 里设置。", "Set this up in an unlocked App on a device that may manage Hosts and approve.")}</div></div>
      ) : error && !view ? <Problem text={error} /> : !view ? (
        <p className="small muted">{t("正在读取渠道…", "Reading channels…")}</p>
      ) : (
        <>
          <Problem text={error} />
          {view.rows.length ? (
            <div className="grid-2">{view.rows.map((row) => (
              <ChannelCard key={row.binding.id} row={row} state={states.get(row.binding.id) ?? "unknown"} canDeliver={deliverable.has(row.binding.id)} allowed={!busy}
                act={(what) => what === "deliver" ? void deliver(row) : setOpen(typeof what === "string" ? { kind: what, row } : { kind: "unlink", row, account: what.unlink })} />
            ))}</div>
          ) : <p className="small muted">{t("还没有渠道。", "No channels yet.")}</p>}
        </>
      )}
      {open && view && (open.kind === "add" ? <CredentialsDialog {...common} /> : open.kind === "credentials" ? <CredentialsDialog {...common} row={open.row} /> : open.kind === "link" ? <LinkDialog {...common} row={open.row} /> : open.kind === "unlink" ? (
        <ConfirmDialog {...common} title={t("解除绑定", "Unlink the account")} text={t("这个账号发来的消息会被拒绝。以后可以重新绑定。", "Messages from this account will be refused. It can be linked again later.")} build={(s, id) => s.prepareUnlink(id, open.row, open.account.link)} />
      ) : (
        <ConfirmDialog {...common} title={open.row.binding.enabled ? t("停用渠道", "Turn the channel off") : t("启用渠道", "Turn the channel on")}
          text={open.row.binding.enabled ? t("主机会停止接收消息。绑定的账号会保留。", "The Host stops receiving messages. Linked accounts are kept.") : t("主机会重新开始接收消息。", "The Host starts receiving messages again.")}
          build={(s, id) => s.prepareEnabled(id, open.row, !open.row.binding.enabled)} />
      ))}
    </section>
  );
}
