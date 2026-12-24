import { useCallback, useContext, useEffect, useState, type FormEvent } from "react";
import { api, type Me, type Topup, type Transfer } from "./api";
import { checkName, checkPhone, checkPin, checkSignup, formatPhone, initials, retryMinutes, type FieldErrors } from "./forms";
import { fill, type MessageKey } from "./i18n";
import { formatMYR } from "./money";
import { statusKey } from "./timeline";
import { Alert, BottomNav, Field, focusRing, LangContext, LangSwitch, PinPad, PrimaryButton, Screen, SecondaryButton, Spinner, SwitchLink, TitleBar, Topbar, useT } from "./ui";

type Nav = { go: (path: string) => void; onSignedIn: (me: Me) => void };

type Problem = { title: string; body: string } | null;

const fieldCodes = new Set(["invalid_name", "invalid_phone", "invalid_pin", "weak_pin", "pin_mismatch"]);

export function lockTime(iso: string, lang: string): string {
  return new Intl.DateTimeFormat(lang === "id" ? "id-ID" : "en-MY", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(iso));
}

// useBlocked keeps the main button off until a time the server named, like the end of a lock.
function useBlocked() {
  const [until, setUntil] = useState(0);
  useEffect(() => {
    if (!until) return;
    const timer = setTimeout(() => setUntil(0), Math.max(0, until - Date.now()));
    return () => clearTimeout(timer);
  }, [until]);
  return [until > 0, setUntil] as const;
}

// retryAt is the time the server's retry_after seconds end, at least one second from now.
function retryAt(seconds: unknown): number {
  const s = Number(seconds);
  return Date.now() + (Number.isFinite(s) && s > 1 ? s : 1) * 1000;
}

type SignupStep = "details" | "pin" | "pin2";

// Sign-up is three screens: name and phone, the new PIN, the PIN again. The account is made
// only after the second PIN, in one request, so a step left halfway leaves nothing behind.
export function SignupPage({ go, onSignedIn }: Nav) {
  const t = useT();
  const [step, setStep] = useState<SignupStep>("details");
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("");
  const [pin, setPin] = useState("");
  const [pin2, setPin2] = useState("");
  const [errors, setErrors] = useState<FieldErrors>({});
  const [padError, setPadError] = useState<MessageKey | null>(null);
  const [problem, setProblem] = useState<Problem>(null);
  const [blocked, setBlockedUntil] = useBlocked();
  const [busy, setBusy] = useState(false);

  function details(e: FormEvent) {
    e.preventDefault();
    if (blocked) return;
    const found: FieldErrors = {};
    const nameError = checkName(name);
    const phoneError = checkPhone(phone);
    if (nameError) found.name = nameError;
    if (phoneError) found.phone = phoneError;
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    setProblem(null);
    setPin("");
    setPadError(null);
    setStep("pin");
  }

  function typePin(v: string) {
    setPin(v);
    setPadError(null);
    if (v.length < 6) return;
    const weak = checkPin(v);
    if (weak) {
      setPin("");
      return setPadError(weak as MessageKey);
    }
    setPin2("");
    setStep("pin2");
  }

  // backToDetails ends the PIN steps with a message on the first screen; the PINs are typed again.
  function backToDetails(p: Problem, fields: FieldErrors = {}) {
    setPin("");
    setPin2("");
    setErrors(fields);
    setProblem(p);
    setStep("details");
  }

  async function typePin2(v: string) {
    setPin2(v);
    setPadError(null);
    if (v.length < 6 || busy) return;
    if (checkSignup(pin, v).pin2) {
      setPin2("");
      return setPadError("pin_mismatch");
    }
    setBusy(true);
    const r = await api.signup(name, phone, pin);
    setBusy(false);
    if (r.ok) return onSignedIn(r.data);
    setPin2("");
    if (r.error === "invalid_input") {
      const fields = (r.body.fields ?? {}) as FieldErrors;
      if (fields.name || fields.phone) return backToDetails(null, fields);
      setPin("");
      setPadError(fieldCodes.has(fields.pin ?? "") ? (fields.pin as MessageKey) : "invalid_pin");
      return setStep("pin");
    }
    if (r.error === "too_many_attempts") {
      setBlockedUntil(retryAt(r.body.retry_after));
      return backToDetails({ title: t("tooManyTriesTitle"), body: fill(t("tooManyTriesBody"), { n: retryMinutes(r.body.retry_after) }) });
    }
    if (r.error === "phone_taken") return backToDetails({ title: t("phoneTakenTitle"), body: t("phoneTakenBody") });
    setPadError("pinOffline");
  }

  const err = (f: keyof FieldErrors) => (errors[f] && fieldCodes.has(errors[f]!) ? t(errors[f] as MessageKey) : undefined);

  if (step !== "details") {
    const first = step === "pin";
    return (
      <Screen>
        <TitleBar
          title={t("signupButton")}
          onBack={() => {
            setPadError(null);
            setPin2("");
            if (first) setStep("details");
            else {
              setPin("");
              setStep("pin");
            }
          }}
        />
        <PinPad
          key={step}
          title={first ? t("pinNewTitle") : t("pinAgainLabel")}
          value={first ? pin : pin2}
          onChange={first ? typePin : typePin2}
          error={padError ? t(padError) : undefined}
          busy={busy ? t("signupBusy") : undefined}
          autoComplete="new-password"
        />
      </Screen>
    );
  }

  return (
    <Screen>
      <Topbar />
      <form noValidate onSubmit={details} className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("signupTitle")}</h1>
        {problem && <Alert {...problem} />}
        <Field label={t("nameLabel")} value={name} onChange={setName} placeholder={t("namePlaceholder")} error={err("name")} autoComplete="name" />
        <Field label={t("phoneLabel")} value={phone} onChange={setPhone} prefix="+60" type="tel" placeholder="12-345 6789" error={err("phone")} autoComplete="tel-national" />
        <PrimaryButton off={blocked}>{t("next")}</PrimaryButton>
        <SwitchLink question={t("haveAccount")} label={t("loginButton")} href="/masuk" go={go} />
      </form>
    </Screen>
  );
}

