import { useRef, useState, type FormEvent } from "react";
import { api } from "./api";
import { topupAmount } from "./money";
import { Alert, Field, PrimaryButton, Screen, TitleBar, useT } from "./ui";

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
      <TitleBar title={t("topupTitle")} onBack={() => go("/")} />
      <form noValidate onSubmit={submit} className="flex flex-col gap-6 px-6 pt-6 pb-10">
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
          error={invalid ? t("topupInvalid") : undefined}
          autoComplete="off"
        />
        <PrimaryButton busy={busy}>{busy ? t("topupBusy") : t("topupSubmit")}</PrimaryButton>
      </form>
    </Screen>
  );
}
