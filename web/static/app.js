"use strict";

async function apiRequest(method, url, body) {
  const opts = { method, headers: { Accept: "application/json" } };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  let res;
  try {
    res = await fetch(url, opts);
  } catch {
    throw new Error("Cannot reach Heph. Is the server still running?");
  }
  if (res.status === 204) return null;
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error((data && data.error) || `Request failed (${res.status}).`);
  return data;
}

function showError(el, msg) {
  if (!el) return;
  el.textContent = msg;
  el.hidden = !msg;
}

function initAddForm() {
  const form = document.getElementById("add-project");
  if (!form) return;
  const input = form.querySelector("input[name=path]");
  const button = form.querySelector("button[type=submit]");
  const errorEl = form.querySelector(".form-error");
  if (location.hash === "#add") input.focus();

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const path = input.value.trim();
    if (!path) { showError(errorEl, "A directory path is required."); input.focus(); return; }
    showError(errorEl, "");
    button.disabled = true;
    try {
      const project = await apiRequest("POST", "/api/projects", { path });
      location.href = `/projects/${project.id}`;
    } catch (err) {
      showError(errorEl, err.message);
      button.disabled = false;
      input.focus();
    }
  });
}

function initRemoveButtons() {
  document.querySelectorAll("[data-remove-project]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const name = btn.dataset.name;
      if (!confirm(`Remove "${name}" from Heph?\n\nOnly the registration is removed. The directory and its files are not touched.`)) return;
      btn.disabled = true;
      try {
        await apiRequest("DELETE", `/api/projects/${btn.dataset.removeProject}`);
        location.href = "/projects";
      } catch (err) {
        showError(document.querySelector(".form-error"), err.message);
        btn.disabled = false;
      }
    });
  });
}

function initLanguages() {
  const section = document.getElementById("languages");
  if (!section) return;
  const id = section.dataset.project;
  const button = section.querySelector("[data-scan-languages]");

  const poll = () => {
    setTimeout(async () => {
      try {
        const data = await apiRequest("GET", `/api/projects/${id}/languages`);
        if (data.status === "running") poll();
        else location.reload();
      } catch {
        poll();
      }
    }, 1000);
  };

  if (section.dataset.running === "true") poll();

  button.addEventListener("click", async () => {
    button.disabled = true;
    try {
      await apiRequest("POST", `/api/projects/${id}/languages/scan`);
      location.reload();
    } catch (err) {
      showError(document.querySelector(".form-error"), err.message);
      button.disabled = false;
    }
  });
}

document.addEventListener("DOMContentLoaded", () => {
  initAddForm();
  initRemoveButtons();
  initLanguages();
});
