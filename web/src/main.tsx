import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { initialLang, LANG_STORAGE_KEY, LANGS, messages, type Lang } from "./i18n";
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

function App() {
  const [lang, setLang] = useState<Lang>(() => initialLang(readStoredLang()));
  const [health, setHealth] = useState<Health>("checking");
  const t = messages[lang];

  useEffect(() => {
    document.documentElement.lang = lang;
  }, [lang]);

  useEffect(() => {
    fetch("/api/health")
      .then((r) => r.json())
      // The API answers "ok" or "database unreachable".
      .then((body: { status: string }) => setHealth(body.status === "ok" ? "ok" : "databaseUnreachable"))
      .catch(() => setHealth("apiUnreachable"));
  }, []);

  function chooseLang(next: Lang) {
    setLang(next);
    storeLang(next);
  }

  return (
    <main className="relative min-h-screen bg-surface text-ink grid place-items-center">
      <div role="group" aria-label={t.chooseLanguage} className="absolute top-4 right-6 inline-flex rounded-full bg-ink/8 p-0.5">
        {LANGS.map((l) => (
          <button
            key={l}
            type="button"
            aria-pressed={lang === l}
            onClick={() => chooseLang(l)}
            className="h-10 w-11 cursor-pointer rounded-full text-sm font-semibold text-on-brand aria-pressed:bg-on-brand aria-pressed:font-bold aria-pressed:text-brand focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ink"
          >
            {l.toUpperCase()}
          </button>
        ))}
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

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
