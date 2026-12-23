import { test } from "node:test";
import assert from "node:assert/strict";
import { messages } from "../src/i18n.ts";
import { accountWords, kindWords, ledgerKinds, niceTicks, sumByCurrency } from "../src/office.ts";

// EZM-11 spec, AC-1: the eight system accounts after line 1 to 5 of the money model.
const accounts = [
  { code: "cash_stripe_myr", currency: "MYR", balance: -100000 },
  { code: "send_hold_myr", currency: "MYR", balance: 0 },
  { code: "fx_position_myr", currency: "MYR", balance: 0 },
  { code: "fee_income_myr", currency: "MYR", balance: 500 },
  { code: "partner_myr", currency: "MYR", balance: 50000 },
  { code: "fx_position_idr", currency: "IDR", balance: 20000 },
  { code: "partner_idr", currency: "IDR", balance: -1770000 },
  { code: "cash_xendit_idr", currency: "IDR", balance: 1750000 },
];

test("every system account and ledger kind has words in both languages", () => {
  assert.deepEqual(Object.keys(accountWords), accounts.map((a) => a.code));
  for (const lang of ["id", "en"] as const) {
    for (const w of Object.values(accountWords)) {
      assert.ok(messages[lang][w.name] && messages[lang][w.meaning], `${lang} ${w.name}`);
    }
    for (const k of ledgerKinds) assert.ok(messages[lang][kindWords[k]], `${lang} ${k}`);
  }
});

test("accounts and wallets sum to zero per currency", () => {
  assert.deepEqual(sumByCurrency(accounts, 49500), { MYR: 0, IDR: 0 });
  assert.deepEqual(sumByCurrency(accounts, 49400), { MYR: -100, IDR: 0 });
});

test("axis ticks are round and cover the data", () => {
  assert.deepEqual(niceTicks(35300000, 35500000), [35300000, 35350000, 35400000, 35450000, 35500000]);
  assert.deepEqual(niceTicks(0, 50000), [0, 20000, 40000, 60000]);
  assert.deepEqual(niceTicks(0, 0), [0, 1]);
  const one = niceTicks(35400000, 35400000);
  assert.ok(one[0] < 35400000 && one[one.length - 1] > 35400000);
});
