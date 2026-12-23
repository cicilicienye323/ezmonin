import { useCallback, useContext, useEffect, useState, type FormEvent } from "react";
import { api, type Me, type Transfer } from "./api";
import { checkSignup, retryMinutes, type FieldErrors } from "./forms";
import { fill, type MessageKey } from "./i18n";
import { formatMYR } from "./money";
import { statusKey } from "./timeline";
import { Alert, Field, LangContext, PinField, PrimaryButton, Screen, SecondaryButton, SwitchLink, TextButton, Topbar, useT } from "./ui";

type Nav = { go: (path: string) => void; onSignedIn: (me: Me) => void };

type Problem = { title: string; body: string } | null;

const fieldCodes = new Set(["invalid_name", "invalid_phone", "invalid_pin", "weak_pin", "pin_mismatch"]);

export function lockTime(iso: string, lang: string): string {
  return new Intl.DateTimeFormat(lang === "id" ? "id-ID" : "en-MY", { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(new Date(iso));
}

export function SignupPage({ go, onSignedIn }: Nav) {
  const t = useT();
  const [name, setName] = useState("");
  const [phone, setPhone] = useState("");
  const [pin, setPin] = useState("");
  const [pin2, setPin2] = useState("");
  const [errors, setErrors] = useState<FieldErrors>({});
  const [problem, setProblem] = useState<Problem>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setProblem(null);
    const local = checkSignup(pin, pin2);
    setErrors(local);
    if (Object.keys(local).length > 0) return;
    setBusy(true);
    const r = await api.signup(name, phone, pin);
    setBusy(false);
    if (r.ok) return onSignedIn(r.data);
    if (r.error === "invalid_input") {
      setErrors((r.body.fields ?? {}) as FieldErrors);
    } else if (r.error === "too_many_attempts") {
      setProblem({ title: t("tooManyTriesTitle"), body: fill(t("tooManyTriesBody"), { n: retryMinutes(r.body.retry_after) }) });
    } else if (r.error === "phone_taken") {
      setProblem({ title: t("phoneTakenTitle"), body: t("phoneTakenBody") });
    } else {
      setProblem({ title: t("offlineTitle"), body: t("signupOfflineBody") });
    }
  }

  const err = (f: keyof FieldErrors) => (errors[f] && fieldCodes.has(errors[f]!) ? t(errors[f] as MessageKey) : undefined);

  return (
    <Screen>
      <Topbar />
      <form noValidate onSubmit={submit} className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("signupTitle")}</h1>
        {problem && <Alert {...problem} />}
        <Field label={t("nameLabel")} value={name} onChange={setName} placeholder={t("namePlaceholder")} error={err("name")} autoComplete="name" />
        <Field label={t("phoneLabel")} value={phone} onChange={setPhone} prefix="+60" type="tel" placeholder="12-345 6789" help={t("phoneHelp")} error={err("phone")} autoComplete="tel-national" />
        <PinField label={t("pinNewLabel")} value={pin} onChange={setPin} help={t("pinNewHelp")} error={err("pin")} autoComplete="new-password" digitsInHelp />
        <PinField label={t("pinAgainLabel")} value={pin2} onChange={setPin2} error={err("pin2")} autoComplete="new-password" />
        <PrimaryButton busy={busy}>{busy ? t("signupBusy") : t("signupButton")}</PrimaryButton>
        <SwitchLink question={t("haveAccount")} label={t("loginButton")} href="/masuk" go={go} />
      </form>
    </Screen>
  );
}

export function LoginPage({ go, onSignedIn }: Nav) {
  const t = useT();
  const { lang } = useContext(LangContext);
  const [phone, setPhone] = useState("");
  const [pin, setPin] = useState("");
  const [problem, setProblem] = useState<Problem>(null);
  const [pinBad, setPinBad] = useState(false);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem(null);
    const r = await api.login(phone, pin);
    setBusy(false);
    if (r.ok) return onSignedIn(r.data);
    // The typed phone stays; the PIN is cleared so it can be typed again.
    setPin("");
    if (r.error === "wrong_credentials") {
      setPinBad(true);
      setProblem({ title: t("wrongTitle"), body: t("wrongBody") });
    } else if (r.error === "too_many_attempts") {
      setPinBad(false);
      setProblem({ title: t("tooManyTriesTitle"), body: fill(t("tooManyTriesBody"), { n: retryMinutes(r.body.retry_after) }) });
    } else if (r.error === "locked") {
      setPinBad(false);
      const time = lockTime(String(r.body.locked_until), lang);
      setProblem({ title: fill(t("lockedTitle"), { time }), body: fill(t("lockedBody"), { time }) });
    } else {
      setPinBad(false);
      setProblem({ title: t("offlineTitle"), body: t("loginOfflineBody") });
    }
  }

  return (
    <Screen>
      <Topbar />
      <form noValidate onSubmit={submit} className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("loginTitle")}</h1>
        {problem && <Alert {...problem} />}
        <Field label={t("phoneLabel")} value={phone} onChange={setPhone} prefix="+60" type="tel" placeholder="12-345 6789" autoComplete="tel-national" />
        <PinField
          label={t("pinLabel")}
          value={pin}
          onChange={(v) => {
            setPin(v);
            setPinBad(false);
          }}
          help={t("pinLoginHelp")}
          invalid={pinBad}
          autoComplete="current-password"
        />
        <PrimaryButton busy={busy}>{busy ? t("loginBusy") : t("loginButton")}</PrimaryButton>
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

export function HomePage({ state, reload, onSignedOut, go }: { state: HomeState; reload: () => void; onSignedOut: () => void; go: (path: string) => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);
  const [wallet, setWallet] = useState<WalletState>({ kind: "loading" });

  const [recent, setRecent] = useState<Transfer[]>([]);

  const loadWallet = useCallback(async () => {
    setWallet({ kind: "loading" });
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

  async function logout() {
    setBusy(true);
    await api.logout();
    setBusy(false);
    onSignedOut();
  }

  return (
    <Screen>
      <Topbar>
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
        {view === "error" && (
          <>
            <Alert title={t("homeErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={state.kind === "error" ? reload : loadWallet}>{t("homeReload")}</PrimaryButton>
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
        <TextButton onClick={() => go("/penerima")}>{t("recipientsLink")}</TextButton>
        <TextButton onClick={logout} busy={busy}>{t("logoutButton")}</TextButton>
      </div>
    </Screen>
  );
}
