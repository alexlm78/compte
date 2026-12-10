import { Calendar, todayStr } from "/calendar.js";

const state = {
  currencies: new Map(), accounts: new Map(), budgets: new Map(), categories: new Map(),
  scheduled: new Map(), txs: new Map(), colors: [], events: [], selectedDate: null,
  rates: [], // exchange rate history, newest first
  displayCurrency: "USD",
  // Show amounts converted to the display currency (true) or in the currency they were created in (false).
  showConverted: localStorage.getItem("compte.showConverted") !== "0",
  // id being edited, or null (create mode)
  editing: { budget: null, category: null, account: null, transaction: null, scheduled: null, currency: null },
};

const TYPE_LABEL = { payment: "Pago", expense: "Gasto", income: "Depósito", transfer: "Transferencia" };

// ---------- helpers ----------
const esc = (s) => String(s).replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const $ = (id) => document.getElementById(id);
const decimals = (cur) => state.currencies.get(cur)?.minor_unit ?? 2;

const fmt = (minor, cur) => {
  const d = decimals(cur);
  try {
    return new Intl.NumberFormat(undefined, { style: "currency", currency: cur }).format(minor / 10 ** d);
  } catch {
    return `${(minor / 10 ** d).toFixed(d)} ${cur}`;
  }
};

// "12.34" -> 1234 (integer minor units). Returns null if invalid.
function toMinor(text, d = 2) {
  const m = /^(-?)(\d+)(?:\.(\d*))?$/.exec(String(text).trim().replace(",", "."));
  if (!m || (m[3] || "").length > d) return null;
  const v = Number(m[2] + (m[3] || "").padEnd(d, "0"));
  return m[1] ? -v : v;
}
const minorToText = (minor, cur) => (minor / 10 ** decimals(cur)).toFixed(decimals(cur));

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
const dot = (type, status = "done") =>
  `<i class="dot k-${esc(type)}${status === "done" ? "" : " hollow"}${status === "overdue" ? " overdue" : ""}"></i>`;

// ---------- navigation (sidebar) ----------
const sidebar = $("sidebar");
function setMenu(open) {
  sidebar.classList.toggle("open", open);
  $("scrim").hidden = !open;
  $("menu-toggle").setAttribute("aria-expanded", String(open));
}
$("menu-toggle").addEventListener("click", () => setMenu(!sidebar.classList.contains("open")));
$("scrim").addEventListener("click", () => setMenu(false));
document.addEventListener("keydown", (e) => { if (e.key === "Escape") setMenu(false); });

