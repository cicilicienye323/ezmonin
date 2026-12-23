import { StrictMode, useCallback, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { api, type Me } from "./api";
import { redirectFor, routeOf, type Session } from "./forms";
import { initialLang, LANG_STORAGE_KEY, messages, type Lang } from "./i18n";
import { HomePage, LoginPage, SignupPage, type HomeState } from "./pages";
import { LangContext, LangSwitch } from "./ui";
import "./index.css";

type Health = "checking" | "ok" | "databaseUnreachable" | "apiUnreachable";

// Storage can be blocked by browser settings; the page still works, the choice is just not kept.
function readStoredLang(): string | null {
  try {
    return localStorage.getItem(LANG_STORAGE_KEY);
  } catch {
    return null;
  }
}

function storeLang(lang: Lang) {
  try {
    localStorage.setItem(LANG_STORAGE_KEY, lang);
  } catch {
    // Not kept after reload, see readStoredLang.
  }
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

type SessionState = { kind: "unknown" } | { kind: "out" } | { kind: "error" } | { kind: "in"; me: Me };

function App() {
  const [lang, setLangState] = useState<Lang>(() => initialLang(readStoredLang()));
  const [path, setPath] = useState(() => location.pathname);
  const [session, setSession] = useState<SessionState>({ kind: "unknown" });

  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);

  useEffect(() => {
    const onPop = () => setPath(location.pathname);
    addEventListener("popstate", onPop);
    return () => removeEventListener("popstate", onPop);
  }, []);

  const go = useCallback((to: string, replace = false) => {
    if (replace) history.replaceState(null, "", to);
    else history.pushState(null, "", to);
    setPath(to);
  }, []);

  const loadMe = useCallback(async () => {
    setSession({ kind: "unknown" });
    const r = await api.me();
    if (r.ok) setSession({ kind: "in", me: r.data });
    else if (r.status === 401) setSession({ kind: "out" });
    else setSession({ kind: "error" });
  }, []);

  useEffect(() => {
    loadMe();
  }, [loadMe]);

  const route = routeOf(path);
  // A failed check counts as signed in on home (the error state), and as signed out on the forms.
  const sessionForRoute: Session =
    session.kind === "in" ? "in" : session.kind === "out" ? "out" : session.kind === "error" && route !== "home" ? "out" : "unknown";
  const target = redirectFor(route, sessionForRoute);

  useEffect(() => {
    if (target) go(target, true);
  }, [target, go]);

  function setLang(l: Lang) {
    setLangState(l);
    storeLang(l);
  }

  const signedIn = (me: Me) => {
    setSession({ kind: "in", me });
    go("/", true);
  };

  let page;
  if (route === "status") page = <StatusPage lang={lang} />;
  // While the session check runs, the forms stay hidden so a signed-in visitor never sees them flash.
  else if (target || (route !== "home" && session.kind === "unknown")) page = null;
  else if (route === "signup") page = <SignupPage go={go} onSignedIn={signedIn} />;
  else if (route === "login") page = <LoginPage go={go} onSignedIn={signedIn} />;
  else if (route === "home") {
    const state: HomeState = session.kind === "in" ? { kind: "ready", me: session.me } : session.kind === "error" ? { kind: "error" } : { kind: "loading" };
    page = (
      <HomePage
        state={state}
        reload={loadMe}
        onSignedOut={() => {
          setSession({ kind: "out" });
          go("/masuk", true);
        }}
      />
    );
  }

  return <LangContext.Provider value={{ lang, setLang }}>{page}</LangContext.Provider>;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
