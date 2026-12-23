import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Channel, type Recipient } from "./api";
import { maskAccount } from "./forms";
import type { MessageKey } from "./i18n";
import { Alert, Choice, Field, PrimaryButton, Screen, TextButton, Topbar, useT } from "./ui";

type Go = (to: string, replace?: boolean) => void;
type Problem = { title: string; body: string } | null;

// Brand names stay as they are in both languages.
export const channelName: Record<Channel, string> = { ID_BRI: "BRI", ID_DANA: "DANA", ID_GOPAY: "GoPay" };
const channels: Channel[] = ["ID_BRI", "ID_DANA", "ID_GOPAY"];
const maxRecipients = 20;

type ListState = { kind: "loading" } | { kind: "error" } | { kind: "ready"; list: Recipient[] };

export function RecipientsPage({ go, onSignedOut }: { go: Go; onSignedOut: () => void }) {
  const t = useT();
  const [state, setState] = useState<ListState>({ kind: "loading" });

  const load = useCallback(async () => {
    setState({ kind: "loading" });
    const r = await api.recipients();
    if (!r.ok && r.status === 401) return onSignedOut();
    setState(r.ok ? { kind: "ready", list: r.data.recipients } : { kind: "error" });
  }, [onSignedOut]);

  useEffect(() => {
    load();
  }, [load]);

  return (
    <Screen>
      <Topbar />
      <div className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("recipientsTitle")}</h1>
        {state.kind === "loading" && (
          <div aria-busy="true" className="flex flex-col gap-3">
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-24 rounded-card bg-ink/8" />
            <span aria-hidden="true" className="h-24 rounded-card bg-ink/8" />
          </div>
        )}
        {state.kind === "error" && (
          <>
            <Alert title={t("recipientsErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={load}>{t("recipientsReload")}</PrimaryButton>
          </>
        )}
        {state.kind === "ready" && state.list.length === 0 && (
          <div className="flex flex-col gap-1 rounded-card bg-panel px-4 py-5">
            <strong className="text-[17px] font-bold">{t("recipientsEmpty")}</strong>
            <span className="text-[15px] text-muted">{t("recipientsEmptyBody")}</span>
          </div>
        )}
        {state.kind === "ready" && state.list.length > 0 && (
          <ul className="flex flex-col gap-3">
            {state.list.map((p) => (
              <li key={p.id} className="flex flex-col gap-1 rounded-card border-2 border-line px-4 py-3.5">
                <strong className="text-[17px] font-bold break-words">{p.label}</strong>
                <span className="text-[15px] tabular-nums">
                  {channelName[p.channel]} {maskAccount(p.account)}
                </span>
                <span className="text-[15px] break-words">
                  {t("nameAtBank")} <b>{p.holder_name}</b> <span className="font-bold text-ok">{t("nameMatches")}</span>
                </span>
              </li>
            ))}
          </ul>
        )}
        {state.kind === "ready" && state.list.length < maxRecipients && (
          <PrimaryButton type="button" onClick={() => go("/penerima/baru")}>{t("addRecipient")}</PrimaryButton>
        )}
        <TextButton onClick={() => go("/")}>{t("backHome")}</TextButton>
      </div>
    </Screen>
  );
}

type Fields = Partial<Record<"label" | "channel" | "account" | "name", string>>;

const problems: Record<string, [MessageKey, MessageKey]> = {
  name_mismatch: ["mismatchTitle", "mismatchBody"],
  account_not_found: ["accountNotFoundTitle", "accountNotFoundBody"],
  check_unavailable: ["checkUnavailableTitle", "checkUnavailableBody"],
  too_many_recipients: ["tooManyTitle", "tooManyBody"],
  too_many_checks: ["tooManyChecksTitle", "tooManyChecksBody"],
};

export function NewRecipientPage({ go, onSignedOut }: { go: Go; onSignedOut: () => void }) {
  const t = useT();
  const [label, setLabel] = useState("");
  const [channel, setChannel] = useState<Channel>("ID_BRI");
  const [account, setAccount] = useState("");
  const [name, setName] = useState("");
  const [fields, setFields] = useState<Fields>({});
  const [problem, setProblem] = useState<Problem>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setProblem(null);
    setFields({});
    const r = await api.saveRecipient(label, channel, account, name);
    setBusy(false);
    // Back to the list, which shows the saved recipient on top; the filled form is not kept in history.
    if (r.ok) return go("/penerima", true);
    if (r.status === 401) return onSignedOut();
    if (r.error === "invalid_input") return setFields((r.body.fields ?? {}) as Fields);
    const known = problems[r.error];
    setProblem(known ? { title: t(known[0]), body: t(known[1]) } : { title: t("offlineTitle"), body: t("recipientOfflineBody") });
  }

  const wallet = channel !== "ID_BRI";
  const accountLabel = channel === "ID_BRI" ? t("accountBRI") : channel === "ID_DANA" ? t("accountDANA") : t("accountGOPAY");
  const accountError = fields.account ? t(wallet ? "invalidAccountWallet" : "invalidAccountBRI") : undefined;

  return (
    <Screen>
      <Topbar />
      <form noValidate onSubmit={submit} className="flex flex-col gap-6 px-6 pt-8 pb-10">
        <h1 className="text-[26px] font-bold">{t("addRecipient")}</h1>
        {problem && <Alert {...problem} />}
        <Field label={t("labelLabel")} value={label} onChange={setLabel} placeholder={t("labelPlaceholder")} help={t("labelHelp")} error={fields.label ? t("invalid_label") : undefined} autoComplete="off" />
        <Choice label={t("channelLabel")} options={channels.map((c) => ({ value: c, label: channelName[c] }))} value={channel} onChange={setChannel} />
        {fields.channel && <span className="text-sm font-medium text-bad">{t("invalid_channel")}</span>}
        <Field
          label={accountLabel}
          value={account}
          onChange={setAccount}
          type="tel"
          placeholder={wallet ? "0812 xxxx xxxx" : "1234 5678 9012 345"}
          help={wallet ? t("accountWalletHelp") : t("accountBRIHelp")}
          error={accountError}
          autoComplete="off"
        />
        <Field label={t("holderLabel")} value={name} onChange={setName} placeholder={t("holderPlaceholder")} help={t("holderHelp")} error={fields.name ? t("invalid_name") : undefined} autoComplete="off" />
        <PrimaryButton busy={busy}>{busy ? t("saveRecipientBusy") : t("saveRecipient")}</PrimaryButton>
        <TextButton onClick={() => go("/penerima")}>{t("cancel")}</TextButton>
      </form>
    </Screen>
  );
}
