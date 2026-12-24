import { StrictMode, useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, type Me, type OperatorMe, type Reply } from "./api";
import { OfficeHomePage, OfficeSignInPage, type OfficeState } from "./backoffice";
import { isOffice, redirectFor, routeOf, signedInArea, topupIdOf, transferIdOf, type Route, type Session } from "./forms";
import { initialLang, LANG_STORAGE_KEY, messages, OFFICE_LANG_STORAGE_KEY, type Lang } from "./i18n";
import { AccountPage, HomePage, LoginPage, SignupPage, type HomeState } from "./pages";
import { NewRecipientPage, RecipientsPage } from "./recipients";
import { SendPage, TransferPage } from "./send";
import { TopupPage } from "./topup";
import { LangContext, LangSwitch } from "./ui";
import "./index.css";

type Health = "checking" | "ok" | "databaseUnreachable" | "apiUnreachable";

// Storage can be blocked by browser settings; the page still works, the choice is just not kept.
function readStoredLang(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function storeLang(key: string, lang: Lang) {
  try {
    localStorage.setItem(key, lang);
  } catch {
    // Not kept after reload, see readStoredLang.
  }
}

// useLang keeps one area's language: Pengirim screens and the back office each have their own.
function useLang(key: string, fallback: Lang) {
  const [lang, setLangState] = useState<Lang>(() => initialLang(readStoredLang(key), fallback));
  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);
  const setLang = (l: Lang) => {
    setLangState(l);
    storeLang(key, l);
  };
  return { lang, setLang };
}

type SessionState<T> = { kind: "unknown" } | { kind: "out" } | { kind: "error" } | { kind: "in"; me: T };

// useSession asks the API who is signed in, once on mount and again on reload.
function useSession<T>(fetchMe: () => Promise<Reply<T>>) {
  const [session, setSession] = useState<SessionState<T>>({ kind: "unknown" });
  const reload = useCallback(async () => {
    setSession({ kind: "unknown" });
    const r = await fetchMe();
    if (r.ok) setSession({ kind: "in", me: r.data });
    else if (r.status === 401) setSession({ kind: "out" });
    else setSession({ kind: "error" });
  }, [fetchMe]);
  useEffect(() => {
    reload();
  }, [reload]);
  return { session, setSession, reload };
}

// A failed check counts as signed in on the signed-in screens (their error state), and as signed out on the forms.
function sessionFor<T>(session: SessionState<T>, inArea: boolean): Session {
  if (session.kind === "in") return "in";
  if (session.kind === "out") return "out";
  return session.kind === "error" && !inArea ? "out" : "unknown";
}

type Go = (to: string, replace?: boolean) => void;

function useRedirect(target: string | null, go: Go) {
  useEffect(() => {
    if (target) go(target, true);
  }, [target, go]);
}

function StatusPage({ lang }: { lang: Lang }) {
  const [health, setHealth] = useState<Health>("checking");
  const t = messages[lang];

  useEffect(() => {
    fetch("/api/health")
      .then((r) => r.json())
      // The API answers "ok" or "database unreachable".
      .then((body: { status: string }) => setHealth(body.status === "ok" ? "ok" : "databaseUnreachable"))
      .catch(() => setHealth("apiUnreachable"));
  }, []);

  return (
    <main className="relative min-h-screen bg-surface text-ink grid place-items-center">
      <div className="absolute top-4 right-6">
        <LangSwitch />
      </div>
      <div className="text-center">
        <h1 className="text-logo font-extrabold">EZMonin</h1>
        <p className="text-muted">
          API: <span className={health === "ok" ? "text-ok" : "text-bad"}>{t[health]}</span>
        </p>
      </div>
    </main>
  );
}