function showView() {
  const name = (location.hash.match(/^#\/(\w+)/) || [])[1];
  const view = document.getElementById(`view-${name}`) ? name : "dashboard";
  document.querySelectorAll(".view").forEach((v) => (v.hidden = v.id !== `view-${view}`));
  document.querySelectorAll(".sidebar nav button").forEach((b) => {
    if (b.dataset.view === view) b.setAttribute("aria-current", "page");
    else b.removeAttribute("aria-current");
  });
  $("view-title").textContent = $(`view-${view}`).dataset.title;
  document.title = `Compte · ${$(`view-${view}`).dataset.title}`;
  setMenu(false);
}
document.querySelectorAll(".sidebar nav button").forEach((b) =>
  b.addEventListener("click", () => { location.hash = `#/${b.dataset.view}`; }));
window.addEventListener("hashchange", showView);

// ---------- tabs (dashboard) ----------
const tabs = [...document.querySelectorAll("[role=tab]")];
function selectTab(tab, focus = false) {
  tabs.forEach((t) => {
    const on = t === tab;
    t.setAttribute("aria-selected", String(on));
    t.tabIndex = on ? 0 : -1;
    $(t.getAttribute("aria-controls")).hidden = !on;
  });
  if (focus) tab.focus();
}
tabs.forEach((t, i) => {
  t.addEventListener("click", () => selectTab(t));
  t.addEventListener("keydown", (e) => {
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (next !== undefined) { e.preventDefault(); selectTab(tabs[(next + tabs.length) % tabs.length], true); }
  });
});

// ---------- colors ----------
function applyColors(list) {
  state.colors = list;
  // CSSOM property writes are allowed under our CSP (inline style attributes are not).
  for (const c of list) document.documentElement.style.setProperty(`--c-${c.kind}`, c.color);
}

async function loadColors() {
  applyColors(await api("GET", "/api/colors"));
  $("legend").innerHTML =
    state.colors.map((c) => `<li>${dot(c.kind)} ${TYPE_LABEL[c.kind]}</li>`).join("") +
    `<li>${dot("payment")} realizado</li><li>${dot("payment", "scheduled")} programado</li>`;
  $("color-list").innerHTML = state.colors.map((c) => li(
    `<span class="lead">${dot(c.kind)} ${TYPE_LABEL[c.kind]}</span>`,
    `<input type="color" value="${esc(c.color)}" data-color-kind="${esc(c.kind)}" aria-label="Color de ${TYPE_LABEL[c.kind]}">`,
  )).join("");
}

$("color-list").addEventListener("change", async (ev) => {
  const input = ev.target.closest("[data-color-kind]");
  if (!input) return;
  try {
    await api("PUT", `/api/colors/${input.dataset.colorKind}`, { color: input.value });
    await loadColors();
    toast("Color guardado");
  } catch (e) {
    toast(e.message, true);
  }
});

// ---------- data loaders ----------
function fillSelects(cls, rows, label, optional) {
  document.querySelectorAll(`select.${cls}`).forEach((sel) => {
    const prev = sel.value;
    const none = optional ? '<option value="">— ninguna —</option>' : "";
    sel.innerHTML = none + rows.map((r) => `<option value="${r.id}">${label(r)}</option>`).join("");
    if (prev) sel.value = prev;
  });
}

const plural = (n, one, many) => `${n} ${n === 1 ? one : many}`;

async function loadCurrencies() {
  const list = await api("GET", "/api/currencies");
  state.currencies = new Map(list.map((c) => [c.code, c]));
  document.querySelectorAll("select.currencies").forEach((sel) => {
    const prev = sel.value;
    sel.innerHTML = list.map((c) => `<option value="${esc(c.code)}">${esc(c.code)} – ${esc(c.name)}</option>`).join("");
    if (prev && state.currencies.has(prev)) sel.value = prev;
  });
  // "billing currency" pickers: empty = the account's own currency
  document.querySelectorAll("select.currencies-optional").forEach((sel) => {
    const prev = sel.value;
    sel.innerHTML = `<option value="">— la de la cuenta —</option>` +
      list.map((c) => `<option value="${esc(c.code)}">${esc(c.code)} – ${esc(c.name)}</option>`).join("");
    if (prev && state.currencies.has(prev)) sel.value = prev;
  });
  $("currency-list").innerHTML = list.length ? list.map((c) => {
    const usage = [
      plural(c.accounts, "cuenta", "cuentas"),
      plural(c.scheduled, "pago programado", "pagos programados"),
      plural(c.transactions, "movimiento", "movimientos"),
      plural(c.budgets, "presupuesto", "presupuestos"),
      plural(c.charges, "cobro en esta moneda", "cobros en esta moneda"),
    ].join(" · ");
    return li(
      `<strong>${esc(c.code)}</strong> ${esc(c.name)} <span class="muted">· ${c.minor_unit} decimales<br>${usage}</span>`,
      `<span class="actions">
        <button type="button" class="secondary" data-edit-currency="${esc(c.code)}" aria-label="Editar ${esc(c.code)}">✎</button>
        <button type="button" class="danger" data-del-currency="${esc(c.code)}" aria-label="Eliminar ${esc(c.code)}">×</button>
      </span>`);
  }).join("") : empty;
}

async function loadSettings() {
  const s = await api("GET", "/api/settings");
  state.displayCurrency = s.display_currency;
  $("form-settings").elements.display_currency.value = s.display_currency;
  $("form-auto-rates").elements.auto_rates_banguat.checked = s.auto_rates_banguat;
  $("form-auto-rates").elements.auto_rates_ecb.checked = s.auto_rates_ecb;
  document.querySelectorAll(".display-cur-label").forEach((el) => (el.textContent = s.display_currency));
  document.querySelectorAll(".convert-toggle").forEach((el) => (el.checked = state.showConverted));
  applyDefaultCurrencies();
}

// Amount in the currency it was created in, or converted when the toggle is on and a rate path exists.
// `display` is the server's conversion ({currency, minor, via}), absent when same currency or no rate.
function amt(minor, cur, display, cls = "amount") {
  const native = fmt(minor, cur);
  if (!state.showConverted || cur === state.displayCurrency) return `<span class="${cls}">${native}</span>`;
  if (!display) return `<span class="${cls}">${native}</span> <span class="muted">sin tipo de cambio</span>`;
  const via = display.via ? `, vía ${esc(display.via)}` : "";
  return `<span class="${cls}">≈ ${fmt(display.minor, display.currency)}</span> <span class="muted">(${native}${via})</span>`;
}

document.querySelectorAll(".convert-toggle").forEach((box) => box.addEventListener("change", () => {
  state.showConverted = box.checked;
  localStorage.setItem("compte.showConverted", box.checked ? "1" : "0");
  document.querySelectorAll(".convert-toggle").forEach((el) => (el.checked = box.checked));
  refresh();
}));

async function loadRates() {
  state.rates = await api("GET", "/api/exchange-rates");
  const seen = new Set();
  $("rate-list").innerHTML = state.rates.length ? state.rates.map((r) => {
    const key = `${r.from}>${r.to}`;
    const current = !seen.has(key); // list is newest first
    seen.add(key);
    const src = { banguat: "Banguat", ecb: "BCE" }[r.source] ?? "manual";
    return li(
      `<strong>${esc(r.from)} → ${esc(r.to)}</strong> ${esc(r.rate)} <span class="muted">· ${src} · ${esc(r.rate_date)}${current ? " · vigente" : ""}</span>`,
      `<button type="button" class="danger" data-del-rate="${r.id}" aria-label="Eliminar tipo de cambio ${esc(r.from)} a ${esc(r.to)}">×</button>`);
  }).join("") : '<li class="muted">Sin tipos de cambio guardados</li>';
  syncRate();
  syncCharge();
  syncScheduledCurrency();
}

async function loadCategories() {
  const rows = await api("GET", "/api/categories");
  state.categories = new Map(rows.map((c) => [c.id, c]));
  fillSelects("category-select", rows, (c) => esc(c.name), true);
  $("categories").innerHTML = rows.length
    ? rows.map((c) => li(esc(c.name),
        `<span class="actions">
          <button type="button" class="secondary" data-edit-category="${c.id}" aria-label="Editar ${esc(c.name)}">✎</button>
          <button type="button" class="danger" data-del-category="${c.id}" aria-label="Eliminar ${esc(c.name)}">×</button>
        </span>`)).join("")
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
        // converted view uses the display currency for all three figures; the original stays in parentheses
        const conv = state.showConverted && b.display;
        const show = (minor, dispMinor) => conv ? fmt(dispMinor, b.display.currency) : fmt(minor, b.currency_code);
        const left = b.over
          ? `<span class="neg">excedido por ${show(-b.remaining_minor, -(b.display?.remaining_minor ?? 0))}</span>`
          : `<span class="muted">quedan ${show(b.remaining_minor, b.display?.remaining_minor ?? 0)}</span>`;
        const note = conv
          ? ` <span class="muted">(${fmt(b.spent_minor, b.currency_code)} / ${fmt(b.limit_minor, b.currency_code)}${b.display.via ? `, vía ${esc(b.display.via)}` : ""})</span>`
          : (state.showConverted && b.currency_code !== state.displayCurrency ? ` <span class="muted">sin tipo de cambio</span>` : "");
        return `<li class="stack">
          <div class="row"><span>${esc(b.name)} <span class="muted">${cat} · ${esc(b.period_start)} → ${esc(b.period_end)}</span></span>
            <span class="actions">
              <button type="button" class="secondary" data-edit-budget="${b.id}" aria-label="Editar ${esc(b.name)}">✎</button>
              <button type="button" class="danger" data-del-budget="${b.id}" aria-label="Eliminar ${esc(b.name)}">×</button>
            </span></div>
          <progress class="${b.over ? "over" : ""}" max="100" value="${pct}"></progress>
          <div class="row"><span><span class="amount">${show(b.spent_minor, b.display?.spent_minor ?? 0)} / ${show(b.limit_minor, b.display?.limit_minor ?? 0)}</span>${note}</span>${left}</div>
        </li>`;
      }).join("")
    : empty;
}

