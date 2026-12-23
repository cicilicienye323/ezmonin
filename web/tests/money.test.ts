import { test } from "node:test";
import assert from "node:assert/strict";
import { formatIDR, formatMYR, formatRate, parseMYR, sendAmount, topupAmount } from "../src/money.ts";

// Expected text worked out by hand in the EZM-5 spec, Tampilan table.
test("sen become RM with two decimals and comma thousands", () => {
  assert.equal(formatMYR(0), "RM0.00");
  assert.equal(formatMYR(5), "RM0.05");
  assert.equal(formatMYR(100000), "RM1,000.00");
  assert.equal(formatMYR(123456789), "RM1,234,567.89");
});

test("a negative amount keeps its sign in front", () => {
  assert.equal(formatMYR(-50500), "-RM505.00");
});

test("amounts past what a float holds exactly are still exact", () => {
  assert.equal(formatMYR(900719925474099), "RM9,007,199,254,740.99");
});

// EZM-6 spec, Contoh table: the typed text and the sen worked out by hand.
test("typed ringgit become exact sen", () => {
  assert.equal(parseMYR("50"), 5000);
  assert.equal(parseMYR("50.5"), 5050);
  assert.equal(parseMYR("1,000.00"), 100000);
  assert.equal(parseMYR(" 10 "), 1000);
  assert.equal(parseMYR("5000"), 500000);
  assert.equal(parseMYR("0.07"), 7);
  assert.equal(parseMYR("4,999.99"), 499999);
});

test("text that is not an amount gives no sen", () => {
  for (const text of ["50.555", "abc", "-50", "", "1,00", "50.", ".5", "1e3", "RM50", "5 000"]) {
    assert.equal(parseMYR(text), null, text);
  }
});

test("a top-up is RM10 to RM5,000", () => {
  assert.equal(topupAmount("10"), 1000);
  assert.equal(topupAmount("5000"), 500000);
  assert.equal(topupAmount("9.99"), null);
  assert.equal(topupAmount("5000.01"), null);
  assert.equal(topupAmount("50.555"), null);
});

test("transfer amounts stay within RM10 to RM5,000", () => {
  assert.equal(sendAmount("10"), 1000);
  assert.equal(sendAmount("5,000"), 500000);
  assert.equal(sendAmount("12.34"), 1234);
  assert.equal(sendAmount("9.99"), null);
  assert.equal(sendAmount("5000.01"), null);
  assert.equal(sendAmount("abc"), null);
});

test("Rupiah and rates are written the Indonesian way", () => {
  assert.equal(formatIDR(1750000), "Rp1.750.000");
  assert.equal(formatIDR(53827), "Rp53.827");
  assert.equal(formatIDR(500), "Rp500");
  assert.equal(formatIDR(21810000), "Rp21.810.000");
  assert.equal(formatRate(35000000), "Rp3.500");
  assert.equal(formatRate(43620000), "Rp4.362");
});
