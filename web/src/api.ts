// Calls to the EZMonin API. Errors come back as {error: "<code>"}; the screens translate the code.

export type Me = { role: "sender"; name: string; phone: string };
export type Wallet = { currency: "MYR"; scale: 2; balance: number };
export type OperatorMe = { role: "operator"; name: string; email: string };
export type TopupStatus = "pending" | "paid" | "failed" | "expired";
export type Topup = { id: number; amount: number; status: TopupStatus; checkout_url?: string };
export type Channel = "ID_BRI" | "ID_DANA" | "ID_GOPAY";
// holder_name is the name the bank has, never what the Pengirim typed.
export type Recipient = { id: number; label: string; channel: Channel; account: string; holder_name: string };
// Rates are at scale 4 (35000000 = Rp3.500 per RM), amounts in sen, idr_amount in whole Rupiah.
export type Quote = { id: number; amount: number; fee: number; total: number; rate: number; scale: 4; idr_amount: number; rate_at: string; expires_at: string };
export type TransferStatus = "held" | "sending" | "sent" | "paid" | "failed" | "reversed";
// sent_at and settled_at are missing until the step happened; notice only after a payout succeeded.
export type Transfer = Omit<Quote, "expires_at"> & {
  status: TransferStatus;
  failure_code?: string;
  created_at: string;
  sent_at?: string;
  settled_at?: string;
  reversed_at?: string;
  notice?: string;
  recipient: Recipient;
};

// Back office. Amounts in the smallest unit of their currency; rates at scale 4.
export type Position = { code: string; currency: "MYR" | "IDR"; balance: number };
export type Positions = { accounts: Position[]; wallets: { count: number; balance: number } };
export type Profit = { fee_income: number; fx_spread: number; paid_count: number };
export type LedgerEntry = { account: string | null; sender_name: string | null; currency: "MYR" | "IDR"; amount: number };
export type LedgerTransaction = { id: number; kind: string; key: string; reverses_id: number | null; created_at: string; entries: LedgerEntry[] };
export type LedgerPage = { transactions: LedgerTransaction[]; next_before?: number };
export type RateHour = { hour: string; low: number; high: number; last: number; customer_last: number };
export type Stock = {
  stock: number;
  waiting: number;
  available: number;
  low: number;
  target: number;
  rate_fresh: boolean;
  buys: { created_at: string; partner_rate: number; idr: number; sen: number }[];
};
export type VolumeDay = { day: string; paid_count: number; paid_amount: number; failed_count: number; open_count: number };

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
  // key is one per top-up the Pengirim means to make; sending it again returns the same top-up.
  startTopup: (amount: number, key: string) => call<Topup>("POST", "/api/topups", { amount, key }),
  topup: (id: string) => call<Topup>("GET", `/api/topups/${encodeURIComponent(id)}`),
  recipients: () => call<{ recipients: Recipient[] }>("GET", "/api/recipients"),
  // The bank's name for a number; id and label only when the number is saved already.
  checkRecipient: (channel: Channel, account: string) =>
    call<Pick<Recipient, "channel" | "account" | "holder_name"> & Partial<Recipient>>("POST", "/api/recipients/check", { channel, account }),
  saveRecipient: (label: string, channel: Channel, account: string) => call<Recipient>("POST", "/api/recipients", { label, channel, account }),
  quote: (amount: number) => call<Quote>("POST", "/api/quotes", { amount }),
  // key is one per transfer the Pengirim means to make; sending it again returns the same transfer.
  send: (quoteId: number, recipientId: number, pin: string, key: string) =>
    call<Transfer>("POST", "/api/transfers", { quote_id: quoteId, recipient_id: recipientId, pin, key }),
  transfers: () => call<{ transfers: Transfer[] }>("GET", "/api/transfers"),
  transfer: (id: string) => call<Transfer>("GET", `/api/transfers/${encodeURIComponent(id)}`),
  operatorMe: () => call<OperatorMe>("GET", "/api/operator/me"),
  operatorLogin: (email: string, password: string) => call<OperatorMe>("POST", "/api/operator/login", { email, password }),
  operatorLogout: () => call<object>("POST", "/api/operator/logout", {}),
  positions: () => call<Positions>("GET", "/api/operator/positions"),
  profit: () => call<Profit>("GET", "/api/operator/profit"),
  ledger: (kind: string, before?: number) =>
    call<LedgerPage>("GET", `/api/operator/ledger?${new URLSearchParams({ ...(kind ? { kind } : {}), ...(before ? { before: String(before) } : {}) })}`),
  rates: () => call<{ hours: RateHour[]; scale: 4 }>("GET", "/api/operator/rates"),
  volume: () => call<{ days: VolumeDay[] }>("GET", "/api/operator/volume"),
  stock: () => call<Stock>("GET", "/api/operator/stock"),
};
