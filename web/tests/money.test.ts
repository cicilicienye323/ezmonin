import { test } from "node:test";
import assert from "node:assert/strict";
import { formatMYR } from "../src/money.ts";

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
