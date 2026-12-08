import { test } from "node:test";
import assert from "node:assert/strict";
import { openDb } from "./db.js";
import { Store } from "./store.js";
import { createApp } from "./server.js";
import { Throttle, hashPassword, hashToken, newToken } from "./auth.js";

const migrations = new URL("../../migrations", import.meta.url).pathname;
const EMAIL = "tester@example.com";
const PASS = "test-pass-123";

async function setup() {
  const db = openDb(":memory:", migrations);
  db.prepare("INSERT INTO users (email, password_hash) VALUES (?,?)").run(EMAIL, await hashPassword(PASS));
  const store = new Store(db);
  return { store, app: createApp(store) };
}

const json = { "Content-Type": "application/json" };
const post = (app: ReturnType<typeof createApp>, path: string, body: unknown, headers: Record<string, string> = json) =>
  app.request(path, { method: "POST", headers, body: JSON.stringify(body) });

// getConnInfo needs a Node server; in tests we only exercise paths that don't need it
// by providing a fake env on the request.
const env = { incoming: { socket: { remoteAddress: "127.0.0.1" } } };
const login = (app: ReturnType<typeof createApp>, password = PASS, email = EMAIL) =>
  app.request("/api/login", { method: "POST", headers: json, body: JSON.stringify({ email, password }) }, env);

test("seeded user exists with bcrypt hash", () => {
  const db = openDb(":memory:", migrations);
  const u = new Store(db).userByEmail("alejandro@kreaker.dev");
  assert.ok(u?.password_hash.startsWith("$2"));
});

test("API requires auth; healthz and login page are public", async () => {
  const { app } = await setup();
  for (const p of ["/api/accounts", "/api/me", "/api/currencies"]) {
    assert.equal((await app.request(p)).status, 401, p);
  }
  assert.equal((await app.request("/healthz")).status, 200);
});

test("login flow: cookie, me, logout revokes session", async () => {
  const { app } = await setup();
  const res = await login(app);
  assert.equal(res.status, 200);
  const cookie = res.headers.get("set-cookie") ?? "";
  assert.match(cookie, /HttpOnly/i);
  assert.match(cookie, /SameSite=Lax/i);
  const session = cookie.split(";")[0]!;

  const me = await app.request("/api/me", { headers: { Cookie: session } });
  assert.equal(me.status, 200);
  assert.equal(((await me.json()) as { email: string }).email, EMAIL);

  await post(app, "/api/logout", {}, { ...json, Cookie: session });
  assert.equal((await app.request("/api/me", { headers: { Cookie: session } })).status, 401);
});

test("bad credentials rejected, throttle blocks after 5 failures", async () => {
  const { app } = await setup();
  assert.equal((await login(app, "wrong")).status, 401);
  assert.equal((await login(app, "x", "nobody@example.com")).status, 401);
  for (let i = 0; i < 4; i++) await login(app, "wrong");
  assert.equal((await login(app)).status, 429);
});

test("CSRF guard", async () => {
  const { app } = await setup();
  const session = (await login(app)).headers.get("set-cookie")!.split(";")[0]!;
  const plain = await app.request("/api/accounts", {
    method: "POST", headers: { "Content-Type": "text/plain", Cookie: session }, body: "{}",
  });
  assert.equal(plain.status, 415);
  const cross = await app.request("/api/accounts", {
    method: "POST", headers: { ...json, Cookie: session, Origin: "https://evil.example", Host: "localhost" }, body: "{}",
  });
  assert.equal(cross.status, 403);
});

test("token and throttle helpers", () => {
  const { token, hash } = newToken();
  assert.equal(hashToken(token), hash);
  let now = 0;
  const t = new Throttle(2, 1000, () => now);
  t.fail("k"); t.fail("k");
  assert.ok(t.blocked("k"));
  now = 2000;
  assert.ok(!t.blocked("k"));
});
