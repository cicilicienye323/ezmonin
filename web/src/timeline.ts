// What the receipt of one transfer says, worked out from what the API recorded. No React here, so it is tested on its own.
import type { Transfer, TransferStatus } from "./api";
import type { MessageKey } from "./i18n";
import { formatIDR, formatMYR, formatRate } from "./money.ts"; // with .ts so the node test runner can load it

// failureKey turns a failure code from Xendit into a reason the Pengirim can read.
export function failureKey(code: string | undefined): MessageKey {
  if (code === "INVALID_DESTINATION") return "failInvalidDestination";
  if (code === "REVERSED") return "failReversed";
  if (code === "API_VALIDATION_ERROR") return "failRejected";
  return "failOther";
}

// statusKey is the short status in a list of transfers.
export function statusKey(status: TransferStatus): MessageKey {
  if (status === "sent") return "statusSent";
  if (status === "paid") return "statusPaid";
  if (status === "failed") return "statusFailed";
  if (status === "reversed") return "statusReversed";
  return "statusHeld";
}

export type ReceiptHead = {
  // busy turns, ok is the green check, bad is the red mark.
  icon: "busy" | "ok" | "bad";
  title: MessageKey;
  // note is the reason under the amount, only when the transfer failed or was reversed.
  note?: MessageKey;
};

// receiptHead is the top of the receipt. The note names the reason only; the refund is not mentioned.
export function receiptHead(tr: Transfer): ReceiptHead {
  if (tr.status === "paid") return { icon: "ok", title: "receiptPaid" };
  if (tr.status === "failed") return { icon: "bad", title: "transferFailedTitle", note: failureKey(tr.failure_code) };
  if (tr.status === "reversed") return { icon: "bad", title: "stepReversed", note: "reversedNote" };
  if (tr.status === "sent") return { icon: "busy", title: "receiptSent" };
  return { icon: "busy", title: "receiptHeld" };
}

// receiptTime writes when the transfer was made: 24 Des 2026, 09.35 in Indonesian, 24 Dec 2026, 09:35 in English.
// timeZone is for tests; the screen uses the phone's own.
export function receiptTime(iso: string, lang: string, timeZone?: string): string {
  return new Intl.DateTimeFormat(lang === "id" ? "id-ID" : "en-GB", {
    day: "numeric",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
    timeZone,
  }).format(new Date(iso));
}

// shareText is what "Bagikan bukti" hands to the phone's share sheet. words holds the translated labels.
export function shareText(tr: Transfer, bank: string, time: string, words: { title: string; to: string; number: string }): string {
  const account = `${bank} •••• ${tr.recipient.account.slice(-4)}`;
  return [
    `${words.title}: ${formatIDR(tr.idr_amount)}`,
    `${words.to}: ${tr.recipient.holder_name}, ${account}`,
    `RM1 = ${formatRate(tr.rate)}, ${formatMYR(tr.total)}`,
    `${words.number} #${tr.id}, ${time}`,
  ].join("\n");
}
