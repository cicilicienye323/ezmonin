import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, type Topup } from "./api";
import { formatMYR, topupAmount } from "./money";
import { Alert, Field, PrimaryButton, Screen, TextButton, Topbar, useT } from "./ui";

type Go = (to: string, replace?: boolean) => void;
type Problem = { title: string; body: string } | null;

// newKey names one top-up the Pengirim means to make. A retry of the same amount keeps it,
// so a double press or a retry after a timeout never makes a second top-up.
function newKey(): string {
  return crypto.randomUUID();
}

export function TopupPage({ go, onSignedOut }: { go: Go; onSignedOut: () => void }) {
  const t = useT();
  // Stripe sends a cancelled payment back to /topup?batal=1.
  const [cancelled] = useState(() => new URLSearchParams(location.search).get("batal") === "1");
  const [text, setText] = useState("");
  const [invalid, setInvalid] = useState(false);
  const [problem, setProblem] = useState<Problem>(cancelled ? { title: t("topupCancelledTitle"), body: t("topupUnchanged") } : null);
  const [busy, setBusy] = useState(false);
  const intent = useRef<{ amount: number; key: string } | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    const amount = topupAmount(text);
    setInvalid(amount === null);
    if (amount === null) return;
    setProblem(null);
    if (intent.current?.amount !== amount) intent.current = { amount, key: newKey() };
    setBusy(true);
    const r = await api.startTopup(amount, intent.current.key);
    if (r.ok && r.data.checkout_url) {
      // The button stays busy while the browser leaves for Stripe.
      location.assign(r.data.checkout_url);
      return;
    }
    setBusy(false);
    if (!r.ok && r.status === 401) return onSignedOut();
    if (!r.ok && r.error === "invalid_amount") return setInvalid(true);
    if (!r.ok && r.error === "topup_unavailable") return setProblem({ title: t("topupUnavailableTitle"), body: t("topupUnavailableBody") });
    if (!r.ok && r.error === "offline") return setProblem({ title: t("offlineTitle"), body: t("topupGatewayBody") });
    setProblem({ title: t("topupGatewayTitle"), body: t("topupGatewayBody") });
  }

  return (
    <Screen>
      <Topbar />
      <form noValidate onSubmit={submit} className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("topupTitle")}</h1>
        {problem && <Alert {...problem} />}
        <Field
          label={t("topupAmountLabel")}
          value={text}
          onChange={(v) => {
            setText(v);
            setInvalid(false);
          }}
          prefix="RM"
          inputMode="decimal"
          placeholder="50.00"
          help={t("topupHelp")}
          error={invalid ? t("topupInvalid") : undefined}
          autoComplete="off"
        />
        <PrimaryButton busy={busy}>{busy ? t("topupBusy") : t("topupSubmit")}</PrimaryButton>
        <TextButton onClick={() => go("/")}>{t("backHome")}</TextButton>
      </form>
    </Screen>
  );
}

// The result screen only reads the status. Coming back from Stripe proves nothing; the webhook credits.
const pollEvery = 2000;
const pollFor = 60000;

export function TopupResultPage({ id, go, onSignedOut }: { id: string; go: Go; onSignedOut: () => void }) {
  const t = useT();
  const [topup, setTopup] = useState<Topup | null>(null);
  // slow: still pending after 60 seconds, the screen stops asking.
  const [slow, setSlow] = useState(false);

  useEffect(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const deadline = Date.now() + pollFor;
    async function check() {
      const r = await api.topup(id);
      if (stopped) return;
      if (!r.ok && r.status === 401) return onSignedOut();
      if (!r.ok && r.status === 404) return go("/", true);
      if (r.ok) setTopup(r.data);
      if (r.ok && r.data.status !== "pending") return;
      // A failed read counts as still waiting; the next read may work.
      if (Date.now() + pollEvery > deadline) return setSlow(true);
      timer = setTimeout(check, pollEvery);
    }
    check();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [id, go, onSignedOut]);

  const status = topup?.status ?? "pending";
  const ended = status === "failed" || status === "expired";
  let [title, body] = slow ? [t("topupSlowTitle"), t("topupSlowBody")] : [t("topupWaitingTitle"), t("topupWaitingBody")];
  if (status === "paid") [title, body] = [t("topupPaidTitle"), t("topupPaidBody")];
  if (ended) [title, body] = [t("topupFailedTitle"), t("topupUnchanged")];

  return (
    <Screen>
      <Topbar />
      <div className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <div role="status" aria-busy={(status === "pending" && !slow) || undefined} className="flex flex-col gap-2">
          <h1 className="text-[26px] leading-tight font-bold">{title}</h1>
          {topup ? (
            <span className="text-[34px] leading-tight font-extrabold tracking-[-1px] tabular-nums">{formatMYR(topup.amount)}</span>
          ) : (
            <span aria-hidden="true" className="h-11 w-40 rounded-2xl bg-ink/8" />
          )}
          <p className="text-[15px] leading-6 text-muted">{body}</p>
        </div>
        {ended ? (
          <>
            <PrimaryButton type="button" onClick={() => go("/topup")}>{t("topupAgain")}</PrimaryButton>
            <TextButton onClick={() => go("/")}>{t("backHome")}</TextButton>
          </>
        ) : (
          <PrimaryButton type="button" onClick={() => go("/")}>{t("backHome")}</PrimaryButton>
        )}
      </div>
    </Screen>
  );
}
