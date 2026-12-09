// Exchange-rate math with integers only (same idea as internal/money/rate.go).
//
// A rate is "units of `to` per 1 `from`", stored as an integer scaled by 1e8.
// TS note: bigint is used for the intermediate product so it can't lose
// precision; the final amount must still fit in a safe `number`.

export const RATE_SCALE = 100_000_000;
const RATE_DECIMALS = 8;
const MAX_RATE_E8 = 1_000_000 * RATE_SCALE; // above 1,000,000 is almost surely a typo

/** "7.65432" -> 765432000 */
export function parseRate(input: string): number {
  const s = input.trim();
  const [whole = "", frac = "", ...rest] = s.split(".");
  if (rest.length > 0 || whole === "" || frac.length > RATE_DECIMALS || !/^\d+$/.test(whole) || !/^\d*$/.test(frac)) {
    throw new Error(`invalid rate "${input}" (max ${RATE_DECIMALS} decimals)`);
  }
  const v = Number(whole + frac.padEnd(RATE_DECIMALS, "0"));
  if (!Number.isSafeInteger(v) || v <= 0 || v > MAX_RATE_E8) throw new Error(`invalid rate "${input}"`);
  return v;
}

/** 765432000 -> "7.65432" (trailing zeros trimmed, at least 2 decimals) */
export function formatRate(e8: number): string {
  let s = `${Math.floor(e8 / RATE_SCALE)}.${String(e8 % RATE_SCALE).padStart(RATE_DECIMALS, "0")}`.replace(/0+$/, "");
  const decimals = s.length - s.indexOf(".") - 1;
  if (decimals < 2) s += "0".repeat(2 - decimals);
  return s;
}

/**
 * Minor units of one currency -> minor units of another, rounding half up.
 * With `inverse` the stored rate is applied backwards (to = from / rate).
 */
export function convertMinor(fromMinor: number, fromUnit: number, toUnit: number, rateE8: number, inverse: boolean): number {
  const scale = BigInt(RATE_SCALE);
  const rate = BigInt(rateE8);
  let num = BigInt(fromMinor) * 10n ** BigInt(toUnit);
  let den = 10n ** BigInt(fromUnit);
  if (inverse) {
    num *= scale;
    den *= rate;
  } else {
    num *= rate;
    den *= scale;
  }
  const out = (2n * num + den) / (2n * den);
  if (out > BigInt(Number.MAX_SAFE_INTEGER)) throw new Error("converted amount is too large");
  return Number(out);
}
