// HTTP layer with Hono (similar spirit to Go's net/http ServeMux).
import { Hono, type Context, type MiddlewareHandler } from "hono";
import { logger } from "hono/logger";
import { deleteCookie, getCookie, setCookie } from "hono/cookie";
import { getConnInfo } from "@hono/node-server/conninfo";
import { serveStatic } from "@hono/node-server/serve-static";
import { ConflictError, InvalidError, NotFoundError, type ExchangeRate, type RateInput, type Store, type User } from "./store.js";
import type { RateSource } from "./banguat.js";
import type { EcbSource } from "./ecb.js";
import {
  SESSION_TTL_MS, Throttle, burnTime, checkPassword, hashPassword, hashToken, newToken, validateNewPassword,
} from "./auth.js";

const COOKIE = "compte_session";

// Typed context variables: `c.get("user")` is a User (like Go's context.Value).
type Env = { Variables: { user: User } };

export interface AppOptions {
  secureCookie?: boolean;
  /** Official USD→GTQ rate provider; omitted disables the Banguat endpoints. */
  rates?: RateSource;
  /** European Central Bank EUR rates; omitted disables the ECB endpoints. */
  ecb?: EcbSource;
}

export function createApp(store: Store, opts: AppOptions = {}): Hono<Env> {
  const app = new Hono<Env>();
  const throttle = new Throttle(5, 15 * 60 * 1000);
  const cookieOpts = {
    path: "/",
    httpOnly: true,
    secure: opts.secureCookie ?? false,
    sameSite: "Lax" as const,
  };

  app.use(logger());

  // Security headers.
  app.use(async (c, next) => {
    await next();
    c.header("X-Content-Type-Options", "nosniff");
    c.header("X-Frame-Options", "DENY");
    c.header("Referrer-Policy", "same-origin");
    c.header(
      "Content-Security-Policy",
      "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-ancestors 'none'",
    );
    if (c.req.path.startsWith("/api/")) c.header("Cache-Control", "no-store");
  });

  // CSRF guard: same-origin + JSON bodies for state-changing requests.
  app.use(async (c, next) => {
    if (!["GET", "HEAD", "OPTIONS"].includes(c.req.method)) {
      const origin = c.req.header("Origin");
      if (origin && new URL(origin).host !== c.req.header("Host")) {
        return c.json({ error: "origin not allowed" }, 403);
      }
      if (!(c.req.header("Content-Type") ?? "").startsWith("application/json")) {
        return c.json({ error: "content-type must be application/json" }, 415);
      }
    }
    await next();
  });

  // Central error handler: replaces Go's respond() switch on errors.Is.
  app.onError((err, c) => {
    if (err instanceof InvalidError) return c.json({ error: err.message }, 400);
    if (err instanceof NotFoundError) return c.json({ error: err.message }, 404);
    if (err instanceof ConflictError) return c.json({ error: err.message }, 409);
    console.error(err);
    return c.json({ error: "internal error" }, 500);
  });

  // Middleware that requires a live session (Go: requireAuth).
  const requireAuth: MiddlewareHandler<Env> = async (c, next) => {
    const token = getCookie(c, COOKIE);
    const user = token ? store.userBySession(hashToken(token)) : undefined;
    if (!user) {
      if (token) deleteCookie(c, COOKIE, cookieOpts);
      return c.json({ error: "unauthorized" }, 401);
    }
    c.set("user", user);
    await next();
  };

  // ---- public ----
  app.get("/healthz", (c) => c.json({ status: "ok" }));

  app.post("/api/login", async (c) => {
    const body = (await c.req.json().catch(() => ({}))) as { email?: string; password?: string };
    const email = (body.email ?? "").trim().toLowerCase();
    const password = body.password ?? "";
    const ip = getConnInfo(c).remote.address ?? "unknown";
    const key = `${email}|${ip}`;

    if (throttle.blocked(key)) {
      c.header("Retry-After", "900");
      return c.json({ error: "demasiados intentos, espera unos minutos" }, 429);
    }

    const user = store.userByEmail(email);
    if (!user) await burnTime(password);
    if (!user || !(await checkPassword(user.password_hash, password))) {
      throttle.fail(key);
      return c.json({ error: "correo o contraseña incorrectos" }, 401); // same message either way
    }
    throttle.reset(key);

    const { token, hash } = newToken();
    const expires = new Date(Date.now() + SESSION_TTL_MS);
    store.createSession(user.id, hash, expires);
    setCookie(c, COOKIE, token, { ...cookieOpts, expires });
    return c.json({ id: user.id, email: user.email });
  });

  // ---- authenticated ----
  app.use("/api/*", async (c, next) => (c.req.path === "/api/login" ? next() : requireAuth(c, next)));

  app.post("/api/logout", (c) => {
    const token = getCookie(c, COOKIE);
    if (token) store.deleteSession(hashToken(token));
    deleteCookie(c, COOKIE, cookieOpts);
    return c.json({ status: "ok" });
  });
  app.post("/api/password", async (c) => {
    const user = c.get("user");
    const body = (await c.req.json().catch(() => ({}))) as { current_password?: string; new_password?: string };
    const current = body.current_password ?? "";
    const next = body.new_password ?? "";
    const key = `pw|${user.id}`;

    if (throttle.blocked(key)) {
      c.header("Retry-After", "900");
      return c.json({ error: "demasiados intentos, espera unos minutos" }, 429);
    }
    // 403 (not 401): the session is valid; 401 would make the UI log out.
    if (!(await checkPassword(user.password_hash, current))) {
      throttle.fail(key);
      return c.json({ error: "la contraseña actual es incorrecta" }, 403);
    }
    throttle.reset(key);

    const problem = validateNewPassword(next, current, user.email);
    if (problem) return c.json({ error: problem }, 400);

    store.changePassword(user.id, await hashPassword(next), hashToken(getCookie(c, COOKIE)!));
    return c.json({ status: "ok" });
  });

  app.get("/api/me", (c) => {
    const { id, email } = c.get("user");
    return c.json({ id, email });
  });

  app.get("/api/currencies", (c) => c.json(store.listCurrencies()));
  app.post("/api/currencies", async (c) => c.json(store.createCurrency(await c.req.json()), 201));
  app.put("/api/currencies/:code", async (c) =>
    c.json(store.updateCurrency(c.req.param("code"), await c.req.json())),
  );
  app.delete("/api/currencies/:code", (c) => {
    store.deleteCurrency(c.req.param("code"));
    return c.body(null, 204);
  });
  app.get("/api/accounts", (c) => c.json(c.req.query("all") === "1" ? store.listAllAccounts() : store.listAccounts()));
  app.post("/api/accounts", async (c) => c.json(store.createAccount(await c.req.json()), 201));
  app.put("/api/accounts/:id", async (c) => c.json(store.updateAccount(Number(c.req.param("id")), await c.req.json())));
  app.delete("/api/accounts/:id", (c) => {
    store.deleteAccount(Number(c.req.param("id")));
    return c.body(null, 204);
  });

  app.get("/api/transactions", (c) =>
    c.json(
      store.listTransactionsRange(
        Number(c.req.query("account_id") ?? 0),
        c.req.query("from") ?? "",
        c.req.query("to") ?? "",
        Number(c.req.query("limit") ?? 100),
      ),
    ),
  );
  // CSV downloads (UTF-8 BOM so Excel reads accents; RFC 4180 quoting like Go's encoding/csv).
  const csv = (c: Context<Env>, name: string, rows: string[][]) => {
    const cell = (s: string) => (/[",\r\n]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s);
    const day = new Date().toLocaleDateString("sv"); // YYYY-MM-DD, local
    return c.body("﻿" + rows.map((r) => r.map(cell).join(",")).join("\n") + "\n", 200, {
      "Content-Type": "text/csv; charset=utf-8",
      "Content-Disposition": `attachment; filename="${name}-${day}.csv"`,
      "Cache-Control": "no-store",
    });
  };
  app.get("/api/export/transactions.csv", (c) =>
    csv(c, "movimientos", store.exportTransactions(Number(c.req.query("account_id") ?? 0), c.req.query("from") ?? "", c.req.query("to") ?? "")),
  );
  app.get("/api/export/accounts.csv", (c) => csv(c, "cuentas", store.exportAccounts()));
  app.post("/api/transfers", async (c) => c.json(store.createTransfer(await c.req.json()), 201));

  app.get("/api/settings", (c) => c.json(store.getSettings()));
  app.put("/api/settings", async (c) => c.json(store.setSettings(await c.req.json().catch(() => ({})))));
  app.get("/api/summary", (c) => c.json(store.summary()));
  app.get("/api/spending", (c) => c.json(store.spendingByCategory(c.req.query("from") ?? "", c.req.query("to") ?? "")));
  app.get("/api/totals",(c) => c.json(store.periodTotals(c.req.query("from") ?? "", c.req.query("to") ?? "")));

  // ---- exchange rates (rate_e8 is internal, never sent) ----
  const publicRate = ({ rate_e8: _omit, ...rest }: ExchangeRate) => rest;
  app.get("/api/exchange-rates", (c) => c.json(store.listRates().map(publicRate)));
  app.post("/api/exchange-rates", async (c) => {
    const body = (await c.req.json().catch(() => ({}))) as Partial<RateInput>;
    // this endpoint is for typed rates; Banguat has its own
    return c.json(publicRate(store.saveRate({ ...body, source: "manual" })), 201);
  });
  app.delete("/api/exchange-rates/:id", (c) => {
    store.deleteRate(Number(c.req.param("id")));
    return c.body(null, 204);
  });
  // Upstream details are logged, never leaked to the client.
  const banguatToday = async (c: Context<Env>) => {
    if (!opts.rates) return { err: c.json({ error: "Banguat no está configurado" }, 503) };
    try {
      return { rate: await opts.rates.today() };
    } catch (e) {
      console.warn("banguat lookup failed:", (e as Error).message);
      return { err: c.json({ error: "no se pudo consultar el Banguat; escribe el tipo de cambio manualmente" }, 502) };
    }
  };
  app.get("/api/exchange-rates/banguat", async (c) => {
    const r = await banguatToday(c);
    return r.err ?? c.json({ ...r.rate, source: "banguat" });
  });
  app.post("/api/exchange-rates/banguat", async (c) => {
    const r = await banguatToday(c);
    if (r.err) return r.err;
    return c.json(publicRate(store.saveRate({ ...r.rate, source: "banguat" })), 201);
  });
  // ECB: EUR→X for the currencies the app has. Upstream details are logged, not leaked.
  const ecbRates = async (c: Context<Env>) => {
    if (!opts.ecb) return { err: c.json({ error: "el BCE no está configurado" }, 503) };
    const have = new Set(store.listCurrencies().map((x) => x.code));
    if (!have.has("EUR")) {
      return { err: c.json({ error: "el BCE publica tipos contra el EUR: agrega primero la moneda EUR" }, 400) };
    }
    try {
      return { rates: (await opts.ecb.latest()).filter((r) => r.to !== "EUR" && have.has(r.to)) };
    } catch (e) {
      console.warn("ecb lookup failed:", (e as Error).message);
      return { err: c.json({ error: "no se pudo consultar el BCE; escribe el tipo de cambio manualmente" }, 502) };
    }
  };
  app.get("/api/exchange-rates/ecb", async (c) => {
    const r = await ecbRates(c);
    return r.err ?? c.json({ source: "ecb", rates: r.rates });
  });
  app.post("/api/exchange-rates/ecb", async (c) => {
    const r = await ecbRates(c);
    if (r.err) return r.err;
    const saved = r.rates!.map((x) => publicRate(store.saveRate({ ...x, source: "ecb" })));
    return c.json(saved, 201);
  });
  app.get("/api/calendar", (c) => c.json(store.calendar(c.req.query("from") ?? "", c.req.query("to") ?? "")));
  app.get("/api/colors", (c) => c.json(store.listKindColors()));
  app.put("/api/colors/:kind", async (c) => {
    const body = (await c.req.json().catch(() => ({}))) as { color?: string };
    return c.json(store.setKindColor(c.req.param("kind"), body.color ?? ""));
  });
  app.post("/api/transactions", async (c) => c.json(store.createTransaction(await c.req.json()), 201));
  app.put("/api/transactions/:id", async (c) =>
    c.json(store.updateTransaction(Number(c.req.param("id")), await c.req.json())),
  );
  app.delete("/api/transactions/:id", (c) => {
    store.deleteTransaction(Number(c.req.param("id")));
    return c.body(null, 204);
  });

  app.get("/api/categories", (c) => c.json(store.listCategories()));
  app.post("/api/categories", async (c) => c.json(store.createCategory(await c.req.json()), 201));
  app.put("/api/categories/:id", async (c) =>
    c.json(store.updateCategory(Number(c.req.param("id")), await c.req.json())),
  );
  app.put("/api/budgets/:id", async (c) =>
    c.json(store.updateBudget(Number(c.req.param("id")), await c.req.json())),
  );
  app.delete("/api/categories/:id", (c) => {
    store.deleteCategory(Number(c.req.param("id")));
    return c.body(null, 204);
  });

  app.get("/api/budgets", (c) => c.json(store.budgetStatuses()));
  app.post("/api/budgets", async (c) => c.json(store.createBudget(await c.req.json()), 201));
  app.delete("/api/budgets/:id", (c) => {
    store.deleteBudget(Number(c.req.param("id")));
    return c.body(null, 204);
  });

  app.get("/api/scheduled-payments", (c) => c.json(store.listScheduledPayments()));
  app.post("/api/scheduled-payments", async (c) => c.json(store.createScheduledPayment(await c.req.json()), 201));
  app.put("/api/scheduled-payments/:id", async (c) =>
    c.json(store.updateScheduledPayment(Number(c.req.param("id")), await c.req.json())),
  );
  app.delete("/api/scheduled-payments/:id", (c) => {
    store.deleteScheduledPayment(Number(c.req.param("id")));
    return c.body(null, 204);
  });
  app.post("/api/scheduled-payments/:id/apply", async (c) => {
    const id = Number(c.req.param("id"));
    if (!Number.isInteger(id)) return c.json({ error: "bad id" }, 400);
    // rate/rate_source only matter for payments billed in another currency than the account's
    const body = (await c.req.json().catch(() => ({}))) as { paid_on?: string; rate?: string; rate_source?: string };
    return c.json(store.applyPayment(id, body.paid_on || undefined, body.rate, body.rate_source), 201);
  });

  app.get("/api/reminders", (c) => c.json(store.pendingReminders()));

  // Static UI shared with the Go version (public; JS redirects to /login.html on 401).
  app.use("/*", serveStatic({ root: "../web/static" }));
  return app;
}
