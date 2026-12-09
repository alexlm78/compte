import { serve } from "@hono/node-server";
import { env } from "node:process";
import { openDb } from "./db.js";
import { Store } from "./store.js";
import { createApp } from "./server.js";
import { banguatClient } from "./banguat.js";
import { ecbClient } from "./ecb.js";
import { refreshRates } from "./autorates.js";

const port = Number(env["COMPTE_PORT"] ?? 8081);
const dbPath = env["COMPTE_DB"] ?? "compte-ts.db";

// Migrations are shared with the Go version: one schema, two implementations.
const db = openDb(dbPath, new URL("../../migrations", import.meta.url).pathname);
const store = new Store(db);

// Reminder scheduler: hourly, like scheduler.Run in Go.
const tick = () => {
  store.purgeExpiredSessions();
  const n = store.generateReminders();
  if (n > 0) console.log(`reminders created: ${n}`);
};
tick();
const timer = setInterval(tick, 60 * 60 * 1000);

// Daily official rates, only for the sources enabled under Propiedades (like scheduler.RunRates in Go).
const rates = banguatClient(env["COMPTE_BANGUAT_URL"] || undefined);
const ecb = ecbClient(env["COMPTE_ECB_URL"] || undefined);
const refresh = () => void refreshRates(store, { banguat: rates, ecb });
refresh();
const ratesTimer = setInterval(refresh, 60 * 60 * 1000);

const server = serve({ fetch: createApp(store, {
    secureCookie: env["COMPTE_SECURE_COOKIE"] === "1",
    rates,
    ecb,
  }).fetch, port }, (info) =>
  console.log(`compte-ts listening on :${info.port} (db: ${dbPath})`),
);

// Graceful shutdown (Go: signal.NotifyContext).
for (const sig of ["SIGINT", "SIGTERM"] as const) {
  process.on(sig, () => {
    clearInterval(timer);
    clearInterval(ratesTimer);
    server.close(() => {
      db.close();
      process.exit(0);
    });
  });
}
