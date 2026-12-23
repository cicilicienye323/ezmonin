// Calls to the EZMonin API. Errors come back as {error: "<code>"}; the screens translate the code.

export type Me = { role: "sender"; name: string; phone: string };
export type Wallet = { currency: "MYR"; scale: 2; balance: number };
export type OperatorMe = { role: "operator"; name: string; email: string };

export type Reply<T> =
  | { ok: true; data: T }
  | { ok: false; status: number; error: string; body: Record<string, unknown> }
  | { ok: false; status: 0; error: "offline"; body: Record<string, unknown> };

async function call<T>(method: string, path: string, body?: unknown): Promise<Reply<T>> {
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: body === undefined ? {} : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    return { ok: false, status: 0, error: "offline", body: {} };
  }
  const data = res.status === 204 ? {} : await res.json().catch(() => ({}));
  if (res.ok) return { ok: true, data: data as T };
  return { ok: false, status: res.status, error: String(data.error ?? "server_error"), body: data };
}

export const api = {
  me: () => call<Me>("GET", "/api/me"),
  wallet: () => call<Wallet>("GET", "/api/wallet"),
  signup: (name: string, phone: string, pin: string) => call<Me>("POST", "/api/signup", { name, phone, pin }),
  login: (phone: string, pin: string) => call<Me>("POST", "/api/login", { phone, pin }),
  logout: () => call<object>("POST", "/api/logout", {}),
  operatorMe: () => call<OperatorMe>("GET", "/api/operator/me"),
  operatorLogin: (email: string, password: string) => call<OperatorMe>("POST", "/api/operator/login", { email, password }),
  operatorLogout: () => call<object>("POST", "/api/operator/logout", {}),
};
