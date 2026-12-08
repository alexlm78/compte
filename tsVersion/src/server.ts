// HTTP layer with Hono (similar spirit to Go's net/http ServeMux).
import { Hono } from "hono";
import { logger } from "hono/logger";
import { serveStatic } from "@hono/node-server/serve-static";
import { InvalidError, NotFoundError, type Store } from "./store.js";

export function createApp(store: Store): Hono {
  const app = new Hono();
  app.use(logger());

  // Central error handler: replaces Go's respond() switch on errors.Is.
  app.onError((err, c) => {
    if (err instanceof InvalidError) return c.json({ error: err.message }, 400);
    if (err instanceof NotFoundError) return c.json({ error: err.message }, 404);
    console.error(err);
    return c.json({ error: "internal error" }, 500);
  });

  app.get("/healthz", (c) => c.json({ status: "ok" }));

  app.get("/api/currencies", (c) => c.json(store.listCurrencies()));
  app.get("/api/accounts", (c) => c.json(store.listAccounts()));
  app.post("/api/accounts", async (c) => c.json(store.createAccount(await c.req.json()), 201));

  app.get("/api/transactions", (c) =>
    c.json(store.listTransactions(Number(c.req.query("account_id") ?? 0), Number(c.req.query("limit") ?? 100))),
  );
  app.post("/api/transactions", async (c) => c.json(store.createTransaction(await c.req.json()), 201));

  app.get("/api/budgets", (c) => c.json(store.budgetStatuses()));

  app.get("/api/scheduled-payments", (c) => c.json(store.listScheduledPayments()));
  app.post("/api/scheduled-payments", async (c) => c.json(store.createScheduledPayment(await c.req.json()), 201));
  app.post("/api/scheduled-payments/:id/apply", async (c) => {
    const id = Number(c.req.param("id"));
    if (!Number.isInteger(id)) return c.json({ error: "bad id" }, 400);
    const body = (await c.req.json().catch(() => ({}))) as { paid_on?: string };
    return c.json(store.applyPayment(id, body.paid_on), 201);
  });

  app.get("/api/reminders", (c) => c.json(store.pendingReminders()));

  // Reuse the same static UI as the Go version.
  app.use("/*", serveStatic({ root: "../web/static" }));
  return app;
}
