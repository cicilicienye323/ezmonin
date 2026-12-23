// Money arrives from the API as an integer in the smallest unit. It becomes text here, and only here.

// formatMYR writes sen the Malaysian way in both languages: RM1,000.00.
// It works on the digits as text, so no float rounding can touch the amount.
// limit: exact up to Number.MAX_SAFE_INTEGER sen (about RM90 trillion); the API caps a line at 10^15 sen.
export function formatMYR(sen: number): string {
  const digits = String(Math.abs(Math.trunc(sen))).padStart(3, "0");
  const ringgit = digits.slice(0, -2).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${sen < 0 ? "-" : ""}RM${ringgit}.${digits.slice(-2)}`;
}
