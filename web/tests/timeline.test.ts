import { test } from "node:test";
import assert from "node:assert/strict";
import type { Transfer } from "../src/api.ts";
import { fill, messages } from "../src/i18n.ts";
import { failureKey, receiptHead, receiptTime, shareText, statusKey } from "../src/timeline.ts";

// EZM-10 spec: RM500.00 to AMINAH at BRI, rate Rp3.500.
const base: Transfer = {
  id: 7, status: "held", amount: 50000, fee: 500, total: 50500, rate: 35000000, scale: 4, idr_amount: 1750000,
  rate_at: "2027-01-04T10:00:00Z", created_at: "2027-01-04T10:00:05Z",
  recipient: { id: 1, label: "Ibu", channel: "ID_BRI", account: "002301000123308", holder_name: "AMINAH" },
};

function head(tr: Transfer, lang: "id" | "en") {
  const h = receiptHead(tr);
  return [h.icon, fill(messages[lang][h.title], { bank: "BRI" }), h.note ? fill(messages[lang][h.note], { bank: "BRI" }) : null];
}

// EZM-33: the reason is a sentence of its own under the amount.
test("failure codes become reasons in both languages", () => {
  const want = {
    INVALID_DESTINATION: ["Rekening tujuan tidak valid.", "The destination account is not valid."],
    REVERSED: ["Dikembalikan oleh bank.", "Returned by the bank."],
    API_VALIDATION_ERROR: ["Data kiriman ditolak bank.", "The bank refused the transfer details."],
    REJECTED_BY_CHANNEL: ["Ditolak bank.", "Refused by the bank."],
  };
  for (const [code, [id, en]] of Object.entries(want)) {
    assert.equal(messages.id[failureKey(code)], id, code);
    assert.equal(messages.en[failureKey(code)], en, code);
  }
  assert.equal(failureKey(undefined), "failOther");
});

test("a transfer on its way turns, without a note", () => {
  assert.deepEqual(head(base, "id"), ["busy", "Kiriman diproses", null]);
  assert.deepEqual(head({ ...base, status: "sending" }, "id"), ["busy", "Kiriman diproses", null]);
  assert.deepEqual(head({ ...base, status: "sent" }, "id"), ["busy", "Sedang dikirim ke BRI", null]);
  assert.deepEqual(head({ ...base, status: "sent" }, "en"), ["busy", "Being sent to BRI", null]);
});

test("a paid transfer shows the check", () => {
  assert.deepEqual(head({ ...base, status: "paid" }, "id"), ["ok", "Uang sudah diterima", null]);
});

// Papah 2026-12-24: a failed or reversed receipt names the reason only, never the refund.
test("a failed transfer names the reason, not the refund", () => {
  const failed: Transfer = { ...base, status: "failed", failure_code: "INVALID_DESTINATION" };
  assert.deepEqual(head(failed, "id"), ["bad", "Kiriman gagal", "Rekening tujuan tidak valid."]);
  assert.deepEqual(head(failed, "en"), ["bad", "Transfer failed", "The destination account is not valid."]);
});

// EZM-20 AC-4, shown as a receipt since EZM-33.
test("a reversed transfer says the bank reversed it", () => {
  const reversed: Transfer = { ...base, status: "reversed", failure_code: "REVERSED", reversed_at: "2027-01-05T08:00:00Z" };
  assert.deepEqual(head(reversed, "id"), ["bad", "Dibatalkan bank penerima", "BRI membatalkan kiriman ini."]);
  assert.deepEqual(head(reversed, "en"), ["bad", "Reversed by the receiving bank", "BRI reversed this transfer."]);
});

test("short status for the list", () => {
  assert.deepEqual((["held", "sending", "sent", "paid", "failed"] as const).map((s) => messages.id[statusKey(s)]),
    ["Menunggu", "Menunggu", "Diproses bank", "Diterima", "Gagal, dikembalikan"]);
  assert.equal(messages.id[statusKey("reversed")], "Dibatalkan bank, dikembalikan");
  assert.equal(messages.en[statusKey("reversed")], "Reversed, refunded");
});

test("the receipt time reads like a date on a bank slip", () => {
  assert.equal(receiptTime("2026-12-24T01:35:00Z", "id", "Asia/Kuala_Lumpur"), "24 Des 2026, 09.35");
  assert.equal(receiptTime("2026-12-24T01:35:00Z", "en", "Asia/Kuala_Lumpur"), "24 Dec 2026, 09:35");
});

test("the shared proof holds the amount, the recipient, and the number", () => {
  const paid: Transfer = { ...base, status: "paid" };
  assert.equal(
    shareText(paid, "BRI", "4 Jan 2027, 18.00", { title: "Uang sudah diterima", to: "Penerima", number: "No. kiriman" }),
    "Uang sudah diterima: Rp1.750.000\nPenerima: AMINAH, BRI •••• 3308\nRM1 = Rp3.500, RM505.00\nNo. kiriman #7, 4 Jan 2027, 18.00",
  );
});