const editBtn = (attr, id, name) =>
  `<button type="button" class="secondary" ${attr}="${id}" aria-label="Editar ${esc(name)}">✎</button>`;
const delBtn = (attr, id, name) =>
  `<button type="button" class="danger" ${attr}="${id}" aria-label="Eliminar ${esc(name)}">×</button>`;

async function loadAccounts() {
  // All accounts (incl. archived) so old movements still resolve names; selects use active ones only.
  const all = await api("GET", "/api/accounts?all=1");
  const active = all.filter((a) => !a.archived);
  const archived = all.filter((a) => a.archived);
  state.accounts = new Map(all.map((a) => [a.id, a]));
  const bal = (a) => `<span class="amount ${a.balance_minor < 0 ? "neg" : ""}">${fmt(a.balance_minor, a.currency_code)}</span>`;
  const name = (a) => `${esc(a.name)} <span class="muted">· ${esc(a.currency_code)}</span>`;

  const sum = await api("GET", "/api/summary");
  const conv = new Map(sum.accounts.map((r) => [r.id, r]));
  // native balance, plus the converted amount when the currency differs from the display one
  const dashBal = (a) => {
    const r = conv.get(a.id);
    if (a.currency_code === sum.currency || !r) return bal(a);
    const c = r.converted_minor === null
      ? `<span class="muted">sin tipo de cambio</span>`
      : `<span class="muted">≈ ${fmt(r.converted_minor, sum.currency)}${r.via ? ` (vía ${esc(r.via)})` : ""}</span>`;
    return `${bal(a)} ${c}`;
  };
  $("dash-total").innerHTML = active.length
    ? `<span class="muted">Total en ${esc(sum.currency)}</span> <span class="amount ${sum.total_minor < 0 ? "neg" : ""}">${fmt(sum.total_minor, sum.currency)}</span>`
    : "";
  $("dash-total-note").textContent = sum.missing.length
    ? `No incluye cuentas en ${sum.missing.join(", ")}: falta un tipo de cambio hacia ${sum.currency}.`
    : "";
  $("dash-accounts").innerHTML = active.length ? active.map((a) => li(name(a), dashBal(a))).join("") : empty;
  $("accounts").innerHTML =
    (active.length
      ? active.map((a) => li(name(a),
          `<span class="actions">${bal(a)}${editBtn("data-edit-account", a.id, a.name)}${delBtn("data-del-account", a.id, a.name)}</span>`)).join("")
      : empty) +
    (archived.length
      ? `<li class="muted"><span>Archivadas</span><span></span></li>` +
        archived.map((a) => li(`<span class="muted">${name(a)}</span>`,
          `<span class="actions">${bal(a)}<button type="button" class="secondary" data-restore-account="${a.id}">Restaurar</button></span>`)).join("")
      : "");
  fillSelects("account-select", active, (a) => `${esc(a.name)} (${esc(a.currency_code)})`, false);
  // export picker: every account (archived too), "" = all
  document.querySelectorAll("select.account-select-all").forEach((sel) => {
    const prev = sel.value;
    sel.innerHTML = `<option value="">— todas —</option>` +
      all.map((a) => `<option value="${a.id}">${esc(a.name)} (${esc(a.currency_code)})${a.archived ? " · archivada" : ""}</option>`).join("");
    if (prev) sel.value = prev;
  });
}

async function loadScheduled() {
  const rows = await api("GET", "/api/scheduled-payments");
  state.scheduled = new Map(rows.map((p) => [p.id, p]));
  $("scheduled").innerHTML = rows.length
    ? rows.map((p) => {
        const overdue = p.next_due_on < todayStr();
        // billed in another currency than the account's: say which account pays it
        const billed = p.currency_code !== p.account_currency ? ` · se descuenta de ${esc(state.accounts.get(p.account_id)?.name ?? "")} (${esc(p.account_currency)})` : "";
        return li(
          `<span class="lead">${dot("payment", overdue ? "overdue" : "scheduled")} ${esc(p.name)}</span>
           <span class="muted">· vence ${esc(p.next_due_on)} · ${esc(p.frequency)}${billed}</span>`,
          `<span class="actions">${amt(p.amount_minor, p.currency_code, p.display)}
           <button type="button" class="secondary" data-apply="${p.id}">Aplicar</button>
           ${editBtn("data-edit-scheduled", p.id, p.name)}${delBtn("data-del-scheduled", p.id, p.name)}</span>`);
      }).join("")
    : empty;
}

async function loadReminders() {
  const rows = await api("GET", "/api/reminders");
  $("reminders-card").hidden = rows.length === 0;
  $("reminders").innerHTML = rows.map((r) => li(esc(r.name),
    `<span class="muted">vence ${esc(r.due_on)}</span> ${amt(r.amount_minor, r.currency_code, r.display)}`)).join("");
}

