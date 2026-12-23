import { useCallback, useContext, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { api, type LedgerEntry, type LedgerTransaction, type OperatorMe, type Reply } from "./api";
import { RateChart, VolumeChart } from "./charts";
import { fill } from "./i18n";
import { formatIDR, formatMYR, formatRate } from "./money";
import { accountWords, kindWords, ledgerKinds, sumByCurrency, type LedgerKind } from "./office";
import { retryMinutes } from "./forms";
import { lockTime } from "./pages";
import { Alert, Field, focusRing, LangContext, LangSwitch, PrimaryButton, useT } from "./ui";

// White bar on top of every back office screen: name of the product and area, then the controls.
function OfficeTopbar({ children }: { children?: ReactNode }) {
  const t = useT();
  return (
    <header className="flex h-19 items-center justify-between gap-3 border-b border-ink/15 px-4 sm:gap-4 sm:px-8">
      <span className="text-logo whitespace-nowrap">
        <span className="font-extrabold">EZMonin</span> <span className="font-medium text-muted">{t("backOffice")}</span>
      </span>
      <div className="flex min-w-0 items-center gap-4">
        {children}
      </div>
    </header>
  );
}

type Problem = { title: string; body: string } | null;

export function OfficeSignInPage({ onSignedIn }: { onSignedIn: (me: OperatorMe) => void }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [problem, setProblem] = useState<Problem>(null);
  const [passwordBad, setPasswordBad] = useState(false);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem(null);
    const r = await api.operatorLogin(email, password);
    setBusy(false);
    if (r.ok) return onSignedIn(r.data);
    // The email stays; the password is cleared so it can be typed again.
    setPassword("");
    setPasswordBad(r.error === "wrong_credentials");
    if (r.error === "wrong_credentials") {
      setProblem({ title: t("officeWrongTitle"), body: t("officeWrongBody") });
    } else if (r.error === "too_many_attempts") {
      setProblem({ title: t("tooManyTriesTitle"), body: fill(t("tooManyTriesBody"), { n: retryMinutes(r.body.retry_after) }) });
    } else if (r.error === "locked") {
      const time = lockTime(String(r.body.locked_until), lang);
      setProblem({ title: fill(t("lockedTitle"), { time }), body: fill(t("officeLockedBody"), { time }) });
    } else {
      setProblem({ title: t("offlineTitle"), body: t("officeOfflineBody") });
    }
  }

  return (
    <div className="min-h-screen bg-surface text-ink">
      <OfficeTopbar>
        <LangSwitch />
      </OfficeTopbar>
      <form noValidate onSubmit={submit} className="mx-auto flex max-w-[400px] flex-col gap-5 px-4 pt-14 pb-10">
        <h1 className="text-[26px] font-bold">{t("officeSignInTitle")}</h1>
        {problem && <Alert {...problem} />}
        <Field label={t("emailLabel")} value={email} onChange={setEmail} type="email" placeholder="name@ezmonin.test" autoComplete="username" />
        <Field
          label={t("passwordLabel")}
          value={password}
          onChange={(v) => {
            setPassword(v);
            setPasswordBad(false);
          }}
          type="password"
          placeholder={t("passwordPlaceholder")}
          help={t("passwordHelp")}
          invalid={passwordBad}
          autoComplete="current-password"
        />
        <PrimaryButton busy={busy}>{busy ? t("officeSignInBusy") : t("officeSignInButton")}</PrimaryButton>
        <p className="text-sm leading-5 tracking-[0.01em] text-muted">{t("officeNoSignup")}</p>
      </form>
    </div>
  );
}

export type OfficeState = { kind: "loading" } | { kind: "error" } | { kind: "ready"; me: OperatorMe };