// Sign-in is two screens: the phone number, then the PIN, which is sent on its sixth digit.
export function LoginPage({ go, onSignedIn }: Nav) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [step, setStep] = useState<"phone" | "pin">("phone");
  const [phone, setPhone] = useState("");
  const [phoneError, setPhoneError] = useState<string | null>(null);
  const [pin, setPin] = useState("");
  const [padError, setPadError] = useState<MessageKey | null>(null);
  const [problem, setProblem] = useState<Problem>(null);
  const [blocked, setBlockedUntil] = useBlocked();
  const [busy, setBusy] = useState(false);

  function next(e: FormEvent) {
    e.preventDefault();
    if (blocked) return;
    const found = checkPhone(phone);
    setPhoneError(found);
    if (found) return;
    setProblem(null);
    setPin("");
    setPadError(null);
    setStep("pin");
  }

  async function typePin(v: string) {
    setPin(v);
    setPadError(null);
    if (v.length < 6 || busy) return;
    setBusy(true);
    const r = await api.login(phone, v);
    setBusy(false);
    if (r.ok) return onSignedIn(r.data);
    // The typed phone stays; the PIN is cleared so it can be typed again.
    setPin("");
    if (r.error === "wrong_credentials") return setPadError("wrongTitle");
    if (r.error === "too_many_attempts") {
      setBlockedUntil(retryAt(r.body.retry_after));
      setProblem({ title: t("tooManyTriesTitle"), body: fill(t("tooManyTriesBody"), { n: retryMinutes(r.body.retry_after) }) });
      return setStep("phone");
    }
    if (r.error === "locked") {
      const until = String(r.body.locked_until);
      const time = lockTime(until, lang);
      setBlockedUntil(Math.max(Date.parse(until) || 0, Date.now() + 1000));
      setProblem({ title: fill(t("lockedTitle"), { time }), body: fill(t("lockedBody"), { time }) });
      return setStep("phone");
    }
    setPadError("pinOffline");
  }

  if (step === "pin") {
    return (
      <Screen>
        <TitleBar
          title={t("loginBar")}
          onBack={() => {
            setPadError(null);
            setStep("phone");
          }}
        />
        <PinPad
          title={t("pinEnterTitle")}
          value={pin}
          onChange={typePin}
          error={padError ? t(padError) : undefined}
          busy={busy ? t("loginBusy") : undefined}
          autoComplete="current-password"
        />
      </Screen>
    );
  }

  return (
    <Screen>
      <Topbar />
      <form noValidate onSubmit={next} className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("loginTitle")}</h1>
        {problem && <Alert {...problem} />}
        <Field
          label={t("phoneLabel")}
          value={phone}
          onChange={(v) => {
            setPhone(v);
            setPhoneError(null);
          }}
          prefix="+60"
          type="tel"
          placeholder="12-345 6789"
          error={phoneError ? t(phoneError as MessageKey) : undefined}
          autoComplete="tel-national"
        />
        <PrimaryButton off={blocked}>{t("next")}</PrimaryButton>
        <SwitchLink question={t("noAccount")} label={t("signupButton")} href="/daftar" go={go} />
      </form>
    </Screen>
  );
}

