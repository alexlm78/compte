// Money is an integer count of minor units (cents). Same idea as internal/money in Go.
//
// TS note: `number` is a 64-bit float, safe for integers up to 2^53. That is
// plenty for cents; if you ever need more, use `bigint`.

export function parseMoney(input: string, minorUnit = 2): number {
  const s = input.trim();
  const negative = s.startsWith("-");
  const body = negative ? s.slice(1) : s;
  const [whole = "", frac = ""] = body.split(".");
  if (whole === "" || frac.length > minorUnit || !/^\d+$/.test(whole + frac)) {
    throw new Error(`invalid amount "${input}"`);
  }
  const value = Number(whole + frac.padEnd(minorUnit, "0"));
  return negative ? -value : value;
}

export function formatMoney(minor: number, minorUnit = 2): string {
  const sign = minor < 0 ? "-" : "";
  const abs = Math.abs(minor);
  if (minorUnit === 0) return `${sign}${abs}`;
  const p = 10 ** minorUnit;
  return `${sign}${Math.floor(abs / p)}.${String(abs % p).padStart(minorUnit, "0")}`;
}
