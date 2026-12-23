import { test } from "node:test";
import assert from "node:assert/strict";
import { checkSignup, isOffice, onlyDigits, redirectFor, routeOf } from "../src/forms.ts";

test("a second PIN that differs is refused before sending", () => {
  assert.deepEqual(checkSignup("482915", "482916"), { pin2: "pin_mismatch" });
});

test("matching PINs pass the browser check", () => {
  assert.deepEqual(checkSignup("482915", "482915"), {});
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
