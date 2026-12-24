import { test } from "node:test";
import assert from "node:assert/strict";
import { checkName, checkPhone, checkPin, checkSignup, formatPhone, initials, isOffice, maskAccount, onlyDigits, redirectFor, retryMinutes, routeOf, topupIdOf, transferIdOf } from "../src/forms.ts";

test("a second PIN that differs is refused before sending", () => {
  assert.deepEqual(checkSignup("482915", "482916"), { pin2: "pin_mismatch" });
});

test("matching PINs pass the browser check", () => {
  assert.deepEqual(checkSignup("482915", "482915"), {});
});

// EZM-26: the same cases the server's sign-up test refuses, caught before the PIN screens.
test("names follow the server rule", () => {
  assert.equal(checkName("Siti Rahayu"), null);
  assert.equal(checkName("  Siti   Rahayu "), null);
  assert.equal(checkName("S"), "invalid_name");
  assert.equal(checkName("Siti 2"), "invalid_name");
  assert.equal(checkName("a".repeat(61)), "invalid_name");
});

test("phone numbers follow the server rule", () => {
  assert.equal(checkPhone("12-345 6789"), null);
  assert.equal(checkPhone("012-345 6789"), null);
  assert.equal(checkPhone("+60 11-2345 6789"), null);
  assert.equal(checkPhone("2-345 678"), "invalid_phone");
  assert.equal(checkPhone("12-345 678a"), "invalid_phone");
  assert.equal(checkPhone(""), "invalid_phone");
});

test("easy PINs are refused like on the server", () => {
  assert.equal(checkPin("482915"), null);
  assert.equal(checkPin("111111"), "weak_pin");
  assert.equal(checkPin("123456"), "weak_pin");
  assert.equal(checkPin("654321"), "weak_pin");
  assert.equal(checkPin("12345"), "invalid_pin");
});

test("a PIN box keeps only 6 digits", () => {
  assert.equal(onlyDigits("48 29a15 7"), "482915");
});

test("home without a session goes to sign-in", () => {
  assert.equal(redirectFor(routeOf("/"), "out"), "/masuk");
});

test("sign-in and sign-up with a session go home", () => {
  assert.equal(redirectFor(routeOf("/masuk"), "in"), "/");
  assert.equal(redirectFor(routeOf("/daftar/"), "in"), "/");
});

test("an unknown path goes home", () => {
  assert.equal(redirectFor(routeOf("/apa-saja"), "unknown"), "/");
});

test("nothing moves while the session is still unknown", () => {
  assert.equal(redirectFor(routeOf("/"), "unknown"), null);
  assert.equal(redirectFor(routeOf("/status"), "out"), null);
});

test("the back office without an Operator session goes to its sign-in", () => {
  assert.equal(redirectFor(routeOf("/backoffice"), "out"), "/backoffice/sign-in");
});

test("the back office sign-in with an Operator session goes to the back office", () => {
  assert.equal(redirectFor(routeOf("/backoffice/sign-in/"), "in"), "/backoffice");
});

test("an unknown back office path goes to the back office, not to the sender home", () => {
  assert.equal(redirectFor(routeOf("/backoffice/ledger"), "unknown"), "/backoffice");
});

test("back office paths are told apart from sender paths", () => {
  assert.equal(isOffice(routeOf("/backoffice")), true);
  assert.equal(isOffice(routeOf("/backoffice/sign-in")), true);
  assert.equal(isOffice(routeOf("/backoffice/x")), true);
  assert.equal(isOffice(routeOf("/masuk")), false);
  assert.equal(isOffice(routeOf("/backofficex")), false);
});

test("top-up screens need a Pengirim session", () => {
  assert.equal(redirectFor(routeOf("/topup"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/topup/42"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/topup/42"), "in"), null);
  assert.equal(isOffice(routeOf("/topup")), false);
});

test("the result screen reads the top-up id from the path", () => {
  assert.equal(routeOf("/topup/42/"), "topupResult");
  assert.equal(topupIdOf("/topup/42"), "42");
  assert.equal(routeOf("/topup/abc"), "notFound");
  assert.equal(topupIdOf("/topup/abc"), null);
});

// EZM-8 AC-8: only the last 4 digits show in the recipient list.
test("a recipient number shows only its last 4 digits", () => {
  assert.equal(maskAccount("002301000123308"), "•••• 3308");
  assert.equal(maskAccount("081234567890"), "•••• 7890");
});

test("recipient screens need a Pengirim session", () => {
  assert.equal(redirectFor(routeOf("/penerima"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/penerima/baru/"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/penerima/baru"), "in"), null);
  assert.equal(routeOf("/penerima/lain"), "notFound");
});

test("send screens need a Pengirim session and read the transfer id", () => {
  assert.equal(redirectFor(routeOf("/kirim"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/kiriman/7"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/kirim/"), "in"), null);
  assert.equal(transferIdOf("/kiriman/7/"), "7");
  assert.equal(routeOf("/kiriman/abc"), "notFound");
});

test("the wait after too many tries is shown in whole minutes, rounded up", () => {
  assert.equal(retryMinutes(900), "15");
  assert.equal(retryMinutes(61), "2");
  assert.equal(retryMinutes(1), "1");
  assert.equal(retryMinutes(undefined), "1");
});

// EZM-31: the Akun screen and the recipient rows show a round badge and the phone as typed.
test("initials take the first letter of the first two words", () => {
  assert.equal(initials("Siti Rahayu"), "SR");
  assert.equal(initials("Ibu"), "I");
  assert.equal(initials(" adik  budi santoso "), "AB");
});

test("a stored phone is written back the way it was typed", () => {
  assert.equal(formatPhone("+60123456789"), "+60 12-345 6789");
  assert.equal(formatPhone("+601123456789"), "+60 11-2345 6789");
  assert.equal(formatPhone("bukan nomor"), "bukan nomor");
});

test("the account screen needs a Pengirim session", () => {
  assert.equal(routeOf("/akun/"), "account");
  assert.equal(redirectFor(routeOf("/akun"), "out"), "/masuk");
  assert.equal(redirectFor(routeOf("/akun"), "in"), null);
});
