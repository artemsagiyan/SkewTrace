(() => {
  "use strict";

  const $ = (sel, root = document) => root.querySelector(sel);
  const state = {
    apps: [],
    findings: [],
    scenarios: [],
    selectedApp: null,
    selectedFinding: null,
    token: sessionStorage.getItem("skewtrace-token") || "",
  };

  const levelText = { high: "высокий", medium: "средний", low: "слабый", info: "наблюдение" };
  const statusText = { new: "новая", acknowledged: "подтверждена", rejected: "отклонена" };

  async function api(path, options = {}) {
    const headers = { Accept: "application/json", ...(options.headers || {}) };
    if (options.body) headers["Content-Type"] = "application/json";
    if (state.token) headers.Authorization = `Bearer ${state.token}`;
    const resp = await fetch(path, { ...options, headers });
    if (!resp.ok) {
      let text = resp.statusText;
      try {
        const body = await resp.json();
        text = body.error || text;
      } catch (_) {
        /* keep status text */
      }
      throw new Error(text);
    }
    if (resp.status === 204) return null;
    return resp.json();
  }

  function esc(v) {
    return String(v ?? "").replace(/[&<>"']/g, (ch) => ({
      "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
    }[ch]));
  }

  function ts(v) {
    if (!v) return "-";
    const d = new Date(v);
    if (Number.isNaN(d.getTime())) return "-";
    return d.toLocaleString("ru-RU", { dateStyle: "short", timeStyle: "medium" });
  }

  function shortID(id, n = 14) {
    if (!id) return "-";
    return id.length > n ? id.slice(0, n) + "..." : id;
  }

  function showView(name) {
    document.querySelectorAll(".tabs button").forEach((b) => {
      b.classList.toggle("active", b.dataset.view === name);
    });
    document.querySelectorAll(".view").forEach((v) => v.classList.remove("active"));
    $("#view-" + name).classList.add("active");
  }

  document.querySelectorAll(".tabs button").forEach((btn) => {
    btn.addEventListener("click", () => showView(btn.dataset.view));
  });

  async function loadApps() {
    const data = await api("/api/v1/apps");
    state.apps = data.items || [];
    renderApps();
  }

  function renderApps() {
    const q = $("#app-search").value.trim().toLowerCase();
    const items = state.apps.filter((a) => {
      const hay = `${a.id} ${a.name} ${a.user} ${a.queue}`.toLowerCase();
      return !q || hay.includes(q);
    });
    $("#apps-count").textContent = `${items.length} из ${state.apps.length}`;
    const box = $("#apps");
    if (!items.length) {
      box.innerHTML = `<div class="message">Приложений нет. Загрузите сценарий на вкладке «Сценарии».</div>`;
      return;
    }
    box.innerHTML = items.map((a) => `
      <div class="row" data-app="${esc(a.id)}">
        <div>
          <strong>${esc(a.name || a.id)}</strong>
          <div class="mono">${esc(a.id)}</div>
        </div>
        <div>${esc(a.state || "-")}</div>
        <div class="muted">${esc(a.queue || "-")}</div>
        <div class="mono">${esc(ts(a.start_time))}</div>
      </div>`).join("");
    box.querySelectorAll("[data-app]").forEach((row) => {
      row.addEventListener("click", () => openApp(row.dataset.app));
    });
  }

  $("#app-search").addEventListener("input", renderApps);

  async function openApp(id) {
    state.selectedApp = id;
    const card = $("#app-card");
    card.classList.remove("hidden");
    card.innerHTML = `<div class="message">Загрузка приложения...</div>`;
    try {
      const [detail, timeline] = await Promise.all([
        api(`/api/v1/apps/${encodeURIComponent(id)}`),
        api(`/api/v1/apps/${encodeURIComponent(id)}/timeline`),
      ]);
      const app = detail.app;
      const phases = detail.phases || [];
      const findings = detail.findings || [];
      const containers = detail.containers || [];
      const tasks = detail.tasks || [];
      const focused = findings[0];

      card.innerHTML = `
        <h2>${esc(app.name || app.id)}</h2>
        <p class="hint">${esc(app.id)} · очередь ${esc(app.queue || "-")} · пользователь ${esc(app.user || "-")}</p>
        <div class="scores">
          <div class="score-box"><span>Фаз</span><strong>${phases.length}</strong></div>
          <div class="score-box"><span>Задач</span><strong>${tasks.length}</strong></div>
          <div class="score-box"><span>Контейнеров</span><strong>${containers.length}</strong></div>
          <div class="score-box"><span>Находок</span><strong>${findings.length}</strong></div>
        </div>
        ${renderTimeline(timeline.items || [])}
        <div id="app-metrics"></div>
        <h3 class="card-title">Находки приложения</h3>
        <div class="list list-gap">
          ${findings.length ? findings.map(findingRow).join("") : `<div class="message">Находок нет.</div>`}
        </div>`;

      card.querySelectorAll("[data-finding]").forEach((el) => {
        el.addEventListener("click", () => openFinding(el.dataset.finding));
      });
      if (focused && focused.suspect_container_id) {
        await drawMetrics($("#app-metrics"), focused);
      }
    } catch (err) {
      card.innerHTML = `<div class="message">Не удалось загрузить приложение: ${esc(err.message)}</div>`;
    }
  }

  function renderTimeline(items) {
    if (!items.length) return `<div class="message">Фазы не найдены.</div>`;
    const start = Math.min(...items.map((i) => Date.parse(i.start_time)));
    const end = Math.max(...items.map((i) => Date.parse(i.end_time || i.start_time)));
    const span = Math.max(end - start, 1);
    const bars = items.map((i) => {
      const a = ((Date.parse(i.start_time) - start) / span) * 100;
      const b = ((Date.parse(i.end_time || i.start_time) - start) / span) * 100;
      const cls = i.kind === "finding" ? "finding" : "phase";
      const title = `${i.kind}: ${i.name || i.id} · ${ts(i.start_time)}`;
      const x = Math.max(0, a).toFixed(2);
      const width = Math.max(0.6, b - a).toFixed(2);
      const y = cls === "finding" ? 36 : 12;
      return `<rect class="${cls}" x="${x}" y="${y}" width="${width}" height="${cls === "finding" ? 14 : 16}"><title>${esc(title)}</title></rect>`;
    }).join("");
    return `<div class="timeline">
      <span class="label">${esc(ts(start))}</span>
      <svg viewBox="0 0 100 60" preserveAspectRatio="none" aria-hidden="true">${bars}</svg>
    </div>`;
  }

  async function drawMetrics(root, finding) {
    if (!root) return;
    root.innerHTML = `<div class="message">Загрузка метрик контейнера...</div>`;
    try {
      const data = await api(`/api/v1/containers/${encodeURIComponent(finding.suspect_container_id)}/metrics`);
      const samples = data.samples || [];
      if (samples.length < 2) {
        root.innerHTML = `<div class="message">Для контейнера нет временного ряда.</div>`;
        return;
      }
      root.innerHTML = `
        <h3 class="card-title">Метрики контейнера</h3>
        <div class="legend">
          <span><i class="cpu"></i>CPU, ядра</span>
          <span><i class="net"></i>сеть, МБ/с</span>
          <span><i class="disk"></i>диск, МБ/с</span>
        </div>
        <svg class="chart" viewBox="0 0 800 210" preserveAspectRatio="none" role="img"
             aria-label="CPU, сеть и диск контейнера"></svg>`;
      drawChart(root.querySelector("svg"), series(samples), finding);
    } catch (err) {
      root.innerHTML = `<div class="message">Метрики недоступны: ${esc(err.message)}</div>`;
    }
  }

  function series(samples) {
    const out = { cpu: [], net: [], disk: [] };
    const num = (v) => typeof v === "number" && Number.isFinite(v);
    let prev = null;
    for (const s of samples) {
      const t = Date.parse(s.time);
      if (prev && Number.isFinite(t)) {
        const dt = (t - prev.t) / 1000;
        if (dt > 0) {
          if (num(s.cpu_usage_ns) && num(prev.s.cpu_usage_ns)) {
            out.cpu.push({ t, v: Math.max(0, (s.cpu_usage_ns - prev.s.cpu_usage_ns) / 1e9 / dt) });
          }
          if (num(s.net_rx_bytes) && num(s.net_tx_bytes) &&
              num(prev.s.net_rx_bytes) && num(prev.s.net_tx_bytes)) {
            out.net.push({
              t,
              v: Math.max(0, ((s.net_rx_bytes - prev.s.net_rx_bytes) + (s.net_tx_bytes - prev.s.net_tx_bytes)) / dt / 1e6),
            });
          }
          if (num(s.blk_read_bytes) && num(s.blk_write_bytes) &&
              num(prev.s.blk_read_bytes) && num(prev.s.blk_write_bytes)) {
            out.disk.push({
              t,
              v: Math.max(0, ((s.blk_read_bytes - prev.s.blk_read_bytes) + (s.blk_write_bytes - prev.s.blk_write_bytes)) / dt / 1e6),
            });
          }
        }
      }
      if (Number.isFinite(t)) prev = { t, s };
    }
    return out;
  }

  function drawChart(svg, data, finding) {
    const w = 800, h = 210, pad = 26;
    const all = [...data.cpu, ...data.net, ...data.disk];
    if (!all.length) return;
    const t0 = Math.min(...all.map((p) => p.t));
    const t1 = Math.max(...all.map((p) => p.t));
    const vmax = Math.max(0.01, ...all.map((p) => p.v));
    const x = (t) => pad + ((t - t0) / Math.max(1, t1 - t0)) * (w - pad * 2);
    const y = (v) => h - pad - (v / vmax) * (h - pad * 2);
    const path = (points) => points.map((p, i) =>
      `${i ? "L" : "M"}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join(" ");
    const winA = Date.parse(finding.window_start);
    const winB = Date.parse(finding.window_end);
    const parts = [];
    if (winB > t0 && winA < t1) {
      const a = x(Math.max(winA, t0));
      const b = x(Math.min(winB, t1));
      parts.push(`<rect x="${a}" y="${pad}" width="${Math.max(2, b - a)}" height="${h - pad * 2}" fill="#f2d4cf" opacity="0.55"/>`);
    }
    parts.push(`<line x1="${pad}" y1="${h - pad}" x2="${w - pad}" y2="${h - pad}" stroke="#c9d2d8"/>`);
    parts.push(`<line x1="${pad}" y1="${pad}" x2="${pad}" y2="${h - pad}" stroke="#c9d2d8"/>`);
    parts.push(`<text x="${pad}" y="16" font-size="11" fill="#5b6873">максимум ${vmax.toFixed(2)}</text>`);
    parts.push(`<path d="${path(data.cpu)}" fill="none" stroke="#16657a" stroke-width="1.7"/>`);
    parts.push(`<path d="${path(data.net)}" fill="none" stroke="#b54708" stroke-width="1.4"/>`);
    parts.push(`<path d="${path(data.disk)}" fill="none" stroke="#4f7a52" stroke-width="1.4"/>`);
    svg.innerHTML = parts.join("");
  }

  async function loadFindings() {
    const data = await api("/api/v1/findings");
    state.findings = data.items || [];
    renderFindings();
  }

  function findingRow(f) {
    return `
      <div class="row ${esc(f.level)}" data-finding="${esc(f.id)}">
        <div>
          <strong>${esc(f.cause)}</strong>
          <div class="mono">${esc(shortID(f.phase_id))} · ${esc(shortID(f.suspect_node_id || "-", 20))}</div>
        </div>
        <div><span class="badge ${f.level === "high" ? "danger" : f.level === "medium" ? "warn" : ""}">${esc(levelText[f.level] || f.level)}</span></div>
        <div class="score">${Number(f.combined_score || 0).toFixed(3)}</div>
        <div class="muted">${esc(statusText[f.status] || f.status)}</div>
      </div>`;
  }

  function renderFindings() {
    const level = $("#finding-level").value;
    const status = $("#finding-status").value;
    const items = state.findings.filter((f) =>
      (!level || f.level === level) && (!status || f.status === status));
    $("#findings-count").textContent = `${items.length} из ${state.findings.length}`;
    const box = $("#findings");
    if (!items.length) {
      box.innerHTML = `<div class="message">Находок с такими условиями нет.</div>`;
      return;
    }
    box.innerHTML = items.map(findingRow).join("");
    box.querySelectorAll("[data-finding]").forEach((el) => {
      el.addEventListener("click", () => openFinding(el.dataset.finding));
    });
  }

  $("#finding-level").addEventListener("change", renderFindings);
  $("#finding-status").addEventListener("change", renderFindings);

  async function openFinding(id) {
    showView("findings");
    state.selectedFinding = id;
    const card = $("#finding-card");
    card.classList.remove("hidden");
    card.innerHTML = `<div class="message">Загрузка находки...</div>`;
    try {
      const detail = await api(`/api/v1/findings/${encodeURIComponent(id)}`);
      const f = detail.finding;
      card.innerHTML = `
        <h2>${esc(f.cause)}</h2>
        <p class="hint">${esc(f.id)} · окно ${esc(ts(f.window_start))} .. ${esc(ts(f.window_end))}</p>
        <div class="scores">
          <div class="score-box"><span>Логика L</span><strong>${Number(f.logical_score).toFixed(3)}</strong></div>
          <div class="score-box"><span>Физика P</span><strong>${Number(f.physical_score).toFixed(3)}</strong></div>
          <div class="score-box"><span>Итог C</span><strong>${Number(f.combined_score).toFixed(3)}</strong></div>
          <div class="score-box"><span>Перекос K</span><strong>${Number(f.skew_coefficient).toFixed(3)}</strong></div>
        </div>
        <dl class="kv">
          <dt>Тип</dt><dd>${esc(f.type)}</dd>
          <dt>Уверенность причины</dt><dd>${Number(f.cause_confidence).toFixed(2)}</dd>
          <dt>Задача</dt><dd class="mono">${esc(f.suspect_task_id || "-")}</dd>
          <dt>Контейнер</dt><dd class="mono">${esc(f.suspect_container_id || "-")}</dd>
          <dt>Узел</dt><dd>${esc(f.suspect_node_id || "-")}</dd>
          <dt>Привязка</dt><dd>${esc(f.mapping_path || "-")} (${Number(f.mapping_confidence || 0).toFixed(2)})</dd>
          <dt>Качество</dt><dd>покрытие ${Number(f.quality.sample_coverage || 0).toFixed(2)},
            задачи ${Number(f.quality.reported_tasks_ratio || 0).toFixed(2)},
            пропуски ${esc((f.quality.missing_metric_groups || []).join(", ") || "нет")}</dd>
        </dl>
        <h3 class="card-title small">Доказательства</h3>
        <ul class="evidence">${(f.evidence || []).map((e) => `<li>${esc(e.text)}</li>`).join("")}</ul>
        <h3 class="card-title small">Рекомендации</h3>
        <ul class="evidence">${(f.recommendation || []).map((r) => `<li>${esc(r)}</li>`).join("")}</ul>
        <div class="actions finding-actions">
          <button class="primary" data-action="acknowledged">Подтвердить</button>
          <button data-action="rejected">Отклонить</button>
        </div>
        <div id="finding-metrics"></div>`;
      card.querySelectorAll("[data-action]").forEach((btn) => {
        btn.addEventListener("click", () => ackFinding(f.id, btn.dataset.action, btn));
      });
      if (f.suspect_container_id) await drawMetrics($("#finding-metrics"), f);
    } catch (err) {
      card.innerHTML = `<div class="message">Не удалось загрузить находку: ${esc(err.message)}</div>`;
    }
  }

  async function ackFinding(id, status, btn) {
    if (!state.token) {
      const token = prompt("Токен администратора");
      if (!token) return;
      state.token = token;
      sessionStorage.setItem("skewtrace-token", token);
    }
    btn.disabled = true;
    try {
      await api(`/api/v1/findings/${encodeURIComponent(id)}/ack`, {
        method: "POST",
        body: JSON.stringify({ status }),
      });
      await Promise.all([loadFindings(), state.selectedApp ? openApp(state.selectedApp) : null]);
      await openFinding(id);
    } catch (err) {
      alert("Не удалось изменить статус: " + err.message);
      btn.disabled = false;
    }
  }

  async function loadScenarios() {
    const data = await api("/api/v1/scenarios");
    state.scenarios = data.items || [];
    renderScenarios();
  }

  function renderScenarios() {
    $("#scenarios").innerHTML = state.scenarios.map((s) => `
      <article class="scenario">
        <h3>${esc(s.id)} <span class="badge ${s.expected_finding ? "warn" : ""}">${s.expected_finding ? esc(s.expected_cause) : "контроль"}</span></h3>
        <p>${esc(s.description)}</p>
        <div class="actions">
          <button data-replay="${esc(s.id)}" data-store="0">Прогнать</button>
          <button class="primary" data-replay="${esc(s.id)}" data-store="1">Загрузить</button>
        </div>
        <div class="hint scenario-result" data-result="${esc(s.id)}"></div>
      </article>`).join("");
    document.querySelectorAll("[data-replay]").forEach((btn) => {
      btn.addEventListener("click", () => runReplay(btn.dataset.replay, btn.dataset.store === "1", btn));
    });
  }

  async function runReplay(id, store, btn) {
    if (!state.token) {
      const token = prompt("Токен администратора");
      if (!token) return;
      state.token = token;
      sessionStorage.setItem("skewtrace-token", token);
    }
    btn.disabled = true;
    const out = document.querySelector(`[data-result="${CSS.escape(id)}"]`);
    out.textContent = "выполняется...";
    try {
      const res = await api(`/api/v1/scenarios/${encodeURIComponent(id)}/replay?store=${store ? 1 : 0}`, { method: "POST" });
      const f = (res.findings || [])[0];
      out.innerHTML = res.correct
        ? `совпало: ${esc(f ? `${f.cause}, ${f.level}, ${Number(f.combined_score).toFixed(3)}` : "находки нет")}`
        : `расхождение с эталоном: ${esc(f ? f.cause : "находки нет")}`;
      if (store) await Promise.all([loadApps(), loadFindings()]);
    } catch (err) {
      out.textContent = "ошибка: " + err.message;
    } finally {
      btn.disabled = false;
    }
  }

  function setStatus(text, cls) {
    const el = $("#status");
    el.textContent = text;
    el.className = "status " + (cls || "");
  }

  function connectEvents() {
    const es = new EventSource("/api/v1/events");
    es.addEventListener("ready", () => setStatus("на связи", "live"));
    es.addEventListener("finding", (e) => {
      $("#last-event").textContent = "находка " + new Date().toLocaleTimeString("ru-RU");
      loadFindings().catch(() => {});
      if (state.selectedApp) openApp(state.selectedApp).catch(() => {});
      try {
        const f = JSON.parse(e.data);
        if (f.data && f.data.id === state.selectedFinding) openFinding(f.data.id).catch(() => {});
      } catch (_) {
        /* ignore malformed frame */
      }
    });
    es.addEventListener("samples", () => {
      $("#last-event").textContent = "метрики " + new Date().toLocaleTimeString("ru-RU");
    });
    es.onerror = () => setStatus("нет связи", "down");
    es.onopen = () => setStatus("на связи", "live");
  }

  async function boot() {
    try {
      await Promise.all([loadApps(), loadFindings(), loadScenarios()]);
      setStatus("на связи", "live");
    } catch (err) {
      setStatus("ошибка", "down");
      $("#apps").innerHTML = `<div class="message">Сервер недоступен: ${esc(err.message)}</div>`;
    }
    connectEvents();
  }

  boot();
})();
