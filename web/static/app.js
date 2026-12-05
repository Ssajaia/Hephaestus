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
  const imageInput = form.querySelector("input[name=image]");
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
    const data = await apiRequest("PUT", `/api/projects/${id}/commands/${kind}`, { command: input.value, image: imageInput.value });
    input.value = data.command;
    imageInput.value = data.image;
    return data.command;
  };

  section.querySelectorAll("[data-use-command]").forEach((chip) => {
    chip.addEventListener("click", () => {
      input.value = chip.dataset.useCommand;
      imageInput.value = chip.dataset.useImage || "";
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
    runBtn.disabled = saveBtn.disabled = input.disabled = imageInput.disabled = true;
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
      runBtn.disabled = saveBtn.disabled = input.disabled = imageInput.disabled = false;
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

const SVG_NS = "http://www.w3.org/2000/svg";

// drawChart plots values as a line in a 300x80 viewBox and returns the maximum.
function drawChart(svg, values, cls) {
  svg.replaceChildren();
  const maxV = Math.max(...values, 0);
  if (values.length < 2 || maxV === 0) return maxV;
  const step = 300 / (values.length - 1);
  const points = values.map((v, i) => `${(i * step).toFixed(1)},${(78 - (v / maxV) * 74).toFixed(1)}`);
  const line = document.createElementNS(SVG_NS, "polyline");
  line.setAttribute("points", points.join(" "));
  if (cls) line.setAttribute("class", cls);
  svg.append(line);
  return maxV;
}

function initStressPanel() {
  const section = document.getElementById("stress-panel");
  if (!section) return;
  const id = section.dataset.project;
  const form = section.querySelector("form");
  const startBtn = form.querySelector("[data-stress-start]");
  const stopBtn = form.querySelector("[data-stress-stop]");
  const errorEl = form.querySelector(".form-error");
  const resultEl = section.querySelector("[data-stress-result]");
  const emptyEl = section.querySelector("[data-stress-empty]");
  const q = (sel) => section.querySelector(sel);
  const fmtMs = (ms) => (ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${ms.toFixed(ms < 10 ? 2 : 0)}ms`);
  const labels = { running: "RUNNING", done: "FINISHED", stopped: "STOPPED", error: "ALL REQUESTS FAILED" };
  let timer = null;

  const setRunning = (running) => {
    startBtn.disabled = running;
    stopBtn.hidden = !running;
    form.querySelectorAll("input").forEach((el) => (el.disabled = running));
  };

  const render = (run) => {
    emptyEl.hidden = true;
    resultEl.hidden = false;
    resultEl.className = `console ${run.status}`;
    q("[data-stress-status]").textContent = labels[run.status] || run.status.toUpperCase();
    q("[data-stress-meta]").textContent = `${run.vus} VUs · ${Math.floor(run.elapsedMs / 1000)}s / ${run.durationS}s · ${run.url}`;
    q("[data-stress-time]").textContent = new Date(run.startedAt).toLocaleString();
    q('[data-metric="requests"]').textContent = run.requests.toLocaleString();
    q('[data-metric="rps"]').textContent = run.rps.toFixed(1);
    q('[data-metric="avg"]').textContent = fmtMs(run.avgMs);
    q('[data-metric="p95"]').textContent = fmtMs(run.p95Ms);
    const failed = q('[data-metric="failed"]');
    failed.textContent = `${(run.requests ? (run.failed * 100) / run.requests : 0).toFixed(1)}%`;
    failed.classList.toggle("bad", run.failed > 0);
    // The last second is still in progress while running; leave it out.
    const series = run.status === "running" ? run.series.slice(0, -1) : run.series;
    const maxRps = drawChart(q('[data-chart="rps"]'), series.map((p) => p.requests));
    const maxLat = drawChart(q('[data-chart="latency"]'), series.map((p) => p.avgMs), "latency");
    q('[data-chart-max="rps"]').textContent = series.length > 1 ? `max ${maxRps}` : "";
    q('[data-chart-max="latency"]').textContent = series.length > 1 ? `max ${fmtMs(maxLat)}` : "";
    const errEl = q("[data-stress-error]");
    errEl.textContent = run.error || "";
    errEl.hidden = !run.error;
  };

  const poll = async () => {
    clearTimeout(timer);
    try {
      const run = await apiRequest("GET", `/api/projects/${id}/stress`);
      render(run);
      setRunning(run.status === "running");
      if (run.status === "running") timer = setTimeout(poll, 1000);
    } catch (err) {
      if (!/No stress tests/.test(err.message)) {
        showError(errorEl, err.message);
        timer = setTimeout(poll, 2000);
      }
    }
  };

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    showError(errorEl, "");
    const body = {
      url: form.elements.url.value.trim(),
      vus: Number(form.elements.vus.value) || 0,
      durationS: Number(form.elements.durationS.value) || 0,
    };
    if (!body.url) { showError(errorEl, "A target URL is required."); form.elements.url.focus(); return; }
    setRunning(true);
    try {
      await apiRequest("POST", `/api/projects/${id}/stress`, body);
      poll();
    } catch (err) {
      showError(errorEl, err.message);
      setRunning(false);
    }
  });

  stopBtn.addEventListener("click", async () => {
    stopBtn.disabled = true;
    try {
      await apiRequest("POST", `/api/projects/${id}/stress/stop`);
    } catch (err) {
      showError(errorEl, err.message);
    } finally {
      stopBtn.disabled = false;
      poll();
    }
  });

  setRunning(section.dataset.running === "true");
  poll();
}

document.addEventListener("DOMContentLoaded", () => {
  initAddForm();
  initRemoveButtons();
  initLanguages();
  document.querySelectorAll("[data-run-panel]").forEach(initRunPanel);
  initStressPanel();
});
