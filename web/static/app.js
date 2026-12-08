"use strict";

const state = { currencies: new Map(), accounts: new Map(), budgets: new Map() };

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

function fillSelects(cls, rows, label, optional) {
  document.querySelectorAll(`select.${cls}`).forEach((sel) => {
    const prev = sel.value;
    const none = optional ? '<option value="">— ninguna —</option>' : "";
    sel.innerHTML = none + rows.map((r) => `<option value="${r.id}">${label(r)}</option>`).join("");
    if (prev) sel.value = prev;
  });
}

async function loadCategories() {
  const rows = await api("GET", "/api/categories");
  fillSelects("category-select", rows, (c) => esc(c.name), true);
  $("categories").innerHTML = rows.length
    ? rows.map((c) => li(esc(c.name),
        `<button type="button" class="danger" data-del-category="${c.id}" aria-label="Eliminar ${esc(c.name)}">×</button>`)).join("")
    : empty;
}

async function loadBudgets() {
  const rows = await api("GET", "/api/budgets");
  state.budgets = new Map(rows.map((b) => [b.id, b]));
  fillSelects("budget-select", rows, (b) => `${esc(b.name)} (${esc(b.currency_code)})`, true);
  $("budgets").innerHTML = rows.length
    ? rows.map((b) => {
        const pct = b.limit_minor > 0 ? Math.min(100, Math.round((b.spent_minor / b.limit_minor) * 100)) : (b.spent_minor > 0 ? 100 : 0);
        const cat = b.category_name ? ` · ${esc(b.category_name)}` : "";
        const left = b.over
          ? `<span class="neg">excedido por ${fmt(-b.remaining_minor, b.currency_code)}</span>`
          : `<span class="muted">quedan ${fmt(b.remaining_minor, b.currency_code)}</span>`;
        return `<li class="stack">
          <div class="row"><span>${esc(b.name)} <span class="muted">${cat} · ${esc(b.period_start)} → ${esc(b.period_end)}</span></span>
            <button type="button" class="danger" data-del-budget="${b.id}" aria-label="Eliminar ${esc(b.name)}">×</button></div>
          <progress class="${b.over ? "over" : ""}" max="100" value="${pct}"></progress>
          <div class="row"><span class="amount">${fmt(b.spent_minor, b.currency_code)} / ${fmt(b.limit_minor, b.currency_code)}</span>${left}</div>
        </li>`;
      }).join("")
    : empty;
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
    await Promise.all([loadAccounts(), loadCategories(), loadBudgets()]);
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
    category_id: f.category_id ? Number(f.category_id) : undefined,
    budget_id: f.budget_id ? Number(f.budget_id) : undefined,
    description: f.description.trim(), occurred_on: f.occurred_on || undefined,
  });
  // Validate against the budget: warn if this pushed it over the limit.
  if (f.budget_id) {
    const b = (await api("GET", "/api/budgets")).find((x) => x.id === Number(f.budget_id));
    if (b?.over) {
      toast(`Presupuesto "${b.name}" excedido por ${fmt(-b.remaining_minor, b.currency_code)}`, true);
      return;
    }
  }
  toast("Transacción registrada");
});

onSubmit("form-category", async (f) => {
  await api("POST", "/api/categories", { name: f.name.trim() });
  toast("Categoría creada");
});

onSubmit("form-budget", async (f) => {
  const limit = toMinor(f.limit, decimals(f.currency_code));
  if (limit === null || limit < 0) throw new Error("Límite inválido");
  await api("POST", "/api/budgets", {
    name: f.name.trim(), currency_code: f.currency_code, limit_minor: limit,
    category_id: f.category_id ? Number(f.category_id) : undefined,
    period_start: f.period_start, period_end: f.period_end,
  });
  toast("Presupuesto creado");
});

// Delete buttons (event delegation; lists are re-rendered often)
function onDelete(listId, attr, urlBase, okMsg, confirmMsg) {
  $(listId).addEventListener("click", async (ev) => {
    const btn = ev.target.closest(`[${attr}]`);
    if (!btn || !confirm(confirmMsg)) return;
    btn.disabled = true;
    try {
      await api("DELETE", `${urlBase}/${btn.getAttribute(attr)}`, {});
      toast(okMsg);
      await refresh();
    } catch (e) {
      toast(e.message, true);
      btn.disabled = false;
    }
  });
}
onDelete("categories", "data-del-category", "/api/categories", "Categoría eliminada", "¿Eliminar esta categoría?");
onDelete("budgets", "data-del-budget", "/api/budgets", "Presupuesto eliminado", "¿Eliminar este presupuesto? Sus transacciones se conservan sin presupuesto.");

// Default budget period: current month.
(() => {
  const now = new Date(), pad = (n) => String(n).padStart(2, "0");
  const y = now.getFullYear(), m = now.getMonth() + 1;
  const last = new Date(y, m, 0).getDate();
  const f = $("form-budget");
  f.elements.period_start.defaultValue = `${y}-${pad(m)}-01`;
  f.elements.period_end.defaultValue = `${y}-${pad(m)}-${pad(last)}`;
  f.reset();
})();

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

onSubmit("form-password", async (f) => {
  if (f.new_password !== f.confirm_password) throw new Error("Las contraseñas nuevas no coinciden");
  await api("POST", "/api/password", {
    current_password: f.current_password, new_password: f.new_password,
  });
  $("security").open = false;
  toast("Contraseña actualizada");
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
