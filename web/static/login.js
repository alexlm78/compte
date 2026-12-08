"use strict";

const form = document.getElementById("form-login");
const errorEl = document.getElementById("login-error");

form.addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const btn = form.querySelector("button[type=submit]");
  btn.disabled = true;
  errorEl.hidden = true;
  try {
    const res = await fetch("/api/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(Object.fromEntries(new FormData(form))),
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `Error ${res.status}`);
    location.replace("/");
  } catch (e) {
    errorEl.textContent = e.message;
    errorEl.hidden = false;
    form.elements.password.value = "";
    btn.disabled = false;
  }
});
