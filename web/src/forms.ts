// Checks done in the browser before anything is sent. The server checks everything again.

export type SignupFields = "name" | "phone" | "pin" | "pin2";
export type FieldErrors = Partial<Record<SignupFields, string>>;

// checkSignup only catches what the server cannot: the second PIN, which is never sent.
export function checkSignup(pin: string, pin2: string): FieldErrors {
  return pin === pin2 ? {} : { pin2: "pin_mismatch" };
}

// The next three copy the server's rules, so a wrong name, phone, or easy PIN is shown on its own
// screen before the next step. The server checks them again and stays the one that decides.

// checkName mirrors the server: 2 to 60 characters after collapsing spaces, no digits or control characters.
export function checkName(name: string): string | null {
  const n = name.trim().split(/\s+/).join(" ");
  const length = [...n].length;
  if (length < 2 || length > 60 || /[\p{Nd}\p{Cc}]/u.test(n)) return "invalid_name";
  return null;
}

// checkPhone mirrors the server: a Malaysian mobile number, 1 and then 8 or 9 digits, after +60, 60, or 0.
export function checkPhone(phone: string): string | null {
  const s = phone.trim().replace(/[ -]/g, "").replace(/^(\+60|60|0)/, "");
  return /^1\d{8,9}$/.test(s) ? null : "invalid_phone";
}

// checkPin mirrors the server: 6 digits, not all the same, and not a run going up or down by one.
export function checkPin(pin: string): string | null {
  if (!/^\d{6}$/.test(pin)) return "invalid_pin";
  const steps = [...pin].slice(1).map((c, i) => Number(c) - Number(pin[i]));
  if ([0, 1, -1].some((d) => steps.every((s) => s === d))) return "weak_pin";
  return null;
}

// onlyDigits keeps what a PIN box may hold: up to 6 digits.
export function onlyDigits(value: string): string {
  return value.replace(/\D/g, "").slice(0, 6);
}

export type Route =
  | "home"
  | "login"
  | "signup"
  | "status"
  | "topup"
  | "topupResult"
  | "recipients"
  | "newRecipient"
  | "send"
  | "transfer"
  | "account"
  | "notFound"
  | "office"
  | "officeSignIn"
  | "officeNotFound";

// topupIdOf is the id in /topup/<id>, where Stripe sends the browser back after paying.
export function topupIdOf(path: string): string | null {
  return /^\/topup\/(\d{1,18})\/*$/.exec(path)?.[1] ?? null;
}

// transferIdOf is the id in /kiriman/<id>, the screen of one transfer.
export function transferIdOf(path: string): string | null {
  return /^\/kiriman\/(\d{1,18})\/*$/.exec(path)?.[1] ?? null;
}

export function routeOf(path: string): Route {
  const p = path.replace(/\/+$/, "") || "/";
  if (p.startsWith("/backoffice/") && p !== "/backoffice/sign-in") return "officeNotFound";
  if (topupIdOf(p)) return "topupResult";
  if (transferIdOf(p)) return "transfer";
  switch (p) {
    case "/akun":
      return "account";
    case "/kirim":
      return "send";
    case "/penerima":
      return "recipients";
    case "/penerima/baru":
      return "newRecipient";
    case "/topup":
      return "topup";
    case "/backoffice":
      return "office";
    case "/backoffice/sign-in":
      return "officeSignIn";
    case "/":
      return "home";
    case "/masuk":
      return "login";
    case "/daftar":
      return "signup";
    case "/status":
      return "status";
    default:
      return "notFound";
  }
}

export type Session = "unknown" | "in" | "out";

// redirectFor sends a visitor without a session away from home, and a signed-in one away from the forms.
// For back office routes the session is the Operator session, for the others the Pengirim session.
export function redirectFor(route: Route, session: Session): string | null {
  if (route === "notFound") return "/";
  if (route === "officeNotFound") return "/backoffice";
  if (route === "office" && session === "out") return "/backoffice/sign-in";
  if (route === "officeSignIn" && session === "in") return "/backoffice";
  if (signedInArea(route) && session === "out") return "/masuk";
  if ((route === "login" || route === "signup") && session === "in") return "/";
  return null;
}

// isOffice tells back office routes, which use the Operator session and language, from Pengirim routes.
export function isOffice(route: Route): boolean {
  return route === "office" || route === "officeSignIn" || route === "officeNotFound";
}

// signedInArea lists the Pengirim screens that need a session. A failed session check keeps them
// on screen with their own error, instead of sending to sign-in.
export function signedInArea(route: Route): boolean {
  return ["home", "topup", "topupResult", "recipients", "newRecipient", "send", "transfer", "account"].includes(route);
}

// maskAccount shows only the last 4 digits of a recipient's number.
export function maskAccount(account: string): string {
  return `•••• ${account.slice(-4)}`;
}

// retryMinutes turns the server's retry_after seconds into whole minutes, rounded up, at least 1.
export function retryMinutes(seconds: unknown): string {
  const s = Number(seconds);
  return String(Number.isFinite(s) && s > 60 ? Math.ceil(s / 60) : 1);
}

// initials are the first letters of the first two words, for the round badge in lists: "Adik Budi" is "AB".
export function initials(name: string): string {
  return name
    .trim()
    .split(/\s+/)
    .slice(0, 2)
    .map((w) => [...w][0] ?? "")
    .join("")
    .toUpperCase();
}

// formatPhone writes the stored +601XXXXXXXX(X) the way it was typed on sign-up: +60 12-345 6789.
export function formatPhone(phone: string): string {
  const n = phone.replace(/^\+60/, "");
  if (!/^1\d{8,9}$/.test(n)) return phone;
  return `+60 ${n.slice(0, 2)}-${n.slice(2, -4)} ${n.slice(-4)}`;
}
