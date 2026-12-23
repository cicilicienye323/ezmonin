import { useContext, useState, type FormEvent, type ReactNode } from "react";
import { api, type OperatorMe } from "./api";
import { fill } from "./i18n";
import { lockTime } from "./pages";
import { Alert, Field, focusRing, LangContext, LangSwitch, PrimaryButton, useT } from "./ui";

// White bar on top of every back office screen: name of the product and area, then the controls.
function OfficeTopbar({ children }: { children?: ReactNode }) {
  const t = useT();
  return (
    <header className="flex h-19 items-center justify-between gap-4 border-b border-ink/15 px-8">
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
        {state.kind === "ready" && <span className="truncate text-sm text-muted">{state.me.name}</span>}
        {state.kind === "loading" && <span aria-hidden="true" className="h-4 w-40 rounded-full bg-panel" />}
        <LangSwitch />
        <button
          type="button"
          onClick={signOut}
          disabled={busy}
          className={`h-11 shrink-0 cursor-pointer rounded-full border-[1.5px] border-ink px-7 text-base font-bold disabled:cursor-wait ${focusRing}`}
        >
          {t("officeSignOut")}
        </button>
      </OfficeTopbar>
      <main className="flex flex-col gap-2 px-8 pt-10">
        {state.kind === "loading" && (
          <>
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-7.5 w-70 rounded-lg bg-panel" />
          </>
        )}
        {state.kind === "ready" && (
          <>
            <h1 className="text-[26px] font-bold">{t("officeSignedIn")}</h1>
            <p className="text-base text-muted">{t("officeEmpty")}</p>
          </>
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
