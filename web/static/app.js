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
        showError(document.getElementById("page-error"), err.message);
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
      showError(document.getElementById("page-error"), err.message);
      button.disabled = false;
    }
  });
}

function initRunPanel(section) {
  const id = section.dataset.project;
  const kind = section.dataset.kind;
  const form = section.querySelector("form");
  const input = form.querySelector("input[name=command]");
  const runBtn = form.querySelector("[data-run]");
  const saveBtn = form.querySelector("[data-save-command]");
  const errorEl = form.querySelector(".form-error");
  const runningEl = section.querySelector("[data-console-running]");
  const elapsedEl = section.querySelector("[data-elapsed]");
  const others = () => section.querySelectorAll("[data-console-result], [data-console-empty]");
  let timer = null;

  const showRunning = (command) => {
    others().forEach((el) => (el.hidden = true));
    section.querySelector("[data-running-command]").textContent = command;
    runningEl.hidden = false;
    const start = Date.now();
    const tick = () => (elapsedEl.textContent = `${Math.floor((Date.now() - start) / 1000)}s elapsed`);
    tick();
    timer = setInterval(tick, 1000);
  };

  const saveCommand = async () => {
    const data = await apiRequest("PUT", `/api/projects/${id}/commands/${kind}`, { command: input.value });
    input.value = data.command;
    return data.command;
  };

  section.querySelectorAll("[data-use-command]").forEach((chip) => {
    chip.addEventListener("click", () => {
      input.value = chip.dataset.useCommand;
      input.focus();
    });
  });

  saveBtn.addEventListener("click", async () => {
    showError(errorEl, "");
    saveBtn.disabled = true;
    try {
      await saveCommand();
      saveBtn.textContent = "Saved";
      setTimeout(() => (saveBtn.textContent = "Save"), 1500);
    } catch (err) {
      showError(errorEl, err.message);
    } finally {
      saveBtn.disabled = false;
    }
  });

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showError(errorEl, "");
    const detected = input.dataset.detected;
    if (!input.value.trim() && !detected) { showError(errorEl, "Enter a command first."); input.focus(); return; }
    runBtn.disabled = saveBtn.disabled = input.disabled = true;
    try {
      // An empty field keeps using the detected command.
      const command = (await saveCommand()) || detected;
      showRunning(command);
      await apiRequest("POST", `/api/projects/${id}/runs/${kind}`);
      location.reload();
    } catch (err) {
      clearInterval(timer);
      runningEl.hidden = true;
      others().forEach((el) => (el.hidden = false));
      showError(errorEl, err.message);
      runBtn.disabled = saveBtn.disabled = input.disabled = false;
    }
  });

  // A run started elsewhere (another tab): wait for a newer result.
  if (section.dataset.running === "true") {
    showRunning(input.value || input.dataset.detected);
    const last = section.dataset.lastRun;
    const poll = async () => {
      try {
        const run = await apiRequest("GET", `/api/projects/${id}/runs/${kind}/latest`);
        if (String(run.id) !== last) return location.reload();
      } catch { /* no run stored yet */ }
      setTimeout(poll, 2000);
    };
    setTimeout(poll, 2000);
  }
}

document.addEventListener("DOMContentLoaded", () => {
  initAddForm();
  initRemoveButtons();
  initLanguages();
  document.querySelectorAll("[data-run-panel]").forEach(initRunPanel);
});
