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

export type Route = "home" | "login" | "signup" | "status" | "notFound";

export function routeOf(path: string): Route {
  switch (path.replace(/\/+$/, "") || "/") {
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
export function redirectFor(route: Route, session: Session): string | null {
  if (route === "notFound") return "/";
  if (route === "home" && session === "out") return "/masuk";
  if ((route === "login" || route === "signup") && session === "in") return "/";
  return null;
}
