"use strict";

const state = { currencies: new Map(), accounts: new Map() };

// ---------- helpers ----------
const esc = (s) => String(s).replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const $ = (id) => document.getElementById(id);
const decimals = (cur) => state.currencies.get(cur)?.minor_unit ?? 2;

const fmt = (minor, cur) => {
  const d = decimals(cur);
  return new Intl.NumberFormat(undefined, { style: "currency", currency: cur })
    .format(minor / 10 ** d);
};

// "12.34" -> 1234 (integer minor units). Returns null if invalid.
function toMinor(text, d = 2) {
  const m = /^(-?)(\d+)(?:\.(\d*))?$/.exec(String(text).trim().replace(",", "."));
  if (!m || (m[3] || "").length > d) return null;
  const v = Number(m[2] + (m[3] || "").padEnd(d, "0"));
  return m[1] ? -v : v;
}

let toastTimer;
function toast(msg, isError = false) {
  const el = $("toast");
  el.textContent = msg;
  el.className = "toast" + (isError ? " error" : "");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), 4000);
}

async function api(method, url, body) {
  const res = await fetch(url, {
    method,
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  if (res.status === 401) {
    location.replace("/login.html");
    throw new Error("Sesión expirada");
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `Error ${res.status}`);
  return data;
}

const li = (left, right) => `<li><span>${left}</span><span>${right}</span></li>`;
const empty = '<li class="muted">Sin datos</li>';

// ---------- rendering ----------
async function loadCurrencies() {
  const list = await api("GET", "/api/currencies");
  state.currencies = new Map(list.map((c) => [c.code, c]));
  document.querySelectorAll("select.currencies").forEach((sel) => {
    sel.innerHTML = list.map((c) => `<option value="${esc(c.code)}">${esc(c.code)} – ${esc(c.name)}</option>`).join("");
  });
}

async function loadAccounts() {
  const rows = await api("GET", "/api/accounts");
  state.accounts = new Map(rows.map((a) => [a.id, a]));
  $("accounts").innerHTML = rows.length
    ? rows.map((a) => li(
        `${esc(a.name)} <span class="muted">· ${esc(a.currency_code)}</span>`,
        `<span class="amount">${fmt(a.balance_minor, a.currency_code)}</span>`)).join("")
    : empty;
  document.querySelectorAll("select.account-select").forEach((sel) => {
    const prev = sel.value;
    sel.innerHTML = rows.map((a) => `<option value="${a.id}">${esc(a.name)} (${esc(a.currency_code)})</option>`).join("");
    if (prev) sel.value = prev;
  });
}

async function loadTransactions() {
  const rows = await api("GET", "/api/transactions?limit=20");
  $("transactions").innerHTML = rows.length
    ? rows.map((t) => {
        const a = state.accounts.get(t.account_id);
        const cur = a?.currency_code ?? "USD";
        const sign = t.kind === "income" ? "+" : "−";
        const cls = t.kind === "income" ? "pos" : "neg";
        return li(
          `${esc(t.description || t.kind)} <span class="muted">· ${esc(a?.name ?? "?")} · ${esc(t.occurred_on)}</span>`,
          `<span class="amount ${cls}">${sign}${fmt(t.amount_minor, cur)}</span>`);
      }).join("")
    : empty;
}

async function loadScheduled() {
  const rows = await api("GET", "/api/scheduled-payments");
  $("scheduled").innerHTML = rows.length
    ? rows.map((p) => {
        const cur = state.accounts.get(p.account_id)?.currency_code ?? "USD";
        return li(
          `${esc(p.name)} <span class="muted">· vence ${esc(p.next_due_on)} · ${esc(p.frequency)}</span>`,
          `<span class="amount">${fmt(p.amount_minor, cur)}</span>
           <button type="button" class="secondary" data-apply="${p.id}">Aplicar</button>`);
      }).join("")
    : empty;
}

async function loadReminders() {
  const rows = await api("GET", "/api/reminders");
  $("reminders").innerHTML = rows.length
    ? rows.map((r) => li(esc(r.name), `<span class="muted">vence ${esc(r.due_on)}</span>`)).join("")
    : empty;
}

async function refresh() {
  try {
    await loadAccounts();
    await Promise.all([loadTransactions(), loadScheduled(), loadReminders()]);
  } catch (e) {
    toast(e.message, true);
  }
}

// ---------- forms ----------
function onSubmit(id, handler) {
  const form = $(id);
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const btn = form.querySelector("button[type=submit]");
    btn.disabled = true;
    try {
      await handler(Object.fromEntries(new FormData(form)));
      form.reset();
      await refresh();
    } catch (e) {
      toast(e.message, true);
    } finally {
      btn.disabled = false;
    }
  });
}

function amountFor(accountId, text) {
  const cur = state.accounts.get(Number(accountId))?.currency_code;
  const v = toMinor(text, decimals(cur));
  if (v === null || v <= 0) throw new Error("Monto inválido");
  return v;
}

onSubmit("form-account", async (f) => {
  const opening = toMinor(f.opening || "0", decimals(f.currency_code));
  if (opening === null) throw new Error("Saldo inicial inválido");
  await api("POST", "/api/accounts", {
    name: f.name.trim(), kind: f.kind, currency_code: f.currency_code, opening_minor: opening,
  });
  toast("Cuenta creada");
});

onSubmit("form-tx", async (f) => {
  await api("POST", "/api/transactions", {
    account_id: Number(f.account_id), kind: f.kind,
    amount_minor: amountFor(f.account_id, f.amount),
    description: f.description.trim(), occurred_on: f.occurred_on || undefined,
  });
  toast("Transacción registrada");
});

onSubmit("form-scheduled", async (f) => {
  await api("POST", "/api/scheduled-payments", {
    name: f.name.trim(), account_id: Number(f.account_id),
    amount_minor: amountFor(f.account_id, f.amount),
    frequency: f.frequency, next_due_on: f.next_due_on,
    remind_days_before: Number(f.remind_days_before),
  });
  toast("Pago programado");
});

// "Aplicar" buttons (event delegation: the list is re-rendered often)
$("scheduled").addEventListener("click", async (ev) => {
  const btn = ev.target.closest("[data-apply]");
  if (!btn) return;
  btn.disabled = true;
  try {
    await api("POST", `/api/scheduled-payments/${btn.dataset.apply}/apply`, {});
    toast("Pago aplicado");
    await refresh();
  } catch (e) {
    toast(e.message, true);
    btn.disabled = false;
  }
});

// ---------- session ----------
$("logout").addEventListener("click", async () => {
  try {
    await api("POST", "/api/logout", {});
  } catch { /* already logged out */ }
  location.replace("/login.html");
});

// ---------- boot ----------
api("GET", "/api/me")
  .then((u) => { $("user-email").textContent = u.email; })
  .then(loadCurrencies)
  .then(refresh)
  .catch((e) => toast(e.message, true));