// Movements list: the selected calendar day, or the latest ones.
async function loadPayments() {
  const sel = state.selectedDate;
  $("tx-title").textContent = sel ? `Movimientos del ${sel}` : "Últimos movimientos";
  const txs = await api("GET", sel ? `/api/transactions?from=${sel}&to=${sel}` : "/api/transactions?limit=20");

  // Scheduled occurrences due that day (Aplicar only for the next occurrence of each payment).
  const due = sel ? state.events.filter((e) => e.date === sel && e.scheduled_payment_id) : [];
  const dueHtml = due.map((e) => {
    const next = state.scheduled.get(e.scheduled_payment_id)?.next_due_on === e.date;
    return li(
      `<span class="lead">${dot("payment", e.status)} <span class="item-title">${esc(e.title)}</span></span>
       <span class="muted">· ${e.status === "overdue" ? "vencido" : "programado"}</span>`,
      `<span class="actions">${amt(e.amount_minor, e.currency_code, e.display)}
       ${next ? `<button type="button" class="secondary" data-apply="${e.scheduled_payment_id}">Aplicar</button>` : ""}</span>`);
  });

  const doneHtml = txs.map((t) => {
    const a = state.accounts.get(t.account_id);
    const cur = a?.currency_code ?? "USD";
    const incoming = t.kind === "income";
    const dir = t.type === "transfer" ? (incoming ? " (entra)" : " (sale)") : "";
    // billed in another currency: keep the original amount visible next to the account-currency one
    const billed = t.charged_currency ? ` · cobrado ${fmt(t.charged_minor, t.charged_currency)}` : "";
    return li(
      `<span class="lead">${dot(t.type)} <span class="item-title">${esc(t.description || TYPE_LABEL[t.type])}</span></span>
       <span class="muted">· ${esc(a?.name ?? "?")}${dir} · ${esc(t.occurred_on)}${billed}</span>`,
      `<span class="actions"><span class="amount ${incoming ? "pos" : "neg"}">${incoming ? "+" : "−"}${fmt(t.amount_minor, cur)}</span>
       ${editBtn("data-edit-tx", t.id, t.description || TYPE_LABEL[t.type])}${delBtn("data-del-tx", t.id, t.description || TYPE_LABEL[t.type])}</span>`);
  });
  state.txs = new Map(txs.map((t) => [t.id, t]));

  const all = [...dueHtml, ...doneHtml];
  $("transactions").innerHTML = all.length ? all.join("") : '<li class="muted">Sin movimientos</li>';
}

// ---------- calendar ----------
const calendar = new Calendar($("calendar"), {
  onSelect: (date) => { state.selectedDate = date; loadPayments().catch((e) => toast(e.message, true)); },
  onMonth: () => loadCalendar().catch((e) => toast(e.message, true)),
});

// Income and expenses of the month shown in the calendar: converted, or per original currency.
async function loadTotals() {
  const { from, to } = calendar.range;
  const t = await api("GET", `/api/totals?from=${from}&to=${to}`);
  const row = (label, cur, inc, exp) =>
    li(`<span class="lead">${label}</span>`,
       `<span class="amount">${fmt(inc, cur)}</span> <span class="muted">/</span> <span class="amount neg">${fmt(exp, cur)}</span>`);
  const flows = t.by_currency.filter((f) => f.income_minor || f.expense_minor);
  const converted = state.showConverted;
  let html = "";
  if (!flows.length) {
    html = `<li class="muted">Sin movimientos este mes.</li>`;
  } else if (converted) {
    html = li(`<span class="lead">Ingresos</span>`, `<span class="amount">${fmt(t.income_minor, t.currency)}</span>`) +
      li(`<span class="lead">Gastos</span>`, `<span class="amount neg">${fmt(t.expense_minor, t.currency)}</span>`) +
      li(`<span class="lead">Balance</span>`, `<span class="amount ${t.net_minor < 0 ? "neg" : ""}">${fmt(t.net_minor, t.currency)}</span>`);
  } else {
    html = flows.map((f) => row(esc(f.currency_code) + ` <span class="muted">ingresos / gastos</span>`, f.currency_code, f.income_minor, f.expense_minor)).join("");
  }
  $("dash-month").innerHTML = html;
  $("dash-month-note").textContent = converted && t.missing.length
    ? `No incluye ${t.missing.join(", ")}: falta un tipo de cambio hacia ${t.currency}.`
    : "";
}

// Spending by category for the calendar's month: bars in the display currency, or the original amounts.
async function loadSpending() {
  const { from, to } = calendar.range;
  const sp = await api("GET", `/api/spending?from=${from}&to=${to}`);
  const name = (c) => (c.category_id === null ? "Sin categoría" : esc(c.name));
  let html;
  if (!sp.categories.length) {
    html = `<li class="muted">Sin gastos este mes.</li>`;
  } else if (state.showConverted) {
    const max = Math.max(...sp.categories.map((c) => c.minor), 1);
    html = sp.categories.map((c) => {
      const pct = sp.total_minor > 0 ? Math.round((c.minor / sp.total_minor) * 100) : 0;
      return `<li class="bar-row"><span>${name(c)} <span class="muted">· ${pct}%</span></span>
        <span class="amount">${fmt(c.minor, sp.currency)}</span>
        <progress max="${max}" value="${Math.max(c.minor, 0)}" aria-label="${name(c)}: ${pct}%"></progress></li>`;
    }).join("");
  } else {
    html = sp.categories.map((c) => li(name(c),
      c.by_currency.map((x) => `<span class="amount">${fmt(x.minor, x.currency_code)}</span>`).join(" + "))).join("");
  }
  $("dash-spending").innerHTML = html;
  $("dash-spending-note").textContent = state.showConverted && sp.missing.length
    ? `No incluye ${sp.missing.join(", ")}: falta un tipo de cambio hacia ${sp.currency}.`
    : "";
}

async function loadCalendar() {
  const { from, to } = calendar.range;
  state.events = await api("GET", `/api/calendar?from=${from}&to=${to}`);
  calendar.setEvents(state.events);
  await Promise.all([loadTotals(), loadSpending()]);
  if (state.selectedDate) await loadPayments(); // the day list depends on the loaded events
}