export function OfficeHomePage({ state, reload, onSignedOut }: { state: OfficeState; reload: () => void; onSignedOut: () => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);

  async function signOut() {
    setBusy(true);
    await api.operatorLogout();
    setBusy(false);
    onSignedOut();
  }

  return (
    <div className="min-h-screen bg-surface text-ink" aria-busy={state.kind === "loading" || undefined}>
      <OfficeTopbar>
        {state.kind === "ready" && <span className="hidden truncate text-sm text-muted md:inline">{state.me.name}</span>}
        {state.kind === "loading" && <span aria-hidden="true" className="h-4 w-40 rounded-full bg-panel" />}
        <LangSwitch />
        <button
          type="button"
          onClick={signOut}
          disabled={busy}
          className={`h-11 shrink-0 cursor-pointer rounded-full border-[1.5px] border-ink px-4 text-base font-bold sm:px-7 disabled:cursor-wait ${focusRing}`}
        >
          {t("officeSignOut")}
        </button>
      </OfficeTopbar>
      <main className="mx-auto flex max-w-[1280px] flex-col gap-2 px-4 pt-10 pb-16 sm:px-8">
        {state.kind === "loading" && (
          <>
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-7.5 w-70 rounded-lg bg-panel" />
          </>
        )}
        {state.kind === "ready" && (
<Dashboard onSignedOut={onSignedOut} />
        )}
        {state.kind === "error" && (
          <div className="flex max-w-[400px] flex-col gap-4">
            <Alert title={t("homeErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={reload} fit>
              {t("officeReload")}
            </PrimaryButton>
          </div>
        )}
      </main>
    </div>
  );
}

type Load<T> = { kind: "loading" } | { kind: "error" } | { kind: "ready"; data: T };

// useLoad reads one back office section; each section loads and fails on its own.
function useLoad<T>(read: () => Promise<Reply<T>>, onSignedOut: () => void): [Load<T>, () => void] {
  const [state, setState] = useState<Load<T>>({ kind: "loading" });
  const [round, setRound] = useState(0);
  useEffect(() => {
    let stopped = false;
    setState({ kind: "loading" });
    read().then((r) => {
      if (stopped) return;
      if (!r.ok && r.status === 401) return onSignedOut();
      setState(r.ok ? { kind: "ready", data: r.data } : { kind: "error" });
    });
    return () => {
      stopped = true;
    };
  }, [read, onSignedOut, round]);
  return [state, () => setRound((n) => n + 1)];
}

function Section({ title, state, reload, children }: { title: string; state: { kind: string }; reload: () => void; children: ReactNode }) {
  const t = useT();
  return (
    <section aria-labelledby={title} aria-busy={state.kind === "loading" || undefined} className="flex min-w-0 flex-col gap-3">
      <h2 id={title} className="text-xl font-bold">{title}</h2>
      {state.kind === "loading" && (
        <>
          <span className="sr-only">{t("loading")}</span>
          <span aria-hidden="true" className="h-28 rounded-card bg-panel" />
        </>
      )}
      {state.kind === "error" && (
        <div className="flex max-w-[400px] flex-col gap-3">
          <Alert title={t("officeSectionError")} body={t("homeErrorBody")} />
          <PrimaryButton type="button" onClick={reload} fit>{t("officeReload")}</PrimaryButton>
        </div>
      )}
      {state.kind === "ready" && children}
    </section>
  );
}

const cell = "px-3 py-2.5 align-top";
const money = (currency: string, amount: number) => (currency === "IDR" ? formatIDR(amount) : formatMYR(amount));

function Dashboard({ onSignedOut }: { onSignedOut: () => void }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [profit, reloadProfit] = useLoad(api.profit, onSignedOut);
  const [positions, reloadPositions] = useLoad(api.positions, onSignedOut);
  const [stock, reloadStock] = useLoad(api.stock, onSignedOut);
  const [rates, reloadRates] = useLoad(api.rates, onSignedOut);
  const [volume, reloadVolume] = useLoad(api.volume, onSignedOut);
  const [kind, setKind] = useState("");
  const readLedger = useCallback(() => api.ledger(kind), [kind]);
  const [ledger, reloadLedger] = useLoad(readLedger, onSignedOut);
  const [more, setMore] = useState<{ rows: LedgerTransaction[]; next?: number; busy: boolean; failed: boolean }>({ rows: [], busy: false, failed: false });
  useEffect(() => setMore({ rows: [], busy: false, failed: false }), [ledger]);

  const rows = ledger.kind === "ready" ? [...ledger.data.transactions, ...more.rows] : [];
  const next = more.rows.length ? more.next : ledger.kind === "ready" ? ledger.data.next_before : undefined;
  async function loadMore() {
    if (!next || more.busy) return;
    setMore((m) => ({ ...m, busy: true, failed: false }));
    const r = await api.ledger(kind, next);
    if (!r.ok && r.status === 401) return onSignedOut();
    setMore((m) => (r.ok ? { rows: [...m.rows, ...r.data.transactions], next: r.data.next_before, busy: false, failed: false } : { ...m, busy: false, failed: true }));
  }

  const entryName = (e: LedgerEntry) =>
    e.account ? (accountWords[e.account] ? t(accountWords[e.account].name) : e.account) : fill(t("walletOf"), { name: e.sender_name ?? "" });

  return (
    <div className="flex flex-col gap-10">
      <h1 className="text-[26px] font-bold">{t("officeTitle")}</h1>

      <Section title={t("profitTitle")} state={profit} reload={reloadProfit}>
        {profit.kind === "ready" && (
          <div className="flex flex-col gap-2">
            <div className="flex flex-wrap gap-4">
              {([["profitFee", formatMYR(profit.data.fee_income)], ["profitSpread", formatIDR(profit.data.fx_spread)]] as const).map(([k, v]) => (
                <div key={k} className="flex min-w-60 flex-col gap-1 rounded-card bg-panel px-5 py-4">
                  <span className="text-base font-medium">{t(k)}</span>
                  <span className="text-[34px] leading-tight font-extrabold tracking-[-1px] tabular-nums">{v}</span>
                </div>
              ))}
            </div>
            <p className="text-sm text-muted">{fill(t("profitNote"), { count: String(profit.data.paid_count) })}</p>
          </div>
        )}
      </Section>

      <Section title={t("stockTitle")} state={stock} reload={reloadStock}>
        {stock.kind === "ready" && (
          <div className="flex flex-col gap-3">
            {stock.data.available < stock.data.low && (
              <div className="max-w-[640px]">
                <Alert title={t("stockLowTitle")} body={t(stock.data.rate_fresh ? "stockLowBuying" : "stockLowNoRate")} />
              </div>
            )}
            <div className="flex flex-wrap gap-4">
              {([["stockNow", stock.data.stock], ["stockWaiting", stock.data.waiting], ["stockAvailable", stock.data.available]] as const).map(([k, v]) => (
                <div key={k} className="flex min-w-60 flex-col gap-1 rounded-card bg-panel px-5 py-4">
                  <span className="text-base font-medium">{t(k)}</span>
                  <span className={`text-[28px] leading-tight font-extrabold tabular-nums ${k === "stockAvailable" && v < stock.data.low ? "text-bad" : ""}`}>{formatIDR(v)}</span>
                </div>
              ))}
            </div>
            <p className="text-sm text-muted">{fill(t("stockRule"), { low: formatIDR(stock.data.low), target: formatIDR(stock.data.target) })}</p>
            <h3 className="text-[17px] font-bold">{t("stockBuysTitle")}</h3>
            {stock.data.buys.length === 0 ? (
              <p className="rounded-card bg-panel px-4 py-5 text-base text-muted">{t("stockNoBuys")}</p>
            ) : (
              <div className="overflow-x-auto rounded-card border-2 border-line">
                <table className="w-full min-w-[560px] text-[15px]">
                  <thead className="bg-panel">
                    <tr>
                      {(["colTime", "colRate", "colPaidMyr", "colBought"] as const).map((k) => (
                        <th key={k} className={`${cell} font-semibold ${k === "colTime" ? "text-left" : "text-right"}`}>{t(k)}</th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {stock.data.buys.map((b) => (
                      <tr key={b.created_at} className="border-t border-line/40">
                        <td className={`${cell} whitespace-nowrap tabular-nums`}>{new Date(b.created_at).toLocaleString(lang === "id" ? "id-ID" : "en-MY", { dateStyle: "short", timeStyle: "short", hourCycle: "h23" })}</td>
                        <td className={`${cell} text-right tabular-nums`}>{formatRate(b.partner_rate)}</td>
                        <td className={`${cell} text-right whitespace-nowrap tabular-nums`}>{formatMYR(b.sen)}</td>
                        <td className={`${cell} text-right font-bold whitespace-nowrap tabular-nums`}>{formatIDR(b.idr)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </Section>

      <Section title={t("positionsTitle")} state={positions} reload={reloadPositions}>
        {positions.kind === "ready" && (
          <div className="flex flex-col gap-2">
            <div className="overflow-x-auto rounded-card border-2 border-line">
              <table className="w-full min-w-[640px] text-[15px]">
                <thead className="bg-panel">
                  <tr>
                    {(["colAccount", "colCurrency", "colBalance", "colMeaning"] as const).map((k) => (
                      <th key={k} className={`${cell} text-left font-semibold ${k === "colBalance" ? "text-right" : ""}`}>{t(k)}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {positions.data.accounts.map((a) => (
                    <tr key={a.code} className="border-t border-line/40">
                      <td className={`${cell} font-semibold`}>{accountWords[a.code] ? t(accountWords[a.code].name) : a.code}<div className="text-[13px] font-normal text-muted">{a.code}</div></td>
                      <td className={cell}>{a.currency}</td>
                      <td className={`${cell} text-right font-bold whitespace-nowrap tabular-nums`}>{money(a.currency, a.balance)}</td>
                      <td className={`${cell} text-muted`}>{accountWords[a.code] ? t(accountWords[a.code].meaning) : ""}</td>
                    </tr>
                  ))}
                  <tr className="border-t border-line/40">
                    <td className={`${cell} font-semibold`}>{fill(t("accWallets"), { count: String(positions.data.wallets.count) })}</td>
                    <td className={cell}>MYR</td>
                    <td className={`${cell} text-right font-bold whitespace-nowrap tabular-nums`}>{formatMYR(positions.data.wallets.balance)}</td>
                    <td className={`${cell} text-muted`}>{t("accWalletsMeaning")}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            {(() => {
              const sums = sumByCurrency(positions.data.accounts, positions.data.wallets.balance);
              return <p className="text-sm text-muted">{fill(t("positionsSum"), { myr: formatMYR(sums.MYR), idr: formatIDR(sums.IDR) })}</p>;
            })()}
          </div>
        )}
      </Section>

      <div className="grid gap-6 lg:grid-cols-2">
        {rates.kind === "ready" ? <RateChart hours={rates.data.hours} /> : <Section title={t("rateChartTitle")} state={rates} reload={reloadRates}>{null}</Section>}
        {volume.kind === "ready" ? <VolumeChart days={volume.data.days} /> : <Section title={t("volumeChartTitle")} state={volume} reload={reloadVolume}>{null}</Section>}
      </div>

      <Section title={t("ledgerTitle")} state={ledger} reload={reloadLedger}>
        <label className="flex w-fit flex-col gap-1 text-sm font-semibold">
          {t("ledgerKind")}
          <select value={kind} onChange={(e) => setKind(e.target.value)} className={`h-11 rounded-xl border-2 border-line bg-surface px-3 text-base font-normal ${focusRing}`}>
            <option value="">{t("kindAll")}</option>
            {ledgerKinds.map((k) => <option key={k} value={k}>{t(kindWords[k])}</option>)}
          </select>
        </label>
        {rows.length === 0 ? (
          <p className="rounded-card bg-panel px-4 py-5 text-base text-muted">{t("ledgerEmpty")}</p>
        ) : (
          <div className="overflow-x-auto rounded-card border-2 border-line">
            <table className="w-full min-w-[720px] text-[15px]">
              <thead className="bg-panel">
                <tr>
                  {(["#", "colTime", "ledgerKind", "colEntries"] as const).map((k) => (
                    <th key={k} className={`${cell} text-left font-semibold`}>{k === "#" ? "#" : t(k)}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((tx) => (
                  <tr key={tx.id} className="border-t border-line/40">
                    <td className={`${cell} tabular-nums`}>{tx.id}</td>
                    <td className={`${cell} whitespace-nowrap tabular-nums`}>{new Date(tx.created_at).toLocaleString(lang === "id" ? "id-ID" : "en-MY", { dateStyle: "short", timeStyle: "short", hourCycle: "h23" })}</td>
                    <td className={cell}>
                      <span className="font-semibold">{t(kindWords[tx.kind as LedgerKind] ?? "kindAll")}</span>
                      {tx.reverses_id !== null && <div className="text-[13px] text-muted">{fill(t("reverses"), { id: String(tx.reverses_id) })}</div>}
                      <div className="max-w-56 truncate text-[13px] text-muted" title={tx.key}>{tx.key}</div>
                    </td>
                    <td className={cell}>
                      <ul className="flex flex-col gap-1">
                        {tx.entries.map((e, i) => (
                          <li key={i} className="flex justify-between gap-6">
                            <span>{entryName(e)}</span>
                            <span className={`whitespace-nowrap tabular-nums font-semibold ${e.amount < 0 ? "" : "text-ok"}`}>{e.amount > 0 ? "+" : ""}{money(e.currency, e.amount)}</span>
                          </li>
                        ))}
                      </ul>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
        {more.failed && <Alert title={t("officeSectionError")} body={t("homeErrorBody")} />}
        {next !== undefined && (
          <PrimaryButton type="button" onClick={loadMore} busy={more.busy} fit>{t("ledgerMore")}</PrimaryButton>
        )}
      </Section>
    </div>
  );
}
