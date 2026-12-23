// Checks done in the browser before anything is sent. The server checks everything again.

export type SignupFields = "name" | "phone" | "pin" | "pin2";
export type FieldErrors = Partial<Record<SignupFields, string>>;

// checkSignup only catches what the server cannot: the second PIN, which is never sent.
export function checkSignup(pin: string, pin2: string): FieldErrors {
  return pin === pin2 ? {} : { pin2: "pin_mismatch" };
}

// onlyDigits keeps what a PIN box may hold: up to 6 digits.
export function onlyDigits(value: string): string {
  return value.replace(/\D/g, "").slice(0, 6);
}

export type Route = "home" | "login" | "signup" | "status" | "notFound" | "office" | "officeSignIn" | "officeNotFound";

export function routeOf(path: string): Route {
  const p = path.replace(/\/+$/, "") || "/";
  if (p.startsWith("/backoffice/") && p !== "/backoffice/sign-in") return "officeNotFound";
  switch (p) {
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
  if (route === "home" && session === "out") return "/masuk";
  if ((route === "login" || route === "signup") && session === "in") return "/";
  return null;
}

// isOffice tells back office routes, which use the Operator session and language, from Pengirim routes.
export function isOffice(route: Route): boolean {
  return route === "office" || route === "officeSignIn" || route === "officeNotFound";
}