function SenderApp({ route, path, go }: { route: Route; path: string; go: Go }) {
  const langState = useLang(LANG_STORAGE_KEY, "id");
  const { session, setSession, reload } = useSession<Me>(api.me);
  const target = redirectFor(route, sessionFor(session, signedInArea(route)));
  useRedirect(target, go);

  const signedIn = (me: Me) => {
    setSession({ kind: "in", me });
    go("/", true);
  };
  const signedOut = useCallback(() => {
    setSession({ kind: "out" });
    go("/masuk", true);
  }, [setSession, go]);
  const topupId = topupIdOf(path);
  const transferId = transferIdOf(path);

  let page = null;
  if (route === "status") page = <StatusPage lang={langState.lang} />;
  // While the session check runs, the forms stay hidden so a signed-in visitor never sees them flash.
  else if (target || (route !== "home" && route !== "account" && route !== "topupResult" && session.kind === "unknown")) page = null;
  else if (route === "signup") page = <SignupPage go={go} onSignedIn={signedIn} />;
  else if (route === "login") page = <LoginPage go={go} onSignedIn={signedIn} />;
  else if (route === "topup") page = <TopupPage go={go} onSignedOut={signedOut} />;
  else if (route === "recipients") page = <RecipientsPage go={go} onSignedOut={signedOut} />;
  else if (route === "newRecipient") page = <NewRecipientPage go={go} onSignedOut={signedOut} />;
  else if (route === "send") page = <SendPage go={go} onSignedOut={signedOut} />;
  else if (route === "transfer" && transferId) page = <TransferPage key={transferId} id={transferId} go={go} onSignedOut={signedOut} />;
  else if (route === "home" || route === "account" || route === "topupResult") {
    const state: HomeState = session.kind === "in" ? { kind: "ready", me: session.me } : session.kind === "error" ? { kind: "error" } : { kind: "loading" };
    // /topup/<id> is Beranda with the top-up result; the key starts it fresh when the sheet closes to /.
    page =
      route === "account" ? (
        <AccountPage state={state} reload={reload} onSignedOut={signedOut} go={go} />
      ) : (
        <HomePage key={topupId ?? "home"} state={state} reload={reload} go={go} topupId={topupId ?? undefined} />
      );
  }
  return <LangContext.Provider value={langState}>{page}</LangContext.Provider>;
}

// OfficeApp is the back office: its own Operator session, and English unless the Operator picked ID.
function OfficeApp({ route, go }: { route: Route; go: Go }) {
  const langState = useLang(OFFICE_LANG_STORAGE_KEY, "en");
  const { session, setSession, reload } = useSession<OperatorMe>(api.operatorMe);
  const target = redirectFor(route, sessionFor(session, route === "office"));
  useRedirect(target, go);

  let page = null;
  if (target || (route === "officeSignIn" && session.kind === "unknown")) page = null;
  else if (route === "officeSignIn")
    page = (
      <OfficeSignInPage
        onSignedIn={(me) => {
          setSession({ kind: "in", me });
          go("/backoffice", true);
        }}
      />
    );
  else if (route === "office") {
    const state: OfficeState = session.kind === "in" ? { kind: "ready", me: session.me } : session.kind === "error" ? { kind: "error" } : { kind: "loading" };
    page = (
      <OfficeHomePage
        state={state}
        reload={reload}
        onSignedOut={() => {
          setSession({ kind: "out" });
          go("/backoffice/sign-in", true);
        }}
      />
    );
  }
  return <LangContext.Provider value={langState}>{page}</LangContext.Provider>;
}

function App() {
  const [path, setPath] = useState(() => location.pathname);

  useEffect(() => {
    const onPop = () => setPath(location.pathname);
    addEventListener("popstate", onPop);
    return () => removeEventListener("popstate", onPop);
  }, []);

  const go = useCallback((to: string, replace = false) => {
    if (replace) history.replaceState(null, "", to);
    else history.pushState(null, "", to);
    // The route is the path only; a query like ?penerima=3 is read by the screen itself.
    setPath(to.split("?")[0]);
  }, []);

  const route = routeOf(path);
  return isOffice(route) ? <OfficeApp route={route} go={go} /> : <SenderApp route={route} path={path} go={go} />;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