export type HomeState = { kind: "loading" } | { kind: "error" } | { kind: "ready"; me: Me };

// amountSize keeps the balance on one line in the 342 px block: 44 px fits 13 characters (RM100,000.00).
// limit: 34 px fits 18 characters (RM9,999,999,999.99); larger balances wrap.
function amountSize(text: string): string {
  return text.length > 13 ? "text-[34px]" : "text-[44px]";
}

type WalletState = { kind: "loading" } | { kind: "error" } | { kind: "ready"; balance: number };

// limit: the home screen shows the newest 5; the API gives up to 20.
const recentCount = 5;

// Coming back from Stripe proves nothing; the webhook credits. So /topup/<id> is Beranda that reads the
// top-up every 2 seconds for 60 seconds: a card under the balance while it waits, a sheet once it ends.
const topupPollEvery = 2000;
const topupPollFor = 60000;

type TopupView = { topup: Topup | null; slow: boolean };

function useTopupResult(id: string | undefined, go: (path: string, replace?: boolean) => void, onPaid: () => Promise<void>) {
  const [view, setView] = useState<TopupView | null>(id ? { topup: null, slow: false } : null);
  useEffect(() => {
    if (!id) return;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const deadline = Date.now() + topupPollFor;
    async function check() {
      const r = await api.topup(id!);
      if (stopped) return;
      // 401 is handled by Beranda's own session check; an unknown top-up just shows Beranda.
      if (!r.ok && (r.status === 404 || r.status === 401)) return go("/", true);
      // A paid sheet waits for the new balance, so it never shows the balance from before.
      if (r.ok && r.data.status === "paid") await onPaid();
      if (stopped) return;
      if (r.ok) setView((v) => ({ topup: r.data, slow: v?.slow ?? false }));
      if (r.ok && r.data.status !== "pending") return;
      // A failed read counts as still waiting; the next read may work.
      if (Date.now() + topupPollEvery > deadline) return setView((v) => ({ topup: v?.topup ?? null, slow: true }));
      timer = setTimeout(check, topupPollEvery);
    }
    check();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [id, go, onPaid]);
  return view;
}

// TopupWaiting is the card under the balance while Stripe has not confirmed yet.
function TopupWaiting({ view }: { view: TopupView }) {
  const t = useT();
  const amount = view.topup ? formatMYR(view.topup.amount) : "";
  return (
    <div role="status" aria-busy={!view.slow || undefined} className="flex gap-3 rounded-card bg-panel px-4 py-3.5">
      <span aria-hidden="true" className={`mt-0.5 size-[18px] shrink-0 rounded-full border-2 border-warn ${view.slow ? "" : "animate-spin border-t-transparent"}`} />
      <span className="flex flex-col gap-0.5">
        <strong className="text-[15px] font-bold">{fill(t(view.slow ? "topupSlowCard" : "topupWaitingCard"), { amount })}</strong>
        <span className="text-sm leading-5 text-muted">{t(view.slow ? "topupSlowBody" : "topupWaitingBody")}</span>
      </span>
    </div>
  );
}

// TopupSheet slides up over Beranda when the top-up has ended, paid or not.
function TopupSheet({ topup, balance, close, go }: { topup: Topup; balance: number | null; close: () => void; go: (path: string, replace?: boolean) => void }) {
  const t = useT();
  const paid = topup.status === "paid";
  return (
    <div className="fixed inset-0 z-10 mx-auto flex max-w-[390px] flex-col justify-end bg-ink/50" onKeyDown={(e) => e.key === "Escape" && close()}>
      <div role="dialog" aria-modal="true" aria-labelledby="topup-sheet-title" className="flex flex-col items-center rounded-t-block bg-surface px-6 pt-3 pb-8 text-center">
        <span aria-hidden="true" className="h-1 w-10 rounded-full bg-line/60" />
        <span aria-hidden="true" className={`mt-6 flex size-12 items-center justify-center rounded-full text-lg font-bold text-on-primary ${paid ? "bg-ok" : "bg-bad"}`}>{paid ? "✓" : "✕"}</span>
        <h2 id="topup-sheet-title" className="mt-4 text-xl font-bold">{t(paid ? "topupPaidTitle" : "topupFailedTitle")}</h2>
        <span className="mt-1 text-[26px] leading-tight font-extrabold tabular-nums">{formatMYR(topup.amount)}</span>
        <p className="mt-2 text-sm text-muted">{paid && balance !== null ? fill(t("topupPaidBalance"), { balance: formatMYR(balance) }) : paid ? t("topupPaidBody") : t("topupUnchanged")}</p>
        <div className="mt-6 flex w-full flex-col gap-3">
          {paid ? (
            <PrimaryButton type="button" onClick={close}>{t("done")}</PrimaryButton>
          ) : (
            <>
              <PrimaryButton type="button" onClick={() => go("/topup")}>{t("topupAgain")}</PrimaryButton>
              <SecondaryButton onClick={close}>{t("close")}</SecondaryButton>
            </>
          )}
        </div>
      </div>
    </div>
  );
}

export function HomePage({ state, reload, go, topupId }: { state: HomeState; reload: () => void; go: (path: string, replace?: boolean) => void; topupId?: string }) {
  const t = useT();
  const [wallet, setWallet] = useState<WalletState>({ kind: "loading" });

  const [recent, setRecent] = useState<Transfer[]>([]);

  // quiet keeps the old balance on screen while the new one loads, as after a top-up is paid.
  const loadWallet = useCallback(async (quiet?: boolean) => {
    if (!quiet) setWallet({ kind: "loading" });
    const [r, list] = await Promise.all([api.wallet(), api.transfers()]);
    setWallet(r.ok ? { kind: "ready", balance: r.data.balance } : { kind: "error" });
    // The list is extra: when it fails to load, the section stays hidden and the balance still shows.
    setRecent(list.ok ? list.data.transfers.slice(0, recentCount) : []);
  }, []);

  // The balance loads once the account is known, and again after every reload of the account.
  useEffect(() => {
    if (state.kind === "ready") loadWallet();
  }, [state.kind, loadWallet]);

  // Loading never shows RM0.00: an empty wallet and a balance not loaded yet must look different.
  const view = state.kind === "error" || wallet.kind === "error" ? "error" : state.kind === "ready" && wallet.kind === "ready" ? "ready" : "loading";

  const onPaid = useCallback(() => loadWallet(true), [loadWallet]);
  const topup = useTopupResult(topupId, go, onPaid);
  const ended = topup?.topup && topup.topup.status !== "pending";

  return (
    <Screen nav={<BottomNav active="home" go={go} />}>
      <Topbar lang={false}>
        <div className="mt-8 flex flex-col" aria-busy={view === "loading" || undefined}>
          {view === "loading" && (
            <>
              <span className="sr-only">{t("loading")}</span>
              <span aria-hidden="true" className="h-6 w-40 rounded-full bg-on-brand/10" />
              <span aria-hidden="true" className="mt-4 h-5 w-28 rounded-full bg-on-brand/10" />
              <span aria-hidden="true" className="mt-1 h-14 w-56 rounded-2xl bg-on-brand/10" />
            </>
          )}
          {view === "error" && <span className="text-[17px] font-semibold text-on-brand-muted">{t("hello")}</span>}
          {view === "ready" && state.kind === "ready" && wallet.kind === "ready" && (
            <>
              <span className="text-[17px] font-semibold break-words text-on-brand-muted">
                {t("hello")} {state.me.name}
              </span>
              <span className="mt-4 text-[15px] font-medium text-on-brand-muted">{t("walletBalance")}</span>
              <span className={`mt-1 leading-tight font-extrabold tracking-[-1px] tabular-nums ${amountSize(formatMYR(wallet.balance))}`}>{formatMYR(wallet.balance)}</span>
            </>
          )}
        </div>
        <div className="mt-8 flex flex-col gap-3 pb-3">
          <PrimaryButton type="button" onClick={() => go("/kirim")}>{t("sendTitle")}</PrimaryButton>
          <SecondaryButton onClick={() => go("/topup")}>{t("topupTitle")}</SecondaryButton>
        </div>
      </Topbar>
      <div className="flex flex-col gap-4 px-6 pt-6 pb-10">
        {topup?.topup && !ended && <TopupWaiting view={topup} />}
        {view === "error" && (
          <>
            <Alert title={t("homeErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={state.kind === "error" ? reload : () => loadWallet()}>{t("homeReload")}</PrimaryButton>
          </>
        )}
        {view === "ready" && recent.length > 0 && (
          <section aria-labelledby="recent-title" className="flex flex-col gap-3">
            <h2 id="recent-title" className="text-[17px] font-bold">{t("recentTitle")}</h2>
            <ul className="flex flex-col gap-2">
              {recent.map((tr) => (
                <li key={tr.id}>
                  <button type="button" onClick={() => go(`/kiriman/${tr.id}`)}
                    className="flex min-h-14 w-full items-center justify-between gap-3 rounded-card border-2 border-line px-4 py-3 text-left focus-visible:outline-3 focus-visible:outline-offset-2 focus-visible:outline-ink">
                    <span className="flex min-w-0 flex-col">
                      <span className="text-[15px] font-bold break-words">{tr.recipient.holder_name}</span>
                      <span className={`text-[13px] font-semibold ${tr.status === "failed" || tr.status === "reversed" ? "text-bad" : tr.status === "paid" ? "text-ok" : "text-muted"}`}>{t(statusKey(tr.status))}</span>
                    </span>
                    <span className="text-[15px] font-bold tabular-nums">{formatMYR(tr.total)}</span>
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
      {ended && topup.topup && <TopupSheet topup={topup.topup} balance={wallet.kind === "ready" ? wallet.balance : null} close={() => go("/", true)} go={go} />}
    </Screen>
  );
}

// AccountPage is the Akun tab: who is signed in, the language, and signing out.
export function AccountPage({ state, reload, onSignedOut, go }: { state: HomeState; reload: () => void; onSignedOut: () => void; go: (path: string) => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);

  async function logout() {
    setBusy(true);
    await api.logout();
    setBusy(false);
    onSignedOut();
  }

  const row = "flex min-h-[70px] items-center gap-3.5 border-b border-panel";
  return (
    <Screen nav={<BottomNav active="account" go={go} />}>
      <div className="flex flex-col px-6 pt-7 pb-10">
        <h1 className="text-[26px] font-bold">{t("accountTitle")}</h1>
        <div className="mt-6 flex flex-col">
          {state.kind === "loading" && (
            <div aria-busy="true" className={row}>
              <span className="sr-only">{t("loading")}</span>
              <span aria-hidden="true" className="size-11 rounded-full bg-ink/8" />
              <span aria-hidden="true" className="h-5 w-40 rounded-full bg-ink/8" />
            </div>
          )}
          {state.kind === "error" && (
            <div className="flex flex-col gap-4 pb-4">
              <Alert title={t("homeErrorTitle")} body={t("homeErrorBody")} />
              <PrimaryButton type="button" onClick={reload}>{t("homeReload")}</PrimaryButton>
            </div>
          )}
          {state.kind === "ready" && (
            <div className={row}>
              <span aria-hidden="true" className="flex size-11 shrink-0 items-center justify-center rounded-full bg-panel text-[15px] font-bold">{initials(state.me.name)}</span>
              <span className="flex min-w-0 flex-col">
                <span className="text-base font-bold break-words">{state.me.name}</span>
                <span className="text-sm text-muted tabular-nums">{formatPhone(state.me.phone)}</span>
              </span>
            </div>
          )}
          <div className={`${row} justify-between`}>
            <span className="text-base font-semibold">{t("languageRow")}</span>
            <LangSwitch />
          </div>
          <button type="button" onClick={logout} disabled={busy} className={`${row} w-full cursor-pointer justify-between text-left text-base font-semibold text-bad disabled:cursor-wait ${focusRing}`}>
            <span className="flex items-center gap-2.5">
              {busy && <Spinner />}
              {t("logoutButton")}
            </span>
            <span aria-hidden="true" className="text-[26px] font-medium text-muted">›</span>
          </button>
        </div>
      </div>
    </Screen>
  );
}
