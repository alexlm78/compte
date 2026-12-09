// European Central Bank euro reference rates (daily eurofxref XML).
// Every rate is "units of currency per 1 EUR". Mirrors internal/ecb in the Go version.
import { formatRate, parseRate } from "./rates.js";

export const ECB_URL = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml";
const MAX_BODY = 1 << 20;

export interface EcbRate {
  from: "EUR";
  to: string;
  rate: string;
  rate_date: string; // YYYY-MM-DD
}

/** Anything that can answer "what are the EUR rates today?" (fakeable in tests). */
export interface EcbSource {
  latest(): Promise<EcbRate[]>;
}

/** Entries the app can't represent (unparsable or absurd numbers) are skipped. */
export function parseEcb(xml: string): EcbRate[] {
  const day = /<Cube\s+time=["']([^"']*)["'][^>]*>([\s\S]*?)<\/Cube>/.exec(xml);
  if (!day) throw new Error("ecb: response has no rates");
  const date = day[1]!;
  if (!/^\d{4}-\d{2}-\d{2}$/.test(date) || new Date(date).toISOString().slice(0, 10) !== date) {
    throw new Error(`ecb: bad date "${date}"`);
  }
  const out: EcbRate[] = [];
  for (const m of day[2]!.matchAll(/<Cube\s+currency=["']([^"']*)["']\s+rate=["']([^"']*)["']/g)) {
    const code = m[1]!.trim().toUpperCase();
    try {
      out.push({ from: "EUR", to: code, rate: formatRate(parseRate(m[2]!.trim())), rate_date: date });
    } catch {
      /* skip */
    }
  }
  if (out.length === 0) throw new Error("ecb: response has no usable rates");
  return out;
}

export function ecbClient(url = ECB_URL, fetchFn: typeof fetch = fetch): EcbSource {
  return {
    async latest() {
      const res = await fetchFn(url, { signal: AbortSignal.timeout(10_000) });
      if (!res.ok) throw new Error(`ecb: unexpected status ${res.status}`);
      const text = await res.text();
      if (text.length > MAX_BODY) throw new Error("ecb: response too large");
      return parseEcb(text);
    },
  };
}
