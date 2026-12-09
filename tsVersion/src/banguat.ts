// Official USD -> GTQ reference rate from the Banco de Guatemala SOAP service.
// Only that pair exists there. Mirrors internal/banguat in the Go version.
import { formatRate, parseRate } from "./rates.js";

export const BANGUAT_URL = "https://www.banguat.gob.gt/variables/ws/TipoCambio.asmx";
const NS = "http://www.banguat.gob.gt/variables/ws/";
const MAX_BODY = 1 << 20;

export interface BanguatRate {
  from: "USD";
  to: "GTQ";
  rate: string;
  rate_date: string; // YYYY-MM-DD
}

/** Anything that can answer "what is the official rate today?" (fakeable in tests). */
export interface RateSource {
  today(): Promise<BanguatRate>;
}

const ENVELOPE =
  `<?xml version="1.0" encoding="utf-8"?>` +
  `<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">` +
  `<soap:Body><TipoCambioDia xmlns="${NS}"/></soap:Body></soap:Envelope>`;

export function parseBanguat(xml: string): BanguatRate {
  const block = /<VarDolar>([\s\S]*?)<\/VarDolar>/.exec(xml)?.[1];
  if (block === undefined) throw new Error("banguat: response has no rate");
  const fecha = /<fecha>\s*([^<]*?)\s*<\/fecha>/.exec(block)?.[1] ?? "";
  const ref = /<referencia>\s*([^<]*?)\s*<\/referencia>/.exec(block)?.[1] ?? "";
  const m = /^(\d{2})\/(\d{2})\/(\d{4})$/.exec(fecha);
  if (!m) throw new Error(`banguat: bad date "${fecha}"`);
  const [, dd, mm, yyyy] = m;
  const iso = `${yyyy}-${mm}-${dd}`;
  if (Number.isNaN(Date.parse(iso)) || new Date(iso).toISOString().slice(0, 10) !== iso) {
    throw new Error(`banguat: bad date "${fecha}"`);
  }
  return { from: "USD", to: "GTQ", rate: formatRate(parseRate(ref)), rate_date: iso };
}

export function banguatClient(url = BANGUAT_URL, fetchFn: typeof fetch = fetch): RateSource {
  return {
    async today() {
      const res = await fetchFn(url, {
        method: "POST",
        headers: { "Content-Type": "text/xml; charset=utf-8", SOAPAction: `"${NS}TipoCambioDia"` },
        body: ENVELOPE,
        signal: AbortSignal.timeout(10_000),
      });
      if (!res.ok) throw new Error(`banguat: unexpected status ${res.status}`);
      const text = await res.text();
      if (text.length > MAX_BODY) throw new Error("banguat: response too large");
      return parseBanguat(text);
    },
  };
}
