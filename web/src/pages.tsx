import { useContext, useState, type FormEvent } from "react";
import { api, type Me } from "./api";
import { checkSignup, type FieldErrors } from "./forms";
import { fill, type MessageKey } from "./i18n";
import { Alert, Field, LangContext, PinField, PrimaryButton, Screen, SecondaryButton, SwitchLink, Topbar, useT } from "./ui";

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

export function HomePage({ state, reload, onSignedOut }: { state: HomeState; reload: () => void; onSignedOut: () => void }) {
  const t = useT();
  const [busy, setBusy] = useState(false);

  async function logout() {
    setBusy(true);
    await api.logout();
    setBusy(false);
    onSignedOut();
  }

  return (
    <Screen>
      <Topbar>
        <div className="mt-8 flex flex-col gap-1" aria-busy={state.kind === "loading" || undefined}>
          {state.kind === "loading" ? (
            <>
              <span className="sr-only">{t("loading")}</span>
              <span aria-hidden="true" className="h-5 w-12 rounded-full bg-on-brand/10" />
              <span aria-hidden="true" className="h-8 w-48 rounded-full bg-on-brand/10" />
            </>
          ) : (
            <>
              <span className="text-[17px] font-semibold text-on-brand-muted">{t("hello")}</span>
              {state.kind === "ready" && <span className="text-[28px] leading-tight font-extrabold break-words">{state.me.name}</span>}
            </>
          )}
        </div>
        <div className="mt-8 pb-3">
          <SecondaryButton onClick={logout} busy={busy}>{t("logoutButton")}</SecondaryButton>
        </div>
      </Topbar>
      {state.kind === "error" && (
        <div className="flex flex-col gap-4 px-6 pt-6">
          <Alert title={t("homeErrorTitle")} body={t("homeErrorBody")} />
          <PrimaryButton type="button" onClick={reload}>{t("homeReload")}</PrimaryButton>
        </div>
      )}
    </Screen>
  );
}
