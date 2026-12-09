// Daily automatic refresh of the official exchange rates. Mirrors internal/scheduler/rates.go.
import type { Store } from "./store.js";
import type { RateSource } from "./banguat.js";
import type { EcbSource } from "./ecb.js";

// Local calendar day, like time.Now().Format in Go.
const ymd = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 10);

/**
 * Runs the sources the user enabled that have not succeeded today. A source that fails is
 * retried on the next call; one that succeeded waits for the next day. Never throws.
 */
export async function refreshRates(
  store: Store,
  sources: { banguat?: RateSource; ecb?: EcbSource },
  now = new Date(),
): Promise<void> {
  const day = ymd(now);
  for (const src of store.autoRatesDue(day)) {
    try {
      let created = 0;
      if (src === "banguat" && sources.banguat) {
        const r = await sources.banguat.today();
        if (store.saveRateIfNew({ from: r.from, to: r.to, rate: r.rate, rate_date: r.rate_date, source: "banguat" })) created++;
      } else if (src === "ecb" && sources.ecb) {
        const have = new Set(store.listCurrencies().map((c) => c.code));
        if (have.has("EUR")) {
          for (const r of await sources.ecb.latest()) {
            if (r.to === "EUR" || !have.has(r.to)) continue;
            if (store.saveRateIfNew({ from: r.from, to: r.to, rate: r.rate, rate_date: r.rate_date, source: "ecb" })) created++;
          }
        }
      } else {
        continue;
      }
      store.markAutoRates(src, day);
      console.log(`auto rates updated: ${src} (${created} new)`);
    } catch (e) {
      console.warn(`auto rates failed, will retry: ${src}:`, (e as Error).message);
    }
  }
}
