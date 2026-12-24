import { useCallback, useContext, useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Quote, type Recipient, type Transfer, type TransferStatus } from "./api";
import { maskAccount } from "./forms";
import { fill, type MessageKey } from "./i18n";
import { formatIDR, formatMYR, formatRate, sendAmount } from "./money";
import { lockTime } from "./pages";
import { AddRecipientRow, channelName, NoRecipients, RecipientRow } from "./recipients";
import { receiptHead, receiptTime, shareText, type ReceiptHead } from "./timeline";
import { Alert, Field, LangContext, PinPad, PrimaryButton, Screen, SecondaryButton, TitleBar, useT } from "./ui";

type Go = (to: string, replace?: boolean) => void;
type Problem = { title: string; body: string } | null;
type Step = "amount" | "recipient" | "confirm" | "pin";

// A quote is locked for 30 seconds. The countdown starts when the quote arrives, so a slow
// clock on the phone never shows more time than the server gives.
const quoteLife = 30;

// rateText writes a customer rate the way a price tag reads: RM1 = Rp4.375.
export function rateText(rate: number, t: (k: MessageKey) => string): string {
  return fill(t("rateValue"), { rate: formatRate(rate) });
}

// SendDetails is what the quote means, without boxes: the Rupiah received on top, then plain rows.
function SendDetails({ q, left, expired }: { q: Quote; left: number; expired: boolean }) {
  const t = useT();
  const line = "flex items-center justify-between gap-4 border-b border-panel py-3.5 text-[15px]";
  return (
    <div className="flex flex-col">
      <div className="flex flex-col border-b border-panel pb-3.5">
        <span className="text-sm text-muted">{t("receivedRow")}</span>
        <span className="text-[34px] leading-tight font-extrabold tracking-[-1px] tabular-nums">{formatIDR(q.idr_amount)}</span>
      </div>
      <div className={line}>
        <span className="flex flex-col">
          <span>{t("rateRow")}</span>
          {/* The countdown is read once by screen readers, not every second. */}
          <span role="timer" aria-live="off" className="text-sm text-muted">
            {expired ? t("lockOver") : fill(t("lockLeft"), { n: String(left) })}
          </span>
        </span>
        <span className="text-right tabular-nums">{rateText(q.rate, t)}</span>
      </div>
      <div className={line}>
        <span>{t("feeRow")}</span>
        <span className="tabular-nums">{formatMYR(q.fee)}</span>
      </div>
      <div className={`${line} border-b-0 font-bold`}>
        <span>{t("totalFromBalance")}</span>
        <span className="tabular-nums">{formatMYR(q.total)}</span>
      </div>
    </div>
  );
}

