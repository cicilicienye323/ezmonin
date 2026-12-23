// Money arrives from the API as an integer in the smallest unit. It becomes text here, and only here.

// formatMYR writes sen the Malaysian way in both languages: RM1,000.00.
// It works on the digits as text, so no float rounding can touch the amount.
// limit: exact up to Number.MAX_SAFE_INTEGER sen (about RM90 trillion); the API caps a line at 10^15 sen.
export function formatMYR(sen: number): string {
  const digits = String(Math.abs(Math.trunc(sen))).padStart(3, "0");
  const ringgit = digits.slice(0, -2).replace(/\B(?=(\d{3})+(?!\d))/g, ",");
  return `${sen < 0 ? "-" : ""}RM${ringgit}.${digits.slice(-2)}`;
}

// A top-up is RM10.00 to RM5,000.00; the API checks the same limits.
export const TOPUP_MIN = 1000;
export const TOPUP_MAX = 500000;

// parseMYR turns typed ringgit into sen: "50", "50.5", or "1,000.00" with correct comma groups.
// It reads the digits as text, so 0.07 is 7 sen and never 6.999… .
// limit: at most 12 ringgit digits, far above any top-up; raise it in the regex and the length check.
export function parseMYR(text: string): number | null {
  const m = /^(\d{1,3}(?:,\d{3})+|\d{1,12})(?:\.(\d{1,2}))?$/.exec(text.trim());
  if (!m) return null;
  const ringgit = m[1].replaceAll(",", "");
  if (ringgit.length > 12) return null;
  return Number(ringgit) * 100 + Number((m[2] ?? "").padEnd(2, "0"));
}

// topupAmount is the sen of a valid top-up, or null when the text is not one.
export function topupAmount(text: string): number | null {
  const sen = parseMYR(text);
  return sen !== null && sen >= TOPUP_MIN && sen <= TOPUP_MAX ? sen : null;
}

// A transfer is RM10.00 to RM5,000.00 before the fee; the API checks the same limits.
export const SEND_MIN = 1000;
export const SEND_MAX = 500000;

// sendAmount is the sen of a valid transfer amount, or null when the text is not one.
export function sendAmount(text: string): number | null {
  const sen = parseMYR(text);
  return sen !== null && sen >= SEND_MIN && sen <= SEND_MAX ? sen : null;
}

// formatIDR writes whole Rupiah the Indonesian way in both languages: Rp1.750.000.
export function formatIDR(rupiah: number): string {
  const digits = String(Math.abs(Math.trunc(rupiah))).replace(/\B(?=(\d{3})+(?!\d))/g, ".");
  return `${rupiah < 0 ? "-" : ""}Rp${digits}`;
}

// formatRate writes a rate at scale 4 in Rupiah: 35000000 is Rp3.500. Customer rates are whole Rupiah.
export function formatRate(rate: number): string {
  return formatIDR(Math.trunc(rate / 10000));
}
