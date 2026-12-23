import { test } from "node:test";
import assert from "node:assert/strict";
import { initialLang, messages } from "../src/i18n.ts";

test("first visit opens in Indonesian", () => {
  assert.equal(initialLang(null), "id");
});

test("an unknown stored language opens in Indonesian", () => {
  assert.equal(initialLang("ms"), "id");
});

test("every word exists in Indonesian and English", () => {
  assert.deepEqual(Object.keys(messages.en).sort(), Object.keys(messages.id).sort());
  for (const lang of ["id", "en"] as const) {
    for (const [key, text] of Object.entries(messages[lang])) {
      assert.notEqual(text.trim(), "", `${lang}.${key} is empty`);
    }
  }
});

test("English chosen before a reload stays English", () => {
  assert.equal(initialLang("en"), "en");
});