// Sending is four screens: the amount with its details, the recipient, Konfirmasi, and the PIN.
// The PIN goes out on its sixth digit; one key per quote keeps a retry from holding the money twice.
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
  // "Kirim lagi" on a receipt opens /kirim?penerima=<id>: after the details it skips the recipient list.
  const [preset] = useState(() => Number(new URLSearchParams(location.search).get("penerima")) || null);
  const [pin, setPin] = useState("");
  const [padError, setPadError] = useState<MessageKey | null>(null);
  // sendOff keeps Kirim off after the server refused this quote, like a short balance or a locked account.
  const [sendOff, setSendOff] = useState(false);
  const [sending, setSending] = useState(false);
  const intent = useRef<{ quoteId: number; key: string } | null>(null);

  const loadRecipients = useCallback(async () => {
    setRecipients(null);
    const r = await api.recipients();
    if (!r.ok && r.status === 401) return onSignedOut();
    setRecipients(r.ok ? r.data.recipients : "error");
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

  // A rate that runs out while the PIN is typed sends the Pengirim back to Konfirmasi for a new one.
  useEffect(() => {
    if (expired && step === "pin" && !sending) setStep("confirm");
  }, [expired, step, sending]);

  async function getQuote(e?: FormEvent) {
    e?.preventDefault();
    if (quoting) return;
    const amount = sendAmount(text);
    setInvalid(amount === null);
    if (amount === null) return;
    setProblem(null);
    setSendOff(false);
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

  // backToConfirm ends the PIN screen with a message on Konfirmasi; Kirim stays off for this quote.
  function backToConfirm(p: Problem) {
    setProblem(p);
    setSendOff(true);
    setStep("confirm");
  }

  async function typePin(v: string) {
    setPin(v);
    setPadError(null);
    if (v.length < 6 || sending || !quote || recipientId === null || expired) return;
    if (intent.current?.quoteId !== quote.q.id) intent.current = { quoteId: quote.q.id, key: crypto.randomUUID() };
    setSending(true);
    const r = await api.send(quote.q.id, recipientId, v, intent.current.key);
    if (r.ok) return go(`/kiriman/${r.data.id}`, true);
    setSending(false);
    setPin("");
    if (r.status === 401 && r.error !== "wrong_pin") return onSignedOut();
    if (r.error === "wrong_pin") return setPadError("wrongPinPad");
    if (r.error === "locked") {
      const time = lockTime(String(r.body.locked_until), lang);
      return backToConfirm({ title: fill(t("lockedTitle"), { time }), body: fill(t("lockedBody"), { time }) });
    }
    if (r.error === "quote_expired") {
      setQuote({ ...quote, until: 0 });
      return setStep("confirm");
    }
    if (r.error === "insufficient_funds") {
      const w = await api.wallet();
      const latest = w.ok ? w.data.balance : balance;
      if (w.ok) setBalance(w.data.balance);
      return backToConfirm({ title: t("insufficientTitle"), body: fill(t("insufficientBody"), { balance: latest === null ? "" : formatMYR(latest) }) });
    }
    setPadError(r.error === "offline" ? "pinOffline" : "sendFailedPad");
  }

  function back() {
    setProblem(null);
    setPadError(null);
    if (step === "amount") return go("/");
    if (step === "pin") return setStep("confirm");
    setSendOff(false);
    setStep(step === "confirm" ? "recipient" : "amount");
  }

  const chosen = Array.isArray(recipients) ? recipients.find((p) => p.id === recipientId) : undefined;

  // Once the 30 seconds are over, the only way on is a new rate.
  const renew = quote && expired && (
    <>
      <Alert title={t("quoteExpiredTitle")} body={t("quoteExpiredBody")} />
      <PrimaryButton type="button" busy={quoting} onClick={() => getQuote()}>
        {quoting ? t("quoteBusy") : t("newQuote")}
      </PrimaryButton>
    </>
  );

  const titles: Record<Step, MessageKey> = { amount: "sendTitle", recipient: "chooseRecipient", confirm: "confirmTitle", pin: "sendButton" };

  if (step === "pin" && quote && chosen) {
    return (
      <Screen>
        <TitleBar title={t(titles.pin)} onBack={back} />
        <PinPad
          title={t("pinEnterTitle")}
          value={pin}
          onChange={typePin}
          error={padError ? t(padError) : undefined}
          busy={sending ? t("sendBusy") : undefined}
          // off: a saved sign-in PIN filled in by a password manager must not send money on its own.
          autoComplete="off"
        />
      </Screen>
    );
  }

  return (
    <Screen>
      <TitleBar title={t(titles[step])} onBack={back} />
      <div className="flex flex-col gap-6 px-6 pt-6 pb-10">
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
              error={invalid ? t("topupInvalid") : undefined}
              autoComplete="off"
            />
            {!quote && <PrimaryButton busy={quoting}>{quoting ? t("quoteBusy") : t("quoteButton")}</PrimaryButton>}
          </form>
        )}

        {step === "amount" && quote && <SendDetails q={quote.q} left={left} expired={expired} />}
        {step === "amount" && renew}
        {step === "amount" && quote && !expired && short && balance !== null && (
          <Alert title={t("insufficientTitle")} body={fill(t("insufficientBody"), { balance: formatMYR(balance) })} />
        )}
        {step === "amount" && quote && !expired && !short && (
          <PrimaryButton
            type="button"
            onClick={() => {
              const known = Array.isArray(recipients) && recipients.some((p) => p.id === preset);
              if (known) setRecipientId(preset);
              setStep(known ? "confirm" : "recipient");
            }}
          >
            {t("next")}
          </PrimaryButton>
        )}

        {step === "recipient" && recipients === null && (
          <div aria-busy="true" className="flex flex-col gap-3">
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-14 rounded-card bg-ink/8" />
          </div>
        )}
        {step === "recipient" && recipients === "error" && (
          <>
            <Alert title={t("recipientsErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={loadRecipients}>{t("recipientsReload")}</PrimaryButton>
          </>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length === 0 && (
          <div className="flex flex-col gap-3">
            <AddRecipientRow go={go} />
            <NoRecipients />
          </div>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length > 0 && (
          <ul className="flex flex-col">
            {recipients.map((p) => (
              <li key={p.id}>
                {/* Tapping a recipient goes straight to Konfirmasi; after 30 seconds only a new rate goes on. */}
                <RecipientRow
                  p={p}
                  onClick={
                    expired
                      ? undefined
                      : () => {
                          setRecipientId(p.id);
                          setProblem(null);
                          setSendOff(false);
                          setStep("confirm");
                        }
                  }
                />
              </li>
            ))}
          </ul>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length > 0 && quote && !expired && (
          <p className="text-[15px] font-medium">{fill(t("lockedFor"), { n: String(left) })}</p>
        )}
        {step === "recipient" && Array.isArray(recipients) && recipients.length > 0 && renew}

        {step === "confirm" && quote && chosen && (
          <>
            {short && !problem && balance !== null && <Alert title={t("insufficientTitle")} body={fill(t("insufficientBody"), { balance: formatMYR(balance) })} />}
            <RecipientRow p={chosen} />
            <SendDetails q={quote.q} left={left} expired={expired} />
            {expired ? (
              renew
            ) : (
              <PrimaryButton
                type="button"
                off={sendOff || short}
                onClick={() => {
                  setPin("");
                  setPadError(null);
                  setStep("pin");
                }}
              >
                {t("sendButton")}
              </PrimaryButton>
            )}
          </>
        )}
      </div>
    </Screen>
  );
}

type TransferState = { kind: "loading" } | { kind: "error" } | { kind: "ready"; transfer: Transfer };

// The receipt reads the transfer again every 2 seconds for 60 seconds until the payout is final.
const pollEvery = 2000;
const pollFor = 60000;
const isFinal = (s: TransferStatus) => s === "paid" || s === "failed" || s === "reversed";

function StatusIcon({ icon }: { icon: ReceiptHead["icon"] }) {
  if (icon === "busy")
    return (
      <span aria-hidden="true" className="flex size-16 items-center justify-center rounded-full bg-panel">
        <span className="size-8 animate-spin rounded-full border-4 border-warn border-t-transparent" />
      </span>
    );
  return (
    <span aria-hidden="true" className={`flex size-16 items-center justify-center rounded-full text-[28px] font-extrabold ${icon === "ok" ? "bg-ok text-on-primary" : "bg-bad-bg text-bad"}`}>
      {icon === "ok" ? "✓" : "!"}
    </span>
  );
}

// TransferPage is the receipt of one transfer, like a bank's proof of payment.
export function TransferPage({ id, go, onSignedOut }: { id: string; go: Go; onSignedOut: () => void }) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [state, setState] = useState<TransferState>({ kind: "loading" });
  const [round, setRound] = useState(0);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const deadline = Date.now() + pollFor;
    setState({ kind: "loading" });
    async function read() {
      const r = await api.transfer(id);
      if (stopped) return;
      if (!r.ok && r.status === 401) return onSignedOut();
      if (!r.ok && r.status === 404) return go("/", true);
      if (r.ok) setState({ kind: "ready", transfer: r.data });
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

  // share hands the proof to the phone's share sheet; a browser without one copies it instead.
  async function share(tr: Transfer, title: string, time: string) {
    const text = shareText(tr, channelName[tr.recipient.channel], time, { title, to: t("recipientRow"), number: t("numberRow") });
    if (navigator.share) {
      try {
        await navigator.share({ title, text });
      } catch {
        // Closing the share sheet is not an error.
      }
      return;
    }
    await navigator.clipboard?.writeText(text);
    setCopied(true);
  }

  return (
    <Screen>
      <TitleBar title={t("transferTitle")} onBack={() => go("/")} />
      <div className="flex flex-col gap-6 px-6 pt-6 pb-10">
        {state.kind === "loading" && (
          <div aria-busy="true" className="flex flex-col items-center gap-3">
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="size-16 rounded-full bg-ink/8" />
            <span aria-hidden="true" className="h-6 w-48 rounded-full bg-ink/8" />
            <span aria-hidden="true" className="h-48 w-full rounded-card bg-ink/8" />
          </div>
        )}
        {state.kind === "error" && (
          <>
            <Alert title={t("transferErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={load}>{t("transferReload")}</PrimaryButton>
          </>
        )}
        {state.kind === "ready" && <Receipt tr={state.transfer} lang={lang} copied={copied} share={share} go={go} />}
      </div>
    </Screen>
  );
}

function Receipt({ tr, lang, copied, share, go }: { tr: Transfer; lang: string; copied: boolean; share: (tr: Transfer, title: string, time: string) => void; go: Go }) {
  const t = useT();
  const bank = channelName[tr.recipient.channel];
  const head = receiptHead(tr);
  const title = fill(t(head.title), { bank });
  const time = receiptTime(tr.created_at, lang);
  const row = "flex justify-between gap-4 text-[15px]";
  return (
    <>
      <div role="status" className="flex flex-col items-center gap-1 border-b border-panel pb-6 text-center">
        <StatusIcon icon={head.icon} />
        <h2 className="mt-3 text-xl font-bold break-words">{title}</h2>
        <span className="text-[34px] leading-tight font-extrabold tracking-[-1px] tabular-nums">{formatIDR(tr.idr_amount)}</span>
        {head.note && <p className="text-sm text-muted">{fill(t(head.note), { bank })}</p>}
      </div>
      <dl className="flex flex-col gap-4">
        <div className={row}>
          <dt className="text-muted">{t("recipientRow")}</dt>
          <dd className="text-right break-words">{tr.recipient.holder_name}</dd>
        </div>
        <div className={row}>
          <dt className="text-muted">{t("accountRow")}</dt>
          <dd className="tabular-nums">{bank} {maskAccount(tr.recipient.account)}</dd>
        </div>
        <div className={row}>
          <dt className="text-muted">{t("rateRow")}</dt>
          <dd className="tabular-nums">{rateText(tr.rate, t)}</dd>
        </div>
        <div className={row}>
          <dt className="text-muted">{t("feeRow")}</dt>
          <dd className="tabular-nums">{formatMYR(tr.fee)}</dd>
        </div>
        <div className={row}>
          <dt className="text-muted">{t("totalRow")}</dt>
          <dd className="font-bold tabular-nums">{formatMYR(tr.total)}</dd>
        </div>
        <div className={row}>
          <dt className="text-muted">{t("timeRow")}</dt>
          <dd className="tabular-nums">{time}</dd>
        </div>
        <div className={row}>
          <dt className="text-muted">{t("numberRow")}</dt>
          <dd className="tabular-nums">#{tr.id}</dd>
        </div>
      </dl>
      {tr.status === "paid" && tr.notice && (
        <div className="flex flex-col gap-2 rounded-card bg-panel px-4 py-3.5">
          <span className="text-[15px] font-bold">{t("noticeTitle")}</span>
          <p className="rounded-xl bg-surface px-3 py-2.5 text-[15px] leading-6 break-words">{tr.notice}</p>
          <span className="text-[13px] text-muted">{t("noticeNote")}</span>
        </div>
      )}
      <div className="flex flex-col gap-3">
        {tr.status === "paid" && (
          <PrimaryButton type="button" onClick={() => share(tr, title, time)}>{t("shareProof")}</PrimaryButton>
        )}
        {copied && <p role="status" className="text-center text-sm text-muted">{t("proofCopied")}</p>}
        <SecondaryButton onClick={() => go(`/kirim?penerima=${tr.recipient.id}`)}>{fill(t("sendAgain"), { label: tr.recipient.label })}</SecondaryButton>
      </div>
    </>
  );
}
