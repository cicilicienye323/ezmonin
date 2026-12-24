import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Channel, type Recipient } from "./api";
import { initials, maskAccount } from "./forms";
import type { MessageKey } from "./i18n";
import { Alert, BottomNav, Field, ListRow, PrimaryButton, Screen, TitleBar, useT } from "./ui";

type Go = (to: string, replace?: boolean) => void;
type Problem = { title: string; body: string } | null;

// Brand names stay as they are in both languages.
export const channelName: Record<Channel, string> = { ID_BRI: "BRI", ID_DANA: "DANA", ID_GOPAY: "GoPay" };
const channels: Channel[] = ["ID_BRI", "ID_DANA", "ID_GOPAY"];
export const maxRecipients = 20;

// recipientDetail is the line under a recipient's nickname: the bank's name for them and where the money goes.
export function recipientDetail(p: Recipient): string {
  return `${p.holder_name} · ${channelName[p.channel]} ${maskAccount(p.account)}`;
}

// RecipientRow is one saved recipient; with onClick it is picked, like on the Kirim screen.
export function RecipientRow({ p, onClick }: { p: Recipient; onClick?: () => void }) {
  return <ListRow badge={initials(p.label)} title={p.label} detail={recipientDetail(p)} onClick={onClick} />;
}

// AddRecipientRow opens the form to save a new recipient; it sits on top of every recipient list.
export function AddRecipientRow({ go }: { go: Go }) {
  const t = useT();
  return <ListRow add badge="+" title={t("addRecipient")} onClick={() => go("/penerima/baru")} />;
}

export function NoRecipients() {
  const t = useT();
  return <p className="rounded-card bg-panel px-4 py-5 text-[17px] font-bold">{t("recipientsEmpty")}</p>;
}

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
    <Screen nav={<BottomNav active="recipients" go={go} />}>
      <div className="flex flex-col gap-4 px-6 pt-7 pb-10">
        <h1 className="text-[26px] font-bold">{t("recipientsTitle")}</h1>
        {state.kind === "loading" && (
          <div aria-busy="true" className="flex flex-col gap-3">
            <span className="sr-only">{t("loading")}</span>
            <span aria-hidden="true" className="h-14 rounded-card bg-ink/8" />
            <span aria-hidden="true" className="h-14 rounded-card bg-ink/8" />
          </div>
        )}
        {state.kind === "error" && (
          <>
            <Alert title={t("recipientsErrorTitle")} body={t("homeErrorBody")} />
            <PrimaryButton type="button" onClick={load}>{t("recipientsReload")}</PrimaryButton>
          </>
        )}
        {state.kind === "ready" && (
          <div className="flex flex-col">
            {state.list.length < maxRecipients && <AddRecipientRow go={go} />}
            {state.list.length === 0 ? (
              <div className="mt-3">
                <NoRecipients />
              </div>
            ) : (
              <section aria-labelledby="saved-title" className="mt-3 flex flex-col">
                <h2 id="saved-title" className="text-sm text-muted">{t("savedTitle")}</h2>
                <ul className="flex flex-col">
                  {state.list.map((p) => (
                    <li key={p.id}>
                      <RecipientRow p={p} />
                    </li>
                  ))}
                </ul>
              </section>
            )}
          </div>
        )}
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

// The words that change with where the money goes: the screen title, the number, and the name.
const channelWords: Record<Channel, { title: MessageKey; kind: MessageKey; account: MessageKey; holder: MessageKey; holderPlaceholder: MessageKey; placeholder: string }> = {
  ID_BRI: { title: "titleBRI", kind: "kindBank", account: "accountBRI", holder: "holderLabel", holderPlaceholder: "holderPlaceholder", placeholder: "1234 5678 9012 345" },
  ID_DANA: { title: "titleDANA", kind: "kindWallet", account: "accountDANA", holder: "holderDANA", holderPlaceholder: "holderDANAPlaceholder", placeholder: "0812 3456 7890" },
  ID_GOPAY: { title: "titleGOPAY", kind: "kindWallet", account: "accountGOPAY", holder: "holderGOPAY", holderPlaceholder: "holderGOPAYPlaceholder", placeholder: "0812 3456 7890" },
};

// Adding a recipient is two screens: where the money goes, then the number, the name, and a nickname.
export function NewRecipientPage({ go, onSignedOut }: { go: Go; onSignedOut: () => void }) {
  const t = useT();
  const [channel, setChannel] = useState<Channel | null>(null);
  const [label, setLabel] = useState("");
  const [account, setAccount] = useState("");
  const [name, setName] = useState("");
  const [fields, setFields] = useState<Fields>({});
  const [problem, setProblem] = useState<Problem>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || !channel) return;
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

  if (!channel) {
    return (
      <Screen>
        <TitleBar title={t("addRecipient")} onBack={() => go("/penerima")} />
        <div className="flex flex-col px-6 pt-6 pb-10">
          <h2 className="text-xl font-bold">{t("chooseChannel")}</h2>
          <ul className="mt-2 flex flex-col">
            {channels.map((c) => (
              <li key={c}>
                <ListRow
                  badge={channelName[c][0]}
                  title={channelName[c]}
                  detail={t(channelWords[c].kind)}
                  onClick={() => {
                    setChannel(c);
                    setFields({});
                    setProblem(null);
                  }}
                />
              </li>
            ))}
          </ul>
        </div>
      </Screen>
    );
  }

  const words = channelWords[channel];
  const accountError = fields.account ? t(channel === "ID_BRI" ? "invalidAccountBRI" : "invalidAccountWallet") : undefined;

  return (
    <Screen>
      <TitleBar title={t(words.title)} onBack={() => setChannel(null)} />
      <form noValidate onSubmit={submit} className="flex flex-col gap-6 px-6 pt-6 pb-10">
        {problem && <Alert {...problem} />}
        {fields.channel && <Alert title={t("invalid_channel")} body={t("recipientNotSaved")} />}
        <Field label={t(words.account)} value={account} onChange={setAccount} type="tel" placeholder={words.placeholder} error={accountError} autoComplete="off" />
        <Field label={t(words.holder)} value={name} onChange={setName} placeholder={t(words.holderPlaceholder)} error={fields.name ? t("invalid_name") : undefined} autoComplete="off" />
        <Field label={t("labelLabel")} value={label} onChange={setLabel} placeholder={t("labelPlaceholder")} error={fields.label ? t("invalid_label") : undefined} autoComplete="off" />
        <PrimaryButton busy={busy}>{busy ? t("saveRecipientBusy") : t("saveRecipient")}</PrimaryButton>
      </form>
    </Screen>
  );
}
