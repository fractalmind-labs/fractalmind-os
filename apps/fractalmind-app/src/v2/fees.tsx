// Settings > who pays the network fee (#36, FR-38). This device pays today; a
// sponsor is shown with the reason it can or cannot pay.
import { useEffect, useState } from "react";
import { ChainReadSession } from "../chain";
import { useApp } from "./store";
import { Btn, dateTime, shortId, sui, useLang, useT } from "./ui";
import { readSponsor, savedSponsor, saveSponsor, sponsorAdvice, sponsorUrl, type SponsorReading } from "../sponsor-status";

function OwnBalance() {
  const app = useApp();
  const t = useT();
  const session = app.device.session;
  const address = session.state === "unlocked" ? session.device.address : null;
  const [balance, setBalance] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const profile = app.profile;
  useEffect(() => {
    let live = true;
    setBalance(null);
    setFailed(false);
    if (!address || !profile) return;
    new ChainReadSession(profile).sdk.client.client.core.getBalance({ owner: address, coinType: "0x2::sui::SUI" }).then(
      (result: { balance: { balance: string } }) => live && setBalance(result.balance.balance),
      () => live && setFailed(true),
    );
    return () => {
      live = false;
    };
  }, [address, profile?.rpcUrl, profile?.network, attempt]);
  if (!address) return <p className="small muted">{t("解锁本设备后显示余额和收款地址。", "Unlock this device to see its balance and address.")}</p>;
  return (
    <>
      <dl className="kv">
        <dt>{t("余额", "Balance")}</dt>
        <dd>{failed ? t("读取失败", "Could not be read") : balance === null ? "…" : sui(balance)}</dd>
        <dt>{t("收款地址", "Address")}</dt>
        <dd className="mono small" style={{ overflowWrap: "anywhere" }}>{address}</dd>
      </dl>
      <p className="small muted">{t("每笔交易提交前都会显示估算和上限。充值不会自动签名。", "Every transaction shows its estimate and limit before you submit. Adding funds signs nothing.")}</p>
      <div className="card-f">
        <Btn label={t("刷新", "Refresh")} size="sm" onClick={() => setAttempt((n) => n + 1)} />
      </div>
    </>
  );
}

export function SponsorReadingView({ reading }: { reading: SponsorReading }) {
  const t = useT();
  const lang = useLang();
  const advice = sponsorAdvice(reading.state);
  const s = reading.status;
  return (
    <div role="status">
      <p className={`st ${advice.tone}`}>{t(...advice.title)}</p>
      {advice.next[0] && <p className="small">{t(...advice.next)}</p>}
      {s && (
        <dl className="kv">
          <dt>{t("今日剩余额度", "Quota left today")}</dt>
          <dd>{`${sui(s.dailyLeft)} / ${sui(s.dailyLimit)}`}</dd>
          <dt>{t("单笔上限", "Limit per transaction")}</dt>
          <dd>{sui(s.maxGasPerTx)}</dd>
          <dt>{t("额度重置", "Quota resets")}</dt>
          <dd>{dateTime(s.resetsAtMs, lang)}</dd>
          <dt>{t("赞助方余额", "Sponsor balance")}</dt>
          <dd>{s.balance === null ? t("未知", "Unknown") : sui(s.balance)}</dd>
          <dt>{t("付款地址", "Paying address")}</dt>
          <dd className="mono small">{shortId(s.address, 10)}</dd>
        </dl>
      )}
    </div>
  );
}

export function Fees() {
  const app = useApp();
  const t = useT();
  const network = app.profile?.network ?? "";
  const [saved, setSaved] = useState(() => savedSponsor(network));
  const [text, setText] = useState(saved);
  const [reading, setReading] = useState<SponsorReading | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const url = savedSponsor(network);
    setSaved(url);
    setText(url);
  }, [network]);
  useEffect(() => {
    let live = true;
    setReading(null);
    if (!saved) return;
    readSponsor(saved).then((next) => live && setReading(next));
    return () => {
      live = false;
    };
  }, [saved, attempt]);
  const url = sponsorUrl(text);
  const store = (next: string) => {
    saveSponsor(network, next);
    setSaved(next);
    setText(next);
    setAttempt((n) => n + 1);
  };
  return (
    <section className="sec">
      <div className="sec-h">
        <h2>{t("运行费", "Network fees")}</h2>
      </div>
      <div className="grid-2">
        <section className="card">
          <div className="card-h">
            <h2>{t("本设备支付", "Paid by this device")}</h2>
          </div>
          <OwnBalance />
        </section>
        <section className="card">
          <div className="card-h">
            <h2>{t("赞助方", "Sponsor")}</h2>
          </div>
          <p className="small muted">
            {t(
              "可以查看自己搭建或别人提供的赞助服务是否在线、还有多少额度。FractalMind 不提供官方代付。App 的交易目前仍由本设备支付。",
              "See whether a sponsor service that you or someone else runs is online and how much quota is left. FractalMind runs none. This device still pays for the App's transactions.",
            )}
          </p>
          <div className="field">
            <label htmlFor="sponsor-url">{t("服务地址", "Service address")}</label>
            <input
              id="sponsor-url"
              className={`input mono ${text && !url ? "err" : ""}`}
              value={text}
              placeholder="https://"
              autoCapitalize="off"
              spellCheck={false}
              onChange={(e) => setText(e.target.value)}
            />
            {text && !url && <p className="small muted">{t("需要 https 地址，或本机的 http 地址。", "Use an https address, or http on this computer.")}</p>}
          </div>
          {saved && (reading ? <SponsorReadingView reading={reading} /> : <p className="small muted">{t("正在查询…", "Checking…")}</p>)}
          <div className="card-f">
            <Btn label={url && url === saved ? t("重新查询", "Check again") : t("保存并查询", "Save and check")} size="sm" kind="primary" disabled={!url} onClick={() => url && store(url)} />
            {saved && <Btn label={t("移除", "Remove")} size="sm" kind="ghost" onClick={() => store("")} />}
          </div>
        </section>
      </div>
    </section>
  );
}
