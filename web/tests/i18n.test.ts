import { test } from "node:test";
import assert from "node:assert/strict";
import { initialLang, LANG_STORAGE_KEY, messages, OFFICE_LANG_STORAGE_KEY } from "../src/i18n.ts";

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

test("the back office opens in English on a first visit, apart from the sender choice", () => {
  assert.notEqual(OFFICE_LANG_STORAGE_KEY, LANG_STORAGE_KEY);
  assert.equal(initialLang(null, "en"), "en");
  assert.equal(initialLang("id", "en"), "id");
});
