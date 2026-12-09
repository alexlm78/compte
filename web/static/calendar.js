// Month calendar widget. Shows colored dots for movements per day:
// filled dot = done, hollow dot = scheduled, hollow + dashed = overdue.
// Colors come from CSS variables (--c-<type>), so no inline styles are needed (CSP).

const MONTHS = ["enero", "febrero", "marzo", "abril", "mayo", "junio", "julio",
  "agosto", "septiembre", "octubre", "noviembre", "diciembre"];
const DOW = ["L", "M", "X", "J", "V", "S", "D"];
const TYPE_ORDER = ["payment", "expense", "income", "transfer"];

const pad = (n) => String(n).padStart(2, "0");
export const ymd = (y, m0, d) => `${y}-${pad(m0 + 1)}-${pad(d)}`;
export const todayStr = () => {
  const n = new Date();
  return ymd(n.getFullYear(), n.getMonth(), n.getDate());
};

export class Calendar {
  /**
   * @param {HTMLElement} root
   * @param {{onSelect:(date:string|null)=>void, onMonth:(from:string,to:string)=>void}} cb
   */
  constructor(root, cb) {
    this.root = root;
    this.cb = cb;
    const n = new Date();
    this.year = n.getFullYear();
    this.month = n.getMonth(); // 0-based
    this.selected = null;
    this.events = [];
    root.addEventListener("click", (ev) => this.#onClick(ev));
    this.render();
  }

  get range() {
    const last = new Date(this.year, this.month + 1, 0).getDate();
    return { from: ymd(this.year, this.month, 1), to: ymd(this.year, this.month, last) };
  }

  setEvents(events) {
    this.events = events;
    this.render();
  }

  #goto(year, month) {
    const d = new Date(year, month, 1);
    this.year = d.getFullYear();
    this.month = d.getMonth();
    this.selected = null;
    this.render();
    this.cb.onMonth(this.range.from, this.range.to);
    this.cb.onSelect(null);
  }

  #onClick(ev) {
    const nav = ev.target.closest("[data-cal-nav]");
    if (nav) {
      const k = nav.dataset.calNav;
      if (k === "today") {
        const n = new Date();
        this.#goto(n.getFullYear(), n.getMonth());
        this.selected = todayStr();
        this.render();
        this.cb.onSelect(this.selected);
      } else {
        this.#goto(this.year, this.month + (k === "next" ? 1 : -1));
      }
      return;
    }
    const day = ev.target.closest("[data-date]");
    if (day) {
      this.selected = this.selected === day.dataset.date ? null : day.dataset.date; // click again = clear
      this.render();
      this.cb.onSelect(this.selected);
    }
  }

  render() {
    const byDate = new Map();
    for (const e of this.events) {
      if (!byDate.has(e.date)) byDate.set(e.date, []);
      byDate.get(e.date).push(e);
    }
    const first = new Date(this.year, this.month, 1);
    const lead = (first.getDay() + 6) % 7; // Monday-first
    const days = new Date(this.year, this.month + 1, 0).getDate();
    const today = todayStr();

    let cells = "";
    for (let i = 0; i < lead; i++) cells += '<span class="cal-day blank" aria-hidden="true"></span>';
    for (let d = 1; d <= days; d++) {
      const date = ymd(this.year, this.month, d);
      const evs = byDate.get(date) ?? [];
      const seen = new Set();
      const dots = evs
        .map((e) => ({ k: `${e.type}/${e.status}`, e }))
        .filter(({ k }) => !seen.has(k) && seen.add(k))
        .sort((a, b) => TYPE_ORDER.indexOf(a.e.type) - TYPE_ORDER.indexOf(b.e.type))
        .slice(0, 4)
        .map(({ e }) => `<i class="dot k-${e.type}${e.status === "done" ? "" : " hollow"}${e.status === "overdue" ? " overdue" : ""}"></i>`)
        .join("");
      const cls = ["cal-day", date === today ? "today" : "", date === this.selected ? "selected" : ""].join(" ");
      const label = `${d} de ${MONTHS[this.month]}${evs.length ? `: ${evs.length} movimiento${evs.length > 1 ? "s" : ""}` : ""}`;
      cells += `<button type="button" class="${cls}" data-date="${date}" aria-label="${label}" aria-pressed="${date === this.selected}">
        <span class="num">${d}</span><span class="dots">${dots}</span></button>`;
    }

    this.root.innerHTML = `
      <div class="cal-head">
        <button type="button" class="secondary" data-cal-nav="prev" aria-label="Mes anterior">‹</button>
        <strong class="cal-title" aria-live="polite">${MONTHS[this.month]} ${this.year}</strong>
        <button type="button" class="secondary" data-cal-nav="next" aria-label="Mes siguiente">›</button>
      </div>
      <div class="cal-grid" role="group" aria-label="Calendario">
        ${DOW.map((d) => `<span class="cal-dow" aria-hidden="true">${d}</span>`).join("")}${cells}
      </div>
      <div class="cal-foot"><button type="button" class="secondary" data-cal-nav="today">Hoy</button></div>`;
  }
}
