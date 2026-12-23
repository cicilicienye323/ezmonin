// Back office helpers with no React, so they are tested on their own.
import type { MessageKey } from "./i18n";

// The system accounts in the order of the money model, each with its name and meaning.
export const accountWords: Record<string, { name: MessageKey; meaning: MessageKey }> = {
  cash_stripe_myr: { name: "accCashStripe", meaning: "accCashStripeMeaning" },
  send_hold_myr: { name: "accSendHold", meaning: "accSendHoldMeaning" },
  fx_position_myr: { name: "accFxMyr", meaning: "accFxMyrMeaning" },
  fee_income_myr: { name: "accFeeIncome", meaning: "accFeeIncomeMeaning" },
  partner_myr: { name: "accPartnerMyr", meaning: "accPartnerMyrMeaning" },
  fx_position_idr: { name: "accFxIdr", meaning: "accFxIdrMeaning" },
  partner_idr: { name: "accPartnerIdr", meaning: "accPartnerIdrMeaning" },
  cash_xendit_idr: { name: "accCashXendit", meaning: "accCashXenditMeaning" },
};

export const ledgerKinds = ["topup", "send_hold", "payout_reserve", "payout", "fx_buy", "reversal"] as const;
export type LedgerKind = (typeof ledgerKinds)[number];

export const kindWords: Record<LedgerKind, MessageKey> = {
  topup: "kindTopup",
  send_hold: "kindSendHold",
  payout_reserve: "kindPayoutReserve",
  payout: "kindPayout",
  fx_buy: "kindFxBuy",
  reversal: "kindReversal",
};

// niceTicks gives about count round values from min to max, for a chart axis.
// The step is 1, 2, 2.5 or 5 times a power of ten, and the ticks cover min and max.
export function niceTicks(min: number, max: number, count = 4): number[] {
  if (!(max > min)) {
    const v = Number.isFinite(min) ? min : 0;
    return v === 0 ? [0, 1] : [v - Math.abs(v) * 0.01, v, v + Math.abs(v) * 0.01];
  }
  const raw = (max - min) / count;
  const power = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * power).find((s) => s >= raw) ?? 10 * power;
  const first = Math.floor(min / step) * step;
  const ticks: number[] = [];
  for (let v = first; v < max + step; v += step) ticks.push(Number(v.toPrecision(12)));
  return ticks;
}

// sumByCurrency adds up the system accounts and the wallets; every currency must come to zero.
export function sumByCurrency(accounts: { currency: string; balance: number }[], walletsMYR: number): Record<string, number> {
  const sums: Record<string, number> = { MYR: walletsMYR, IDR: 0 };
  for (const a of accounts) sums[a.currency] = (sums[a.currency] ?? 0) + a.balance;
  return sums;
}
