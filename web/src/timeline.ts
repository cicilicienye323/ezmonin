// The five steps of a transfer, worked out from what the API recorded. No React here, so it is tested on its own.
import type { Transfer, TransferStatus } from "./api";
import type { MessageKey } from "./i18n";
import { formatMYR, formatRate } from "./money.ts"; // with .ts so the node test runner can load it

export type TimelineStep = {
  key: MessageKey;
  values: Record<string, string>;
  // reason is a word to translate and put in {reason}.
  reason?: MessageKey;
  // at is the server time of the step; a step that has not happened yet has none.
  at?: string;
  state: "done" | "waiting" | "failed";
};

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

// transferSteps lists the steps in order. bank is the channel's name, like "BRI".
// A failed transfer ends with the reason and the refund instead of "sent" and "received".
// A reversed one was received first, so it keeps those steps and adds the reversal and the refund.
export function transferSteps(tr: Transfer, bank: string): TimelineStep[] {
  const steps: TimelineStep[] = [
    { key: "transferMadeTitle", values: {}, at: tr.created_at, state: "done" },
    { key: "stepTaken", values: { amount: formatMYR(tr.total) }, at: tr.created_at, state: "done" },
    { key: "stepRate", values: { rate: formatRate(tr.rate) }, at: tr.rate_at, state: "done" },
  ];
  if (tr.status === "failed") {
    steps.push(
      { key: "stepFailed", values: {}, reason: failureKey(tr.failure_code), at: tr.settled_at, state: "failed" },
      { key: "stepRefunded", values: { amount: formatMYR(tr.total) }, at: tr.settled_at, state: "done" },
    );
    return steps;
  }
  const received = tr.status === "paid" || tr.status === "reversed";
  const sent = tr.status === "sent" || received;
  steps.push(
    { key: "transferSentTitle", values: { bank }, at: tr.sent_at, state: sent ? "done" : "waiting" },
    { key: "transferPaidTitle", values: { name: tr.recipient.holder_name }, at: tr.settled_at, state: received ? "done" : "waiting" },
  );
  if (tr.status === "reversed") {
    steps.push(
      { key: "stepReversed", values: {}, at: tr.reversed_at, state: "failed" },
      { key: "stepRefunded", values: { amount: formatMYR(tr.total) }, at: tr.reversed_at, state: "done" },
    );
  }
  return steps;
}
