import { StrictMode, useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import "./index.css";

function App() {
  const [health, setHealth] = useState("checking");

  useEffect(() => {
    fetch("/api/health")
      .then((r) => r.json())
      .then((body: { status: string }) => setHealth(body.status))
      .catch(() => setHealth("api unreachable"));
  }, []);

  return (
    <main className="min-h-screen bg-surface text-ink grid place-items-center">
      <div className="text-center">
        <h1 className="text-logo font-extrabold">EZMonin</h1>
        <p className="text-muted">
          API: <span className={health === "ok" ? "text-ok" : "text-bad"}>{health}</span>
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
