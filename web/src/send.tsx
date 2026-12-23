import { useCallback, useContext, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { api, type Quote, type Recipient, type Transfer, type TransferStatus } from "./api";
import { maskAccount } from "./forms";
import { fill } from "./i18n";
import { formatIDR, formatMYR, formatRate, sendAmount } from "./money";
import { lockTime } from "./pages";
import { channelName } from "./recipients";
import { transferSteps } from "./timeline";
import { Alert, Field, LangContext, PinField, PrimaryButton, Screen, TextButton, Topbar, useT } from "./ui";

type Go = (to: string, replace?: boolean) => void;
type Problem = { title: string; body: string } | null;
type Step = "amount" | "recipient" | "confirm";

// A quote is locked for 30 seconds. The countdown starts when the quote arrives, so a slow
// clock on the phone never shows more time than the server gives.
const quoteLife = 30;

function Row({ label, children, strong }: { label: string; children: ReactNode; strong?: boolean }) {
  return (
    <div className={`flex justify-between gap-4 text-[15px] ${strong ? "font-bold" : ""}`}>
      <span>{label}</span>
      <span className="text-right tabular-nums">{children}</span>
    </div>
  );
}

export function SendPage({ go, onSignedOut }: { go: Go; onSignedOut: () => void }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [step, setStep] = useState<Step>("amount");
  const [text, setText] = useState("");
  const [invalid, setInvalid] = useState(false);
  const [quote, setQuote] = useState<{ q: Quote; until: number } | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const [quoting, setQuoting] = useState(false);
  const [problem, setProblem] = useState<Problem>(null);
  const [balance, setBalance] = useState<number | null>(null);
  const [recipients, setRecipients] = useState<Recipient[] | "error" | null>(null);
  const [recipientId, setRecipientId] = useState<number | null>(null);
  const [pin, setPin] = useState("");
  const [pinBad, setPinBad] = useState(false);
  const [sending, setSending] = useState(false);
  // One key per quote: a retry of the same quote keeps it, so the money is held once.
  const intent = useRef<{ quoteId: number; key: string } | null>(null);

  const loadRecipients = useCallback(async () => {
    setRecipients(null);
    const r = await api.recipients();
    if (!r.ok && r.status === 401) return onSignedOut();
    setRecipients(r.ok ? r.data.recipients : "error");
    if (r.ok && r.data.recipients.length > 0) setRecipientId((id) => id ?? r.data.recipients[0].id);
  }, [onSignedOut]);

  useEffect(() => {
    api.wallet().then((r) => r.ok && setBalance(r.data.balance));
    loadRecipients();
  }, [loadRecipients]);

  useEffect(() => {
    if (!quote) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [quote]);

  const left = quote ? Math.max(0, Math.ceil((quote.until - now) / 1000)) : 0;
  const expired = quote !== null && left === 0;
  const short = quote !== null && balance !== null && quote.q.total > balance;

  async function getQuote(e?: FormEvent) {
    e?.preventDefault();
    if (quoting) return;
    const amount = sendAmount(text);
    setInvalid(amount === null);
    if (amount === null) return;
    setProblem(null);
    setQuoting(true);
    const r = await api.quote(amount);
    setQuoting(false);
    if (r.ok) {
      setNow(Date.now());
      return setQuote({ q: r.data, until: Date.now() + quoteLife * 1000 });
    }
    if (r.status === 401) return onSignedOut();
    if (r.error === "invalid_amount") return setInvalid(true);
    if (r.error === "too_many_quotes") return setProblem({ title: t("tooManyQuotesTitle"), body: t("tooManyQuotesBody") });
    if (r.error === "offline") return setProblem({ title: t("offlineTitle"), body: t("rateUnavailableBody") });
    setProblem({ title: t("rateUnavailableTitle"), body: t("rateUnavailableBody") });
  }

  async function send(e: FormEvent) {
    e.preventDefault();
    if (sending || !quote || recipientId === null || expired) return;
    if (intent.current?.quoteId !== quote.q.id) intent.current = { quoteId: quote.q.id, key: crypto.randomUUID() };
    setProblem(null);
    setSending(true);
    const r = await api.send(quote.q.id, recipientId, pin, intent.current.key);
    if (r.ok) return go(`/kiriman/${r.data.id}`, true);
    setSending(false);
    setPin("");
    setPinBad(r.error === "wrong_pin");
    if (r.status === 401 && r.error !== "wrong_pin") return onSignedOut();
    if (r.error === "wrong_pin") return setProblem({ title: t("wrongPinTitle"), body: t("wrongPinBody") });
    if (r.error === "locked") {
      const time = lockTime(String(r.body.locked_until), lang);
      return setProblem({ title: fill(t("lockedTitle"), { time }), body: fill(t("lockedBody"), { time }) });
    }
    if (r.error === "quote_expired") return setQuote({ ...quote, until: 0 });
    if (r.error === "insufficient_funds") return setProblem({ title: t("insufficientTitle"), body: fill(t("insufficientBody"), { balance: balance === null ? "" : formatMYR(balance) }) });
    if (r.error === "offline") return setProblem({ title: t("sendNotMadeTitle"), body: t("sendOfflineBody") });
    setProblem({ title: t("sendNotMadeTitle"), body: t("sendFailedBody") });
  }

  const chosen = Array.isArray(recipients) ? recipients.find((p) => p.id === recipientId) : undefined;

  const numbers = quote && (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-2 rounded-card border-2 border-line px-4 py-3.5">
        <Row label={t("rateRow")}>{fill(t("rateValue"), { rate: formatRate(quote.q.rate) })}</Row>
        <Row label={t("feeRow")}>{formatMYR(quote.q.fee)}</Row>
        <Row label={t("totalRow")} strong>
          {formatMYR(quote.q.total)}
        </Row>
      </div>
      <div className="flex flex-col gap-1 rounded-card bg-panel px-4 py-3.5">
        <span className="text-[15px] font-medium">{t("receivesLabel")}</span>
        <span className="text-[34px] leading-tight font-extrabold tracking-[-1px] tabular-nums">{formatIDR(quote.q.idr_amount)}</span>
      </div>
    </div>
  );

  // The lock line shows on every step; once the 30 seconds are over, the only way on is a new rate.
  const lock =
    quote &&
    (expired ? (
      <>
        <Alert title={t("quoteExpiredTitle")} body={t("quoteExpiredBody")} />
        <PrimaryButton type="button" busy={quoting} onClick={() => getQuote()}>
          {quoting ? t("quoteBusy") : t("newQuote")}
        </PrimaryButton>
      </>
    ) : (
      <p role="timer" aria-live="off" className="text-[15px] font-medium">
        {fill(t("lockedFor"), { n: String(left) })}
      </p>
    ));

  return (
    <Screen>
      <Topbar />
      <div className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] leading-tight font-bold">{step === "confirm" ? t("confirmTitle") : step === "recipient" ? t("chooseRecipient") : t("sendTitle")}</h1>
        {problem && <Alert {...problem} />}

        {step === "amount" && (
          <form noValidate onSubmit={getQuote} className="flex flex-col gap-6">
            <Field
              label={t("sendAmountLabel")}
              value={text}
              onChange={(v) => {
                setText(v);
                setInvalid(false);
                setQuote(null);
              }}
              prefix="RM"
              inputMode="decimal"
              placeholder="500.00"
              help={t("sendHelp")}
              error={invalid ? t("topupInvalid") : undefined}
              autoComplete="off"
            />
            {!quote && <PrimaryButton busy={quoting}>{quoting ? t("quoteBusy") : t("quoteButton")}</PrimaryButton>}
          </form>
        )}

        {step === "amount" && numbers}
        {step === "amount" && lock}

        {step === "amount" && quote && !expired && short && balance !== null && (
          <Alert title={t("insufficientTitle")} body={fill(t("insufficientBody"), { balance: formatMYR(balance) })} />
        )}
        {step === "amount" && quote && !expired && !short && (
          <PrimaryButton type="button" onClick={() => setStep("recipient")}>{t("next")}</PrimaryButton>
        )}

        {step === "recipient" && recipients === null && (
          <div aria-busy="true" className="flex flex-col gap-3">
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-24 rounded-card bg-ink/8" />
          </div>
        )}
        {step === "recipient" && recipients === "error" && (
          <>
            <Alert title={t("recipientsErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={loadRecipients}>{t("recipientsReload")}</PrimaryButton>
          </>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length === 0 && (
          <>
            <div className="flex flex-col gap-1 rounded-card bg-panel px-4 py-5">
              <strong className="text-[17px] font-bold">{t("recipientsEmpty")}</strong>
            </div>
            <PrimaryButton type="button" onClick={() => go("/penerima/baru")}>{t("addRecipient")}</PrimaryButton>
          </>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length > 0 && (
          <fieldset className="flex flex-col gap-3">
            <legend className="sr-only">{t("chooseRecipient")}</legend>
            {recipients.map((p) => (
              <label
                key={p.id}
                className="flex cursor-pointer flex-col gap-1 rounded-card border-2 border-line px-4 py-3.5 has-checked:border-primary has-checked:bg-panel has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ink"
              >
                <input type="radio" name="recipient" checked={recipientId === p.id} onChange={() => setRecipientId(p.id)} className="sr-only" />
                <strong className="text-[17px] font-bold break-words">{p.label}</strong>
                <span className="text-[15px] tabular-nums">
                  {channelName[p.channel]} {maskAccount(p.account)}
                </span>
                <span className="text-[15px] break-words">
                  {t("nameAtBank")} <b>{p.holder_name}</b> <span className="font-bold text-ok">{t("nameMatches")}</span>
                </span>
              </label>
            ))}
          </fieldset>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length > 0 && lock}
        {step === "recipient" && chosen && !expired && (
          <PrimaryButton type="button" onClick={() => setStep("confirm")}>{t("next")}</PrimaryButton>
        )}

        {step === "confirm" && quote && chosen && (
          <form noValidate onSubmit={send} className="flex flex-col gap-6">
            <div className="flex flex-col gap-2 rounded-card border-2 border-line px-4 py-3.5">
              <Row label={t("toRow")}>
                <span className="break-words">
                  {chosen.holder_name} ({channelName[chosen.channel]})
                </span>
              </Row>
              <Row label={t("takenRow")} strong>
                {formatMYR(quote.q.total)}
              </Row>
              <Row label={t("receivedRow")} strong>
                {formatIDR(quote.q.idr_amount)}
              </Row>
              <Row label={t("rateRow")}>{fill(t("rateValue"), { rate: formatRate(quote.q.rate) })}</Row>
            </div>
            {lock}
            {!expired && (
              <>
                <PinField label={t("pinLabel")} value={pin} onChange={setPin} invalid={pinBad} autoComplete="current-password" />
                <PrimaryButton busy={sending}>{sending ? t("sendBusy") : t("sendNow")}</PrimaryButton>
              </>
            )}
          </form>
        )}

        {step === "amount" ? (
          <TextButton onClick={() => go("/")}>{t("backHome")}</TextButton>
        ) : (
          <TextButton
            onClick={() => {
              setProblem(null);
              setStep(step === "confirm" ? "recipient" : "amount");
            }}
          >
            {t("back")}
          </TextButton>
        )}
      </div>
    </Screen>
  );
}

type TransferState = { kind: "loading" } | { kind: "error" } | { kind: "ready"; transfer: Transfer; balance: number | null };

// The screen reads the transfer again every 2 seconds for 60 seconds until the payout is final.
const marker = {
  done: "border-ok bg-ok text-on-primary",
  waiting: "border-line bg-surface text-transparent",
  failed: "border-bad bg-bad text-on-primary",
};

// Timeline shows the five steps with the server's time of each; a step not reached yet is grey.
function Timeline({ transfer }: { transfer: Transfer }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  return (
    <ol aria-label={t("stepsLabel")} className="flex flex-col gap-3">
      {transferSteps(transfer, channelName[transfer.recipient.channel]).map((s) => (
        <li key={s.key} className="flex items-start gap-3">
          <span aria-hidden="true" className={`mt-0.5 flex size-5 shrink-0 items-center justify-center rounded-full border-2 text-[12px] font-bold ${marker[s.state]}`}>
            {s.state === "failed" ? "!" : "✓"}
          </span>
          <span className={`flex-1 text-[15px] leading-6 break-words ${s.state === "waiting" ? "text-muted" : "font-semibold"} ${s.state === "failed" ? "text-bad" : ""}`}>
            {fill(t(s.key), { ...s.values, ...(s.reason ? { reason: t(s.reason) } : {}) })}
          </span>
          <span className="text-[15px] leading-6 text-muted tabular-nums">
            {s.state === "waiting" ? t("stepWaiting") : s.at ? lockTime(s.at, lang) : ""}
          </span>
        </li>
      ))}
    </ol>
  );
}

const pollEvery = 2000;
const pollFor = 60000;
const isFinal = (s: TransferStatus) => s === "paid" || s === "failed" || s === "reversed";

export function TransferPage({ id, go, onSignedOut }: { id: string; go: Go; onSignedOut: () => void }) {
  const t = useT();
  const [state, setState] = useState<TransferState>({ kind: "loading" });
  const [round, setRound] = useState(0);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const deadline = Date.now() + pollFor;
    setState({ kind: "loading" });
    async function read() {
      const [r, w] = await Promise.all([api.transfer(id), api.wallet()]);
      if (stopped) return;
      if (!r.ok && r.status === 401) return onSignedOut();
      if (!r.ok && r.status === 404) return go("/", true);
      if (r.ok) setState({ kind: "ready", transfer: r.data, balance: w.ok ? w.data.balance : null });
      else setState((s) => (s.kind === "ready" ? s : { kind: "error" }));
      if (r.ok && isFinal(r.data.status)) return;
      if (Date.now() + pollEvery > deadline) return;
      timer = setTimeout(read, pollEvery);
    }
    read();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [id, go, onSignedOut, round]);
  const load = () => setRound((n) => n + 1);

  let title = t("transferMadeTitle");
  let body = t("transferHeld");
  if (state.kind === "ready") {
    const tr = state.transfer;
    if (tr.status === "sent") [title, body] = [fill(t("transferSentTitle"), { bank: channelName[tr.recipient.channel] }), t("transferSentBody")];
    if (tr.status === "paid") [title, body] = [fill(t("transferPaidTitle"), { name: tr.recipient.holder_name }), t("transferPaidBody")];
    if (tr.status === "failed") [title, body] = [t("transferFailedTitle"), fill(t("transferFailedBody"), { amount: formatMYR(tr.total) })];
    if (tr.status === "reversed") [title, body] = [t("stepReversed"), fill(t("transferFailedBody"), { amount: formatMYR(tr.total) })];
  }

  return (
    <Screen>
      <Topbar />
      <div className="flex flex-col gap-6 px-6 pt-8 pb-10">
        {state.kind === "loading" && (
          <div aria-busy="true" className="flex flex-col gap-3">
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-8 w-48 rounded-full bg-ink/8" />
            <span aria-hidden="true" className="h-32 rounded-card bg-ink/8" />
          </div>
        )}
        {state.kind === "error" && (
          <>
            <Alert title={t("transferErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={load}>{t("transferReload")}</PrimaryButton>
          </>
        )}
        {state.kind === "ready" && (
          <>
            <div role="status" className="flex flex-col gap-2">
              <h1 className="text-[26px] leading-tight font-bold break-words">{title}</h1>
              <p className="text-[15px] leading-6 font-medium">{body}</p>
            </div>
            <Timeline transfer={state.transfer} />
            {state.transfer.status === "paid" && state.transfer.notice && (
              <div className="flex flex-col gap-2 rounded-card bg-panel px-4 py-3.5">
                <span className="text-[15px] font-bold">{t("noticeTitle")}</span>
                <p className="rounded-xl bg-surface px-3 py-2.5 text-[15px] leading-6 break-words">{state.transfer.notice}</p>
                <span className="text-[13px] text-muted">{t("noticeNote")}</span>
              </div>
            )}
            <div className="flex flex-col gap-2 rounded-card border-2 border-line px-4 py-3.5">
              <Row label={t("toRow")}>
                <span className="break-words">
                  {state.transfer.recipient.holder_name} ({channelName[state.transfer.recipient.channel]} {maskAccount(state.transfer.recipient.account)})
                </span>
              </Row>
              <Row label={t("takenRow")} strong>
                {formatMYR(state.transfer.total)}
              </Row>
              <Row label={t("receivedRow")} strong>
                {formatIDR(state.transfer.idr_amount)}
              </Row>
              <Row label={t("rateRow")}>{fill(t("rateValue"), { rate: formatRate(state.transfer.rate) })}</Row>
            </div>
            {state.balance !== null && (
              <div className="flex flex-col gap-1 rounded-card bg-panel px-4 py-3.5">
                <span className="text-[15px] font-medium">{t("walletNow")}</span>
                <span className="text-[34px] leading-tight font-extrabold tracking-[-1px] tabular-nums">{formatMYR(state.balance)}</span>
              </div>
            )}
          </>
        )}
        <PrimaryButton type="button" onClick={() => go("/")}>{t("backHome")}</PrimaryButton>
      </div>
    </Screen>
  );
}
