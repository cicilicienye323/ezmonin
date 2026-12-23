import { test } from "node:test";
import assert from "node:assert/strict";
import type { Transfer } from "../src/api.ts";
import { fill, messages } from "../src/i18n.ts";
import { failureKey, statusKey, transferSteps } from "../src/timeline.ts";

// EZM-10 spec: RM500.00 to AMINAH at BRI, rate Rp3.500.
const base: Transfer = {
  id: 1, status: "held", amount: 50000, fee: 500, total: 50500, rate: 35000000, scale: 4, idr_amount: 1750000,
  rate_at: "2027-01-04T10:00:00Z", created_at: "2027-01-04T10:00:05Z",
  recipient: { id: 1, label: "Ibu", channel: "ID_BRI", account: "002301000123308", holder_name: "AMINAH" },
};

function words(tr: Transfer, lang: "id" | "en") {
  return transferSteps(tr, "BRI").map((s) =>
    fill(messages[lang][s.key], { ...s.values, ...(s.reason ? { reason: messages[lang][s.reason] } : {}) }));
}

// AC-6
test("failure codes become reasons in both languages", () => {
  const want = {
    INVALID_DESTINATION: ["rekening tujuan tidak valid", "the destination account is not valid"],
    REVERSED: ["dikembalikan oleh bank", "returned by the bank"],
    API_VALIDATION_ERROR: ["data kiriman ditolak bank", "the bank refused the transfer details"],
    REJECTED_BY_CHANNEL: ["ditolak bank", "refused by the bank"],
  };
  for (const [code, [id, en]] of Object.entries(want)) {
    assert.equal(messages.id[failureKey(code)], id, code);
    assert.equal(messages.en[failureKey(code)], en, code);
  }
  assert.equal(failureKey(undefined), "failOther");
});

test("a held transfer has three steps done and two waiting", () => {
  const steps = transferSteps(base, "BRI");
  assert.deepEqual(steps.map((s) => s.state), ["done", "done", "done", "waiting", "waiting"]);
  assert.deepEqual(words(base, "id"), [
    "Kiriman dibuat", "RM505.00 dipotong dari dompet", "Kurs Rp3.500 dikunci", "Dikirim ke BRI", "Diterima AMINAH",
  ]);
  assert.equal(steps[3].at, undefined);
});

test("a paid transfer has every step done with its time", () => {
  const paid: Transfer = { ...base, status: "paid", sent_at: "2027-01-04T10:00:10Z", settled_at: "2027-01-04T10:00:15Z" };
  const steps = transferSteps(paid, "BRI");
  assert.deepEqual(steps.map((s) => s.state), ["done", "done", "done", "done", "done"]);
  assert.deepEqual(steps.map((s) => s.at), [paid.created_at, paid.created_at, paid.rate_at, paid.sent_at, paid.settled_at]);
});

test("a failed transfer ends with the reason and the refund", () => {
  const failed: Transfer = { ...base, status: "failed", failure_code: "INVALID_DESTINATION", settled_at: "2027-01-04T10:00:15Z" };
  assert.deepEqual(transferSteps(failed, "BRI").map((s) => s.state), ["done", "done", "done", "failed", "done"]);
  assert.deepEqual(words(failed, "id").slice(3), ["Kiriman gagal: rekening tujuan tidak valid", "RM505.00 dikembalikan ke dompet"]);
  assert.deepEqual(words(failed, "en").slice(3), ["Transfer failed: the destination account is not valid", "RM505.00 back in the wallet"]);
});

test("short status for the list", () => {
  assert.deepEqual((["held", "sending", "sent", "paid", "failed"] as const).map((s) => messages.id[statusKey(s)]),
    ["Menunggu", "Menunggu", "Diproses bank", "Diterima", "Gagal, dikembalikan"]);
});

// EZM-20 AC-4
test("a reversed transfer keeps its received steps, then the reversal and the refund", () => {
  const reversed: Transfer = {
    ...base, status: "reversed", failure_code: "REVERSED", sent_at: "2027-01-04T10:00:10Z",
    settled_at: "2027-01-04T10:00:15Z", reversed_at: "2027-01-05T08:00:00Z",
  };
  const steps = transferSteps(reversed, "BRI");
  assert.deepEqual(steps.map((s) => s.state), ["done", "done", "done", "done", "done", "failed", "done"]);
  assert.deepEqual(steps.slice(3).map((s) => s.at), [reversed.sent_at, reversed.settled_at, reversed.reversed_at, reversed.reversed_at]);
  assert.deepEqual(words(reversed, "id").slice(3),
    ["Dikirim ke BRI", "Diterima AMINAH", "Dibatalkan bank penerima", "RM505.00 dikembalikan ke dompet"]);
  assert.deepEqual(words(reversed, "en").slice(5), ["Reversed by the receiving bank", "RM505.00 back in the wallet"]);
  assert.equal(messages.id[statusKey("reversed")], "Dibatalkan bank, dikembalikan");
  assert.equal(messages.en[statusKey("reversed")], "Reversed, refunded");
});
