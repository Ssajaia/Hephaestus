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

  const stopBtn = section.querySelector("[data-stop-run]");
  const statusUrl = `/api/projects/${id}/runs/${kind}/status`;

  const showRunning = (command, startedAt) => {
    others().forEach((el) => (el.hidden = true));
    section.querySelector("[data-running-command]").textContent = command;
    runningEl.hidden = false;
    const start = startedAt ? new Date(startedAt).getTime() : Date.now();
    const tick = () => (elapsedEl.textContent = `${Math.max(0, Math.floor((Date.now() - start) / 1000))}s elapsed`);
    clearInterval(timer);
    tick();
    timer = setInterval(tick, 1000);
  };

  // watch polls until the run has finished, then reloads to show its result.
  const watch = async () => {
    try {
      const st = await apiRequest("GET", statusUrl);
      if (!st.running) return location.reload();
    } catch { /* keep trying */ }
    setTimeout(watch, 1000);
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
      const st = await apiRequest("POST", `/api/projects/${id}/runs/${kind}`);
      showRunning(st.command || command, st.startedAt);
      watch();
    } catch (err) {
      clearInterval(timer);
      runningEl.hidden = true;
      others().forEach((el) => (el.hidden = false));
      showError(errorEl, err.message);
      runBtn.disabled = saveBtn.disabled = input.disabled = imageInput.disabled = false;
    }
  });

  stopBtn.addEventListener("click", async () => {
    stopBtn.disabled = true;
    try {
      await apiRequest("POST", `/api/projects/${id}/runs/${kind}/stop`);
    } catch (err) {
      showError(errorEl, err.message);
      stopBtn.disabled = false;
    }
  });

  // A run already in progress (page opened or reloaded while it runs).
  if (section.dataset.running === "true") {
    apiRequest("GET", statusUrl)
      .then((st) => {
        if (!st.running) return location.reload();
        showRunning(st.command || input.value || input.dataset.detected, st.startedAt);
        watch();
      })
      .catch(() => {
        showRunning(input.value || input.dataset.detected);
        watch();
      });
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

  const histEl = q("[data-stress-history]");
  const histRows = q("[data-stress-history-rows]");
  const loadHistory = async () => {
    try {
      const { runs } = await apiRequest("GET", `/api/projects/${id}/stress/runs`);
      histEl.hidden = runs.length === 0;
      q("[data-stress-history-count]").textContent = `(${runs.length})`;
      histRows.replaceChildren(...runs.map((r) => {
        const tr = document.createElement("tr");
        const a = document.createElement("a");
        a.href = "#stress-panel";
        a.className = `hist-status hist-${r.status}`;
        a.textContent = labels[r.status] || r.status.toUpperCase();
        a.addEventListener("click", async (e) => {
          e.preventDefault();
          try { render(await apiRequest("GET", `/api/projects/${id}/stress/runs/${r.id}`)); }
          catch (err) { showError(errorEl, err.message); }
        });
        const cells = [
          a,
          new Date(r.startedAt).toLocaleString(),
          `${r.vus} VUs · ${r.durationS}s`,
          `${r.requests.toLocaleString()} req · ${r.rps.toFixed(1)}/s · p95 ${fmtMs(r.p95Ms)} · ${r.failedPercent.toFixed(1)}% failed`,
        ];
        cells.forEach((c, i) => {
          const td = document.createElement("td");
          if (i) td.className = "muted";
          td.append(c);
          tr.append(td);
        });
        return tr;
      }));
    } catch { /* history is optional */ }
  };

  const poll = async () => {
    clearTimeout(timer);
    try {
      const run = await apiRequest("GET", `/api/projects/${id}/stress`);
      render(run);
      setRunning(run.status === "running");
      if (run.status === "running") timer = setTimeout(poll, 1000);
      else loadHistory();
    } catch (err) {
      if (/No stress tests/.test(err.message)) loadHistory();
      else {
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

const SEV_RANK = { critical: 0, high: 1, medium: 2, low: 3, unknown: 4 };

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

// link returns an anchor for http(s) URLs only; scanner output is untrusted.
function link(url, text) {
  if (!/^https?:\/\//i.test(url || "")) return el("span", "", text);
  const a = el("a", "", text);
  a.href = url;
  a.target = "_blank";
  a.rel = "noopener noreferrer";
  return a;
}

function initDockerPage() {
  const projectsBtn = document.querySelector("[data-docker-projects]");
  if (!projectsBtn) return;
  const openBtn = document.querySelector("[data-docker-open]");
  const errorEl = document.getElementById("docker-error");
  const progress = document.getElementById("docker-progress");
  const summary = document.getElementById("docker-summary");
  const targetsTable = document.querySelector("[data-targets]");
  const empty = document.querySelector("[data-empty]");
  const findingsPanel = document.getElementById("docker-findings");
  const findingsList = document.querySelector("[data-findings]");
  const moreBtn = document.querySelector("[data-more]");
  const dialog = document.getElementById("docker-dialog");
  const dForm = dialog.querySelector("form");
  const dError = dialog.querySelector(".form-error");
  const scannerSel = document.getElementById("docker-scanner");
  try {
    const saved = localStorage.getItem("heph.dockerScanner");
    if (saved && [...scannerSel.options].some((o) => o.value === saved)) scannerSel.value = saved;
  } catch { /* storage unavailable */ }
  scannerSel.addEventListener("change", () => {
    try { localStorage.setItem("heph.dockerScanner", scannerSel.value); } catch { /* ignore */ }
  });
  const PAGE = 200;
  let findings = [];
  let shown = PAGE;
  let timer = null;
  let wasRunning = false;
  let lastDone = -1;

  const sevCounts = (sum) => ["critical", "high", "medium", "low", "unknown"].map((k) => [k, sum[k] || 0]);

  const renderFinding = (item) => {
    const { f, scan } = item;
    const li = el("li");
    li.append(el("span", `sev-badge sev-${f.severity}`, f.severity));
    const main = el("div", "finding-main");
    const meta = el("span", "finding-meta");
    if (f.kind === "vulnerability") {
      main.append(el("b", "", `${f.package} ${f.installed}`), " ", link(f.url, f.id));
      if (f.title) main.append(` — ${f.title}`);
      meta.textContent = `${f.fixed ? `fixed in ${f.fixed}` : "no fix yet"} · image ${scan.target}`;
    } else {
      main.append(el("span", "mono", f.line ? `${f.target}:${f.line}` : f.target), " ", f.title || "");
      const where = scan.origin === "manual" ? scan.target : scan.origin;
      meta.append(link(f.url, f.id), ` · ${where}${f.detail ? ` · ${f.detail}` : ""}`);
    }
    main.append(meta);
    li.append(main);
    return li;
  };

  const renderFindings = () => {
    findingsList.replaceChildren(...findings.slice(0, shown).map(renderFinding));
    moreBtn.hidden = shown >= findings.length;
    moreBtn.textContent = `Show more (${findings.length - shown} left)`;
  };

  const render = (scans) => {
    empty.hidden = scans.length > 0;
    targetsTable.hidden = scans.length === 0;
    document.querySelector("[data-targets-count]").textContent = scans.length ? `${scans.length} target${scans.length === 1 ? "" : "s"}` : "";
    const totals = { critical: 0, high: 0, medium: 0, low: 0, unknown: 0 };
    findings = [];
    const rows = scans.map((scan) => {
      const tr = el("tr");
      const t = el("td");
      t.append(el("span", "mono target-ref", scan.target), el("span", "target-sub", `${scan.kind === "image" ? "Image" : "Dockerfiles"} · ${scan.origin}`));
      const r = el("td");
      if (scan.summary) {
        for (const [k, n] of sevCounts(scan.summary)) totals[k] += n;
        for (const f of scan.summary.findings) findings.push({ f, scan });
        const parts = sevCounts(scan.summary).filter(([, n]) => n > 0).map(([k, n]) => `${n} ${k}`);
        r.append(parts.length ? parts.join(" · ") : el("span", "badge ok", "no findings"));
      } else {
        r.append(el("span", "target-error", scan.error || "Scan failed"));
      }
      const when = el("td", "nowrap muted", new Date(scan.startedAt).toLocaleString());
      const act = el("td", "right");
      const rm = el("button", "btn danger", "Remove");
      rm.type = "button";
      rm.addEventListener("click", async () => {
        try {
          await apiRequest("DELETE", `/api/docker/scans/${scan.id}`);
          loadScans();
        } catch (err) {
          showError(errorEl, err.message);
        }
      });
      act.append(rm);
      tr.append(t, r, when, act);
      return tr;
    });
    targetsTable.querySelector("tbody").replaceChildren(...rows);

    findings.sort((a, b) => (SEV_RANK[a.f.severity] ?? 9) - (SEV_RANK[b.f.severity] ?? 9));
    const total = findings.length;
    summary.hidden = scans.length === 0;
    document.querySelector("[data-summary-total]").textContent = `${total} total`;
    document.querySelector("[data-summary]").replaceChildren(
      ...sevCounts(totals).map(([k, n]) => {
        const box = el("div", `sev-count ${k}`);
        box.append(el("b", "", String(n)), el("span", "", k));
        return box;
      }),
    );
    findingsPanel.hidden = total === 0;
    shown = PAGE;
    renderFindings();
  };

  const loadScans = async () => {
    try {
      render((await apiRequest("GET", "/api/docker/scans")).scans);
    } catch (err) {
      showError(errorEl, err.message);
    }
  };

  const poll = async () => {
    clearTimeout(timer);
    try {
      const st = await apiRequest("GET", "/api/docker/status");
      progress.hidden = !st.running;
      projectsBtn.disabled = openBtn.disabled = st.running;
      if (st.running) {
        wasRunning = true;
        progress.querySelector("[data-progress-text]").textContent =
          `Scanning ${Math.min(st.done + 1, st.total)} of ${st.total}: ${st.current}`;
        if (st.done !== lastDone) {
          lastDone = st.done;
          await loadScans();
        }
        timer = setTimeout(poll, 1000);
      } else if (wasRunning) {
        wasRunning = false;
        lastDone = -1;
        await loadScans();
      }
    } catch (err) {
      showError(errorEl, err.message);
      timer = setTimeout(poll, 2000);
    }
  };

  const start = async (url, body, errTarget) => {
    showError(errTarget, "");
    try {
      await apiRequest("POST", url, body);
      wasRunning = true; // a fast scan may end before the next poll sees it running
      return true;
    } catch (err) {
      showError(errTarget, err.message);
      return false;
    } finally {
      poll();
    }
  };

  projectsBtn.addEventListener("click", () => start("/api/docker/scan-projects", { scanner: scannerSel.value }, errorEl));
  document.querySelector("[data-docker-stop]").addEventListener("click", async () => {
    try {
      await apiRequest("POST", "/api/docker/stop");
    } catch (err) {
      showError(errorEl, err.message);
    }
    poll();
  });
  moreBtn.addEventListener("click", () => {
    shown += PAGE;
    renderFindings();
  });

  const input = dForm.elements.target;
  const kindText = {
    image: ["Image name", "nginx:latest", "A local or registry image, e.g. nginx:latest or ghcr.io/owner/app:1.2."],
    dockerfile: ["Path to a Dockerfile or folder", "/home/you/code/app/Dockerfile", "An absolute path on this machine. A folder is searched for Dockerfiles."],
  };
  const updateKind = () => {
    const [label, placeholder, hint] = kindText[dForm.elements.kind.value];
    dialog.querySelector("[data-target-label]").textContent = label;
    dialog.querySelector("[data-target-hint]").textContent = hint;
    input.placeholder = placeholder;
  };
  dForm.querySelectorAll("input[name=kind]").forEach((r) => r.addEventListener("change", updateKind));
  openBtn.addEventListener("click", () => {
    showError(dError, "");
    dialog.showModal();
    input.focus();
  });
  dialog.querySelector("[data-dialog-cancel]").addEventListener("click", () => dialog.close());
  dForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    const target = input.value.trim();
    if (!target) {
      showError(dError, "Enter an image name or a path.");
      return;
    }
    if (await start("/api/docker/scan", { kind: dForm.elements.kind.value, target, scanner: scannerSel.value }, dError)) {
      input.value = "";
      dialog.close();
    }
  });
  updateKind();

  loadScans();
  poll();
}

document.addEventListener("DOMContentLoaded", () => {
  initAddForm();
  initRemoveButtons();
  initLanguages();
  document.querySelectorAll("[data-run-panel]").forEach(initRunPanel);
  initStressPanel();
  initDockerPage();
});