async function refresh() {
  try {
    await loadCurrencies(); // first: amounts below format with each currency's decimals
    await loadSettings();
    await Promise.all([loadAccounts(), loadCategories(), loadBudgets()]);
    await Promise.all([loadScheduled(), loadReminders(), loadRates()]);
    await loadCalendar();
    await loadPayments();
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

// Amount in minor units of `currency` (default: the account's own currency).
function amountFor(accountId, text, currency) {
  const cur = currency || state.accounts.get(Number(accountId))?.currency_code;
  const v = toMinor(text, decimals(cur));
  if (v === null || v <= 0) throw new Error("Monto inválido");
  return v;
}

// ---- billing currency (charged in another currency than the account's) ----
const accCurrencyOf = (id) => state.accounts.get(Number(id))?.currency_code;
const storedRate = (a, b) => state.rates.find((r) => (r.from === a && r.to === b) || (r.from === b && r.to === a));

function chargeHint(accountCur, billedCur, rateTyped) {
  if (!billedCur || billedCur === accountCur) return "";
  const stored = storedRate(billedCur, accountCur);
  if (rateTyped) return `Se descontará de la cuenta (${accountCur}) convertido con el tipo escrito.`;
  return stored
    ? `Se descontará de la cuenta (${accountCur}) convertido con el último tipo guardado: 1 ${stored.from} = ${stored.rate} ${stored.to} (${stored.rate_date}).`
    : `No hay un tipo guardado ${billedCur} ↔ ${accountCur}: escríbelo o guárdalo en Cuentas y monedas.`;
}

function syncCharge() {
  const f = $("form-tx").elements;
  const accCur = accCurrencyOf(f.account_id.value);
  const billed = f.charged_currency.value;
  const cross = !!billed && !!accCur && billed !== accCur && $("tx-type").value !== "transfer";
  $("charge-rate-label").hidden = !cross;
  $("charge-rate-pair").textContent = cross ? `(1 ${billed} = ? ${accCur})` : "";
  const orig = state.editing.transaction && state.txs.get(state.editing.transaction);
  const keep = orig?.charged_currency && !billed
    ? `Cobrado originalmente ${fmt(orig.charged_minor, orig.charged_currency)}. Si cambias el monto se pierde ese dato; elige una moneda para volver a convertir.` : "";
  $("charge-hint").textContent = keep || chargeHint(accCur, billed, f.charge_rate.value.trim());
}
$("tx-charged").addEventListener("change", syncCharge);
$("form-tx").elements.charge_rate.addEventListener("input", syncCharge);
$("form-tx").elements.account_id.addEventListener("change", syncCharge);

function syncScheduledCurrency() {
  const f = $("form-scheduled").elements;
  $("sch-currency-hint").textContent = chargeHint(accCurrencyOf(f.account_id.value), f.currency_code.value, "")
    .replace("Se descontará de la cuenta", "Al aplicarlo se descontará de la cuenta");
}
// New accounts, budgets and scheduled payments start in the display currency. Once the user
// picks another one it is left alone (until the form is reset); edit mode never touches it.
const DEFAULT_CURRENCY_FORMS = { "form-account": "account", "form-budget": "budget", "form-scheduled": "scheduled" };
function applyDefaultCurrencies() {
  if (state.currencies.has(state.displayCurrency)) {
    for (const [id, kind] of Object.entries(DEFAULT_CURRENCY_FORMS)) {
      const sel = $(id).elements.currency_code;
      if (state.editing[kind] === null && !sel.dataset.touched) sel.value = state.displayCurrency;
    }
  }
  syncScheduledCurrency();
}
for (const id of Object.keys(DEFAULT_CURRENCY_FORMS)) {
  const form = $(id);
  form.elements.currency_code.addEventListener("change", (ev) => { ev.target.dataset.touched = "1"; });
  form.addEventListener("reset", () => {
    delete form.elements.currency_code.dataset.touched;
    setTimeout(applyDefaultCurrencies); // after the reset has restored the field
  });
}
$("sch-currency").addEventListener("change", syncScheduledCurrency);
$("form-scheduled").elements.account_id.addEventListener("change", syncScheduledCurrency);

onSubmit("form-account", async (f) => {
  const opening = toMinor(f.opening || "0", decimals(f.currency_code));
  if (opening === null) throw new Error("Saldo inicial inválido");
  const id = state.editing.account;
  await api(id ? "PUT" : "POST", id ? `/api/accounts/${id}` : "/api/accounts", {
    name: f.name.trim(), kind: f.kind, currency_code: f.currency_code, opening_minor: opening,
    archived: false, // only active accounts can be edited here
  });
  setEditMode("account", null);
  toast(id ? "Cuenta actualizada" : "Cuenta creada");
});

// Transfer vs. regular movement: toggle which fields apply.
function syncTxType() {
  const transfer = $("tx-type").value === "transfer";
  document.querySelectorAll("#form-tx .transfer-only").forEach((el) => (el.hidden = !transfer));
  document.querySelectorAll("#form-tx .tx-only").forEach((el) => (el.hidden = transfer));
  $("from-label").textContent = transfer ? "Cuenta origen" : "Cuenta";
  $("form-tx").elements.to_account_id.required = transfer;
  syncRate();
}
$("tx-type").addEventListener("change", syncTxType);
$("form-tx").addEventListener("reset", () => setTimeout(syncTxType));

// ---- cross-currency transfers: rate field, Banguat button, preview ----
function transferPair() {
  const f = $("form-tx").elements;
  return {
    from: state.accounts.get(Number(f.account_id.value))?.currency_code,
    to: state.accounts.get(Number(f.to_account_id.value))?.currency_code,
  };
}

function syncRate() {
  const f = $("form-tx").elements;
  const { from, to } = transferPair();
  const cross = $("tx-type").value === "transfer" && !state.editing.transaction && !!from && !!to && from !== to;
  document.querySelectorAll("#form-tx .rate-only").forEach((el) => (el.hidden = !cross));
  if (!cross) return;
  $("rate-pair").textContent = `(1 ${from} = ? ${to})`;
  $("btn-banguat").hidden = !((from === "USD" && to === "GTQ") || (from === "GTQ" && to === "USD"));

  const typed = f.rate.value.trim();
  const stored = state.rates.find((r) => (r.from === from && r.to === to) || (r.from === to && r.to === from));
  f.rate.required = !stored; // with a stored rate the field may stay empty
  let rate = null;
  let note;
  if (typed) {
    rate = Number(typed.replace(",", "."));
    note = f.rate_source.value === "banguat" ? "Tipo oficial del Banguat." : "Tipo escrito manualmente.";
  } else if (stored) {
    rate = stored.from === from ? Number(stored.rate) : 1 / Number(stored.rate);
    note = `Se usará el último tipo guardado: 1 ${stored.from} = ${stored.rate} ${stored.to} (${stored.source === "banguat" ? "Banguat" : "manual"}, ${stored.rate_date}).`;
  } else {
    note = "No hay un tipo guardado para este par: escríbelo o guárdalo en Cuentas y monedas.";
  }
  const amount = Number(f.amount.value.trim().replace(",", "."));
  // display-only estimate; the server does the exact integer conversion
  if (rate > 0 && amount > 0 && Number.isFinite(rate)) {
    note += ` Recibirás ≈ ${fmt(Math.round(amount * rate * 10 ** decimals(to)), to)}.`;
  }
  $("rate-hint").textContent = note;
}
for (const name of ["account_id", "to_account_id"]) $("form-tx").elements[name].addEventListener("change", syncRate);
$("form-tx").elements.amount.addEventListener("input", syncRate);
$("form-tx").elements.rate.addEventListener("input", () => {
  $("form-tx").elements.rate_source.value = "manual"; // typing overrides the Banguat label
  syncRate();
});

$("btn-banguat").addEventListener("click", async (ev) => {
  const btn = ev.currentTarget;
  btn.disabled = true;
  try {
    const r = await api("GET", "/api/exchange-rates/banguat"); // USD → GTQ
    const f = $("form-tx").elements;
    // GTQ → USD uses the reciprocal (8 decimals, trailing zeros trimmed)
    f.rate.value = transferPair().from === r.from ? r.rate : (1 / Number(r.rate)).toFixed(8).replace(/0+$/, "");
    f.rate_source.value = "banguat";
    syncRate();
    toast(`Banguat ${r.rate_date}: 1 ${r.from} = ${r.rate} ${r.to}`);
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

$("btn-banguat-save").addEventListener("click", async (ev) => {
  const btn = ev.currentTarget;
  btn.disabled = true;
  try {
    const r = await api("POST", "/api/exchange-rates/banguat", {});
    toast(`Banguat ${r.rate_date}: 1 ${r.from} = ${r.rate} ${r.to}`);
    await loadRates();
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

$("btn-ecb-save").addEventListener("click", async (ev) => {
  const btn = ev.currentTarget;
  btn.disabled = true;
  try {
    const saved = await api("POST", "/api/exchange-rates/ecb", {});
    toast(saved.length
      ? `BCE ${saved[0].rate_date}: ${saved.map((r) => `1 EUR = ${r.rate} ${r.to}`).join(", ")}`
      : "El BCE no publica tipos para tus monedas");
    await loadRates();
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

onSubmit("form-settings", async (f) => {
  await api("PUT", "/api/settings", { display_currency: f.display_currency });
  toast(`Los totales se mostrarán en ${f.display_currency}`);
});

onSubmit("form-auto-rates", async (f) => {
  // unchecked checkboxes are absent from FormData: send explicit booleans
  await api("PUT", "/api/settings", { auto_rates_banguat: "auto_rates_banguat" in f, auto_rates_ecb: "auto_rates_ecb" in f });
  toast("Preferencia guardada");
});

onSubmit("form-rate", async (f) => {
  await api("POST", "/api/exchange-rates", {
    from: f.from, to: f.to, rate: f.rate.trim().replace(",", "."), rate_date: f.rate_date || undefined,
  });
  toast("Tipo de cambio guardado");
});

onSubmit("form-tx", async (f) => {
  const editId = state.editing.transaction;
  if (editId) return saveTransactionEdit(editId, f);
  // Billed in another currency: the typed amount is in that currency; the server converts.
  const charge = f.type !== "transfer" && f.charged_currency
    ? { charged_currency: f.charged_currency, charged_minor: amountFor(f.account_id, f.amount, f.charged_currency),
        rate: f.charge_rate?.trim().replace(",", ".") || undefined }
    : null;
  const amount_minor = charge ? undefined : amountFor(f.account_id, f.amount);
  if (f.type === "transfer") {
    const rate = f.rate?.trim().replace(",", ".");
    const t = await api("POST", "/api/transfers", {
      from_account_id: Number(f.account_id), to_account_id: Number(f.to_account_id),
      amount_minor, description: f.description.trim(), occurred_on: f.occurred_on || undefined,
      rate: rate || undefined, rate_source: rate ? f.rate_source : undefined,
    });
    const toCur = state.accounts.get(Number(f.to_account_id))?.currency_code;
    toast(t.rate ? `Transferencia registrada: recibe ${fmt(t.to_amount_minor, toCur)} (tipo ${t.rate})` : "Transferencia registrada");
    return;
  }
  await api("POST", "/api/transactions", {
    account_id: Number(f.account_id), kind: f.type, amount_minor, ...charge,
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
  toast("Movimiento registrado");
});

onSubmit("form-scheduled", async (f) => {
  const id = state.editing.scheduled;
  await api(id ? "PUT" : "POST", id ? `/api/scheduled-payments/${id}` : "/api/scheduled-payments", {
    name: f.name.trim(), account_id: Number(f.account_id),
    amount_minor: amountFor(f.account_id, f.amount, f.currency_code), // typed in the billing currency
    currency_code: f.currency_code || undefined,
    frequency: f.frequency, next_due_on: f.next_due_on,
    remind_days_before: Number(f.remind_days_before),
  });
  setEditMode("scheduled", null);
  toast(id ? "Pago programado actualizado" : "Pago programado");
});

// Editing a movement. Transfer legs are edited as a pair: only amount, date and description.
async function saveTransactionEdit(id, f) {
  const orig = state.txs.get(id);
  if (!orig) throw new Error("El movimiento ya no está en la lista");
  const isTransfer = orig.type === "transfer";
  const accountId = isTransfer ? orig.account_id : Number(f.account_id); // disabled fields aren't in FormData
  const rebill = !isTransfer && f.charged_currency; // re-convert from a billed amount in another currency
  const body = {
    account_id: accountId, kind: isTransfer ? orig.kind : f.type,
    description: f.description.trim(), occurred_on: f.occurred_on || undefined,
  };
  if (rebill) {
    body.charged_currency = f.charged_currency;
    body.charged_minor = amountFor(accountId, f.amount, f.charged_currency);
    body.rate = f.charge_rate?.trim().replace(",", ".") || undefined;
  } else {
    body.amount_minor = amountFor(accountId, f.amount);
  }
  if (!isTransfer) {
    body.category_id = f.category_id ? Number(f.category_id) : undefined;
    body.budget_id = f.budget_id ? Number(f.budget_id) : undefined;
  }
  await api("PUT", `/api/transactions/${id}`, body);
  setEditMode("transaction", null);
  toast("Movimiento actualizado");
}

onSubmit("form-password", async (f) => {
  if (f.new_password !== f.confirm_password) throw new Error("Las contraseñas nuevas no coinciden");
  await api("POST", "/api/password", { current_password: f.current_password, new_password: f.new_password });
  toast("Contraseña actualizada");
});

// ---- edit mode: the create form is reused to edit (PUT instead of POST) ----
const EDIT_UI = {
  category: { form: "form-category", create: "Crear categoría", save: "Guardar categoría" },
  budget: { form: "form-budget", create: "Crear presupuesto", save: "Guardar presupuesto" },
  account: { form: "form-account", create: "Crear cuenta", save: "Guardar cuenta" },
  transaction: { form: "form-tx", create: "Registrar", save: "Guardar movimiento" },
  scheduled: { form: "form-scheduled", create: "Programar", save: "Guardar pago" },
  currency: { form: "form-currency", create: "Crear moneda", save: "Guardar moneda" },
};

// While editing a transfer leg, accounts and type can't change.
function lockTransferFields(locked) {
  const f = $("form-tx").elements;
  for (const n of ["type", "account_id", "to_account_id"]) f[n].disabled = locked;
}

function setEditMode(kind, id) {
  state.editing[kind] = id;
  const ui = EDIT_UI[kind];
  const form = $(ui.form);
  form.querySelector("button[type=submit]").textContent = id ? ui.save : ui.create;
  form.querySelector("[data-cancel-edit]").hidden = !id;
  if (!id) {
    form.reset();
    if (kind === "transaction") lockTransferFields(false);
  }
  if (kind === "transaction") { syncRate(); syncCharge(); } // rate fields only apply when creating
  if (kind === "scheduled") syncScheduledCurrency();
  if (kind === "currency") { // code is the key: fixed once created; decimals unlocked again on reset
    form.elements.code.readOnly = !!id;
    if (!id) form.elements.minor_unit.disabled = false;
  }
}

function startEdit(kind, values) {
  const form = $(EDIT_UI[kind].form);
  for (const [name, value] of Object.entries(values)) if (form.elements[name]) form.elements[name].value = value;
  setEditMode(kind, values.id);
  form.closest("details").open = true;
  (form.elements.name ?? form.elements.amount)?.focus(); // movements have no "name" field
}

for (const kind of Object.keys(EDIT_UI)) {
  $(EDIT_UI[kind].form).querySelector("[data-cancel-edit]")
    .addEventListener("click", () => setEditMode(kind, null));
}

$("categories").addEventListener("click", (ev) => {
  const btn = ev.target.closest("[data-edit-category]");
  const c = btn && state.categories.get(Number(btn.dataset.editCategory));
  if (c) startEdit("category", { id: c.id, name: c.name });
});

$("budgets").addEventListener("click", (ev) => {
  const btn = ev.target.closest("[data-edit-budget]");
  const b = btn && state.budgets.get(Number(btn.dataset.editBudget));
  if (!b) return;
  startEdit("budget", {
    id: b.id, name: b.name, category_id: b.category_id ?? "", currency_code: b.currency_code,
    limit: minorToText(b.limit_minor, b.currency_code),
    period_start: b.period_start, period_end: b.period_end,
  });
});

// ---- start edit: accounts, movements, scheduled payments ----
$("accounts").addEventListener("click", (ev) => {
  const edit = ev.target.closest("[data-edit-account]");
  if (edit) {
    const a = state.accounts.get(Number(edit.dataset.editAccount));
    if (a) {
      startEdit("account", {
        id: a.id, name: a.name, kind: a.kind, currency_code: a.currency_code,
        opening: minorToText(a.opening_minor, a.currency_code),
      });
    }
  }
});

$("transactions").addEventListener("click", (ev) => {
  const btn = ev.target.closest("[data-edit-tx]");
  const t = btn && state.txs.get(Number(btn.dataset.editTx));
  if (!t) return;
  const cur = state.accounts.get(t.account_id)?.currency_code;
  const transfer = t.type === "transfer";
  startEdit("transaction", {
    id: t.id, type: t.type, account_id: t.account_id, amount: minorToText(t.amount_minor, cur),
    occurred_on: t.occurred_on, category_id: t.category_id ?? "", budget_id: t.budget_id ?? "",
    description: t.description,
  });
  syncTxType();
  lockTransferFields(transfer);
  syncCharge();
  $("tab-pay").click();
});

$("scheduled").addEventListener("click", (ev) => {
  const btn = ev.target.closest("[data-edit-scheduled]");
  const p = btn && state.scheduled.get(Number(btn.dataset.editScheduled));
  if (!p) return;
  startEdit("scheduled", {
    id: p.id, name: p.name, account_id: p.account_id, amount: minorToText(p.amount_minor, p.currency_code),
    currency_code: p.currency_code === p.account_currency ? "" : p.currency_code,
    frequency: p.frequency, next_due_on: p.next_due_on, remind_days_before: p.remind_days_before,
  });
  syncScheduledCurrency();
});

$("currency-list").addEventListener("click", (ev) => {
  const btn = ev.target.closest("[data-edit-currency]");
  const c = btn && state.currencies.get(btn.dataset.editCurrency);
  if (!c) return;
  startEdit("currency", { id: c.code, code: c.code, name: c.name, minor_unit: c.minor_unit });
  // decimals are locked by the API while accounts or budgets use the currency
  $("form-currency").elements.minor_unit.disabled = c.accounts + c.budgets + c.charges > 0;
});

onSubmit("form-currency", async (f) => {
  const code = state.editing.currency;
  // a disabled (locked) select is absent from FormData: keep the stored decimals
  const unit = f.minor_unit ?? state.currencies.get(code)?.minor_unit;
  const body = { name: f.name.trim(), minor_unit: Number(unit) };
  if (code) await api("PUT", `/api/currencies/${encodeURIComponent(code)}`, body);
  else await api("POST", "/api/currencies", { ...body, code: f.code.trim().toUpperCase() });
  setEditMode("currency", null);
  toast(code ? "Moneda actualizada" : "Moneda creada");
});

onSubmit("form-category", async (f) => {
  const id = state.editing.category;
  await api(id ? "PUT" : "POST", id ? `/api/categories/${id}` : "/api/categories", { name: f.name.trim() });
  setEditMode("category", null);
  toast(id ? "Categoría actualizada" : "Categoría creada");
});

onSubmit("form-budget", async (f) => {
  const limit = toMinor(f.limit, decimals(f.currency_code));
  if (limit === null || limit < 0) throw new Error("Límite inválido");
  const id = state.editing.budget;
  await api(id ? "PUT" : "POST", id ? `/api/budgets/${id}` : "/api/budgets", {
    name: f.name.trim(), currency_code: f.currency_code, limit_minor: limit,
    category_id: f.category_id ? Number(f.category_id) : undefined,
    period_start: f.period_start, period_end: f.period_end,
  });
  setEditMode("budget", null);
  toast(id ? "Presupuesto actualizado" : "Presupuesto creado");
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
onDelete("transactions", "data-del-tx", "/api/transactions", "Movimiento eliminado",
  "¿Eliminar este movimiento? Si es una transferencia se eliminan ambos lados; si vino de un pago programado, el vencimiento se revierte.");
onDelete("scheduled", "data-del-scheduled", "/api/scheduled-payments", "Pago programado eliminado",
  "¿Eliminar este pago programado? Los pagos ya aplicados se conservan.");
onDelete("rate-list", "data-del-rate", "/api/exchange-rates", "Tipo de cambio eliminado", "¿Eliminar este tipo de cambio?");
onDelete("currency-list", "data-del-currency", "/api/currencies", "Moneda eliminada",
  "¿Eliminar esta moneda? Solo es posible si ninguna cuenta, presupuesto, pago ni movimiento la usa.");
onDelete("categories", "data-del-category", "/api/categories", "Categoría eliminada", "¿Eliminar esta categoría?");

// Accounts: delete when unused; if it has history the API answers 409 and we offer to archive.
async function putAccount(a, archived) {
  await api("PUT", `/api/accounts/${a.id}`, {
    name: a.name, kind: a.kind, currency_code: a.currency_code, opening_minor: a.opening_minor, archived,
  });
}
$("accounts").addEventListener("click", async (ev) => {
  const del = ev.target.closest("[data-del-account]");
  const restore = ev.target.closest("[data-restore-account]");
  const btn = del || restore;
  if (!btn) return;
  const a = state.accounts.get(Number(btn.dataset.delAccount || btn.dataset.restoreAccount));
  if (!a) return;
  try {
    if (restore) {
      await putAccount(a, false);
      toast("Cuenta restaurada");
    } else {
      if (!confirm(`¿Eliminar la cuenta "${a.name}"?`)) return;
      try {
        await api("DELETE", `/api/accounts/${a.id}`, {});
        toast("Cuenta eliminada");
      } catch (e) {
        if (!/archive it instead/.test(e.message)) throw e; // 409: has history
        if (!confirm(`"${a.name}" tiene movimientos o pagos programados y no puede eliminarse.\n¿Archivarla en su lugar? Podrás restaurarla.`)) return;
        await putAccount(a, true);
        toast("Cuenta archivada");
      }
    }
    await refresh();
  } catch (e) {
    toast(e.message, true);
  }
});
onDelete("budgets", "data-del-budget", "/api/budgets", "Presupuesto eliminado", "¿Eliminar este presupuesto? Sus transacciones se conservan sin presupuesto.");

// "Aplicar" buttons, both in the scheduled tab and in the day list
async function onApply(ev) {
  const btn = ev.target.closest("[data-apply]");
  if (!btn) return;
  btn.disabled = true;
  const url = `/api/scheduled-payments/${btn.dataset.apply}/apply`;
  try {
    try {
      await api("POST", url, {});
    } catch (e) {
      // Billed in another currency and no stored rate: ask for one and retry once.
      if (!/no exchange rate/.test(e.message)) throw e;
      const pair = e.message.match(/for (\w+) → (\w+)/);
      const rate = prompt(`No hay tipo de cambio guardado${pair ? ` (1 ${pair[1]} = ? ${pair[2]})` : ""}. Escríbelo para aplicar el pago:`);
      if (!rate) throw new Error("Pago no aplicado: falta el tipo de cambio");
      await api("POST", url, { rate: rate.trim().replace(",", "."), rate_source: "manual" });
    }
    toast("Pago aplicado");
    await refresh();
  } catch (e) {
    toast(e.message, true);
    btn.disabled = false;
  }
}
$("scheduled").addEventListener("click", onApply);
$("transactions").addEventListener("click", onApply);

// Default budget period: current month.
(() => {
  const now = new Date(), pad = (n) => String(n).padStart(2, "0");
  const y = now.getFullYear(), m = now.getMonth() + 1;
  const f = $("form-budget");
  f.elements.period_start.defaultValue = `${y}-${pad(m)}-01`;
  f.elements.period_end.defaultValue = `${y}-${pad(m)}-${pad(new Date(y, m, 0).getDate())}`;
  f.reset();
})();

// ---------- session ----------
$("logout").addEventListener("click", async () => {
  try {
    await api("POST", "/api/logout", {});
  } catch { /* already logged out */ }
  location.replace("/login.html");
});

// ---------- boot ----------
showView();
syncTxType();
api("GET", "/api/me")
  .then((u) => { $("user-email").textContent = u.email; })
  .then(loadColors)
  .then(refresh)
  .catch((e) => toast(e.message, true));
