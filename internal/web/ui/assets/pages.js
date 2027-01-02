import {
  state,
  esc,
  icon,
  api,
  apiBlob,
  toast,
  badge,
  statusDot,
  fmtBytes,
  fmtBps,
  fmtDuration,
  fmtClock,
  fmtDate,
  fmtDateTime,
  fmtTimeShort,
  relativeTime,
  localDateString,
  dayBounds,
  recordModeLabel,
  recorderState,
  eventState,
  humanError,
  downloadBlob,
  clamp,
  openModal,
  closeModal,
  confirmDialog,
} from "./core.js";

export const PAGES = {
  "/": { title: "Сводка", group: "Наблюдение", icon: "dashboard", render: renderDashboard },
  "/live": { title: "Онлайн-просмотр", group: "Наблюдение", icon: "live", render: renderLive },
  "/archive": { title: "Архив", group: "Наблюдение", icon: "archive", render: renderArchive },
  "/events": { title: "События", group: "Наблюдение", icon: "events", render: renderEvents },
  "/cameras": { title: "Камеры", group: "Система", icon: "cameras", render: renderCameras },
  "/storage": { title: "Хранилище", group: "Система", icon: "storage", render: renderStorage },
  "/monitor": { title: "Мониторинг", group: "Система", icon: "monitor", render: renderMonitor },
  "/settings": { title: "Настройки", group: "Сервис", icon: "settings", render: renderSettings },
  "/logs": { title: "Журнал", group: "Сервис", icon: "logs", render: renderLogs },
  "/updates": { title: "Обновление", group: "Сервис", icon: "updates", render: renderUpdates },
};

const LIVE_LAYOUTS = [1, 2, 4, 6, 8, 9];
const CAMERA_COLORS = ["seg-c0", "seg-c1", "seg-c2", "seg-c3", "seg-c4", "seg-c5", "seg-c6", "seg-c7"];

function pageLead(text, actions = "") {
  return `<div class="page-head"><p>${text}</p><div class="page-actions">${actions}</div></div>`;
}

function loadingBlock(text = "Загрузка данных") {
  return `<div class="loading"><span class="spinner" aria-hidden="true"></span><span>${esc(text)}</span></div>`;
}

function errorBlock(err) {
  return `<div class="error-panel"><span>${icon("warning", 20)}</span><div><h3>Не удалось получить данные</h3><p>${esc(humanError(err))}</p><button type="button" class="btn btn--sm" data-retry-page>${icon("refresh", 15)}Повторить</button></div></div>`;
}

function emptyBlock(iconName, title, text, actionHTML = "") {
  return `<div class="empty">${icon(iconName, 30)}<h3>${esc(title)}</h3><p>${text}</p>${actionHTML}</div>`;
}

function cameraMap(cams) {
  return new Map(cams.map((c) => [c.id, c]));
}

function cameraLabel(camById, id) {
  const cam = camById.get(id);
  return cam ? cam.name : `Без камеры (${id})`;
}

function cameraTone(cam) {
  if (!cam.enabled) return "off";
  if (cam.recorder) return recorderState(cam.recorder.state).tone;
  if (cam.record_mode === "off") return "info";
  return cam.online ? "ok" : "warn";
}

function cameraStateLabel(cam) {
  if (!cam.enabled) return "Выключена";
  if (cam.recorder) return recorderState(cam.recorder.state).label;
  if (cam.record_mode === "off") return "Без записи";
  return cam.online ? "Онлайн" : "Нет связи";
}

function optionList(cams, selected, placeholder = null) {
  let html = "";
  if (placeholder !== null) {
    html += `<option value="">${esc(placeholder)}</option>`;
  }
  for (const cam of cams) {
    html += `<option value="${esc(cam.id)}"${cam.id === selected ? " selected" : ""}>${esc(cam.name)}</option>`;
  }
  return html;
}

function setBusy(button, busy, busyLabel = "Подождите...") {
  if (!button) return;
  if (busy) {
    button.dataset.label = button.innerHTML;
    button.disabled = true;
    button.innerHTML = `<span class="spinner" style="width:13px;height:13px;border-width:2px"></span>${esc(busyLabel)}`;
  } else {
    button.disabled = false;
    if (button.dataset.label) button.innerHTML = button.dataset.label;
  }
}

function sparkline(values, min = 0, max = 100) {
  const data = (values || []).map(Number).filter((v) => Number.isFinite(v));
  if (data.length < 2) return "";
  const w = 300;
  const h = 44;
  const lo = min;
  const hi = max === min ? min + 1 : max;
  const points = data.map((v, i) => {
    const x = (i / (data.length - 1)) * w;
    const y = h - 2 - (clamp((v - lo) / (hi - lo), 0, 1) * (h - 4));
    return [x, y];
  });
  const line = points.map((p, i) => `${i === 0 ? "M" : "L"}${p[0].toFixed(1)},${p[1].toFixed(1)}`).join(" ");
  const area = `${line} L${w},${h} L0,${h} Z`;
  return `<svg class="sparkline" viewBox="0 0 ${w} ${h}" preserveAspectRatio="none" aria-hidden="true"><path class="area" d="${area}"/><path class="line" d="${line}"/></svg>`;
}

function boolBadge(ok, yes, no) {
  return badge(ok ? "ok" : "danger", ok ? yes : no);
}

function topbarGuard(active) {
  const el = document.querySelector("#guardChip");
  if (!el) return;
  el.classList.toggle("hidden", !active);
}

async function renderDashboard(view, ctx) {
  let busy = false;
  async function load() {
    if (busy) return;
    busy = true;
    try {
      const [sys, camsRes, evsRes] = await Promise.all([
        api("/api/system/status"),
        api("/api/cameras"),
        api("/api/events?limit=8"),
      ]);
      if (!ctx.isCurrent()) return;
      const cams = camsRes.cameras || [];
      const camById = cameraMap(cams);
      const enabled = cams.filter((c) => c.enabled);
      const events = evsRes.events || [];
      const sum = sys.summary || {};
      const st = sys.storage || {};
      const stats = sys.archive || {};
      const est = sys.estimates || {};
      const hw = sys.hardware || {};
      const liveReady = !!(sys.live && sys.live.ready);
      const isAdmin = state.user && state.user.role === "admin";

      const storageStat = !st.configured
        ? `<div class="stat-value">-</div><div class="stat-meta">хранилище не настроено</div>`
        : !st.valid
          ? `<div class="stat-value">-</div><div class="stat-meta">${esc(st.message || "хранилище недоступно")}</div>`
          : `<div class="stat-value">${fmtBytes(st.free_bytes)}</div><div class="stat-meta">свободно из ${fmtBytes(st.total_bytes)}</div>`;

      const statusBand = `<div class="status-band" aria-label="Сводка состояния">
        <div class="stat"><div class="stat-label">Камеры онлайн</div><div class="stat-value">${sum.cameras_online ?? 0}<span class="unit"> / ${sum.cameras_enabled ?? 0}</span></div><div class="stat-meta">всего в системе: ${sum.cameras_total ?? cams.length}</div></div>
        <div class="stat"><div class="stat-label">Идёт запись</div><div class="stat-value">${sum.recording ?? 0}</div><div class="stat-meta">${sum.reconnecting > 0 ? `переподключение: ${sum.reconnecting}` : "потоки стабильны"}</div></div>
        <div class="stat"><div class="stat-label">Архив</div><div class="stat-value">${fmtBytes(stats.bytes || 0)}</div><div class="stat-meta">${stats.segments || 0} сегментов</div></div>
        <div class="stat"><div class="stat-label">Свободно на диске</div>${storageStat}</div>
      </div>`;

      const warnings = [];
      if (sys.guard) {
        warnings.push(`<div class="warning-strip">${icon("shield", 18)}<div>Активна защита ресурсов: live-просмотр приостановлен, запись продолжается. Подробности в разделе <a href="/monitor" data-link>Мониторинг</a>.</div></div>`);
      }
      if (st.configured && !st.valid && cams.some((c) => c.enabled && c.record_mode !== "off")) {
        warnings.push(`<div class="warning-strip warning-strip--danger">${icon("drive", 18)}<div>Внешнее хранилище недоступно, запись остановлена. Внутренняя память роутера не используется. ${isAdmin ? '<a href="/storage" data-link>Проверить хранилище</a>' : ""}</div></div>`);
      } else if (!st.configured && cams.length === 0) {
        warnings.push(`<div class="warning-strip warning-strip--info">${icon("info", 18)}<div>Хранилище ещё не настроено. После добавления камер подключите внешний накопитель в разделе <a href="/storage" data-link>Хранилище</a>.</div></div>`);
      }

      const previews = [];
      for (const cam of enabled.slice(0, 4)) {
        const tone = cameraTone(cam);
        previews.push(`<div class="preview">
          <div class="preview-fallback">${icon("camera-off", 26)}</div>
          ${liveReady ? `<img src="/live/api/frame.jpeg?src=${encodeURIComponent(cam.id)}&_=${Date.now()}" alt="" loading="lazy" data-preview-img>` : ""}
          <div class="preview-info"><span class="preview-name">${statusDot(tone)}${esc(cam.name)}</span><span class="preview-state">${esc(cameraStateLabel(cam))}</span></div>
        </div>`);
      }
      const livePanel = enabled.length === 0
        ? emptyBlock("cameras", "Нет включённых камер", "Добавьте камеру и включите запись, чтобы увидеть её в сводке.", isAdmin ? `<a class="btn btn--primary btn--sm" href="/cameras" data-link>${icon("plus", 15)}Добавить камеру</a>` : "")
        : `<div class="preview-grid">${previews.join("")}</div>
           <div class="panel-foot" style="padding:9px 16px;border-top:1px solid var(--line);color:var(--faint);font-size:11.5px">${enabled.length > 4 ? `Показаны первые 4 из ${enabled.length} камер. ` : ""}<a href="/live" data-link>Открыть стену онлайн-просмотра</a></div>`;

      const eventItems = events.length
        ? events.map((e) => `<li class="event-item">
            <span class="event-icon">${icon("events", 16)}</span>
            <div class="event-main"><strong>${esc(cameraLabel(camById, e.camera_id))}</strong><div class="event-meta">Движение${e.active ? ", идёт сейчас" : `, длительность ${fmtDuration((new Date(e.end || Date.now()) - new Date(e.start)) / 1000)}`}</div></div>
            <span class="event-time">${fmtTimeShort(e.start)}</span>
          </li>`).join("")
        : `<li class="event-item"><span class="event-icon">${icon("events", 16)}</span><div class="event-main"><strong>Событий нет</strong><div class="event-meta">ONVIF-уведомления о движении появятся здесь.</div></div></li>`;
      const eventsPanel = `<div class="panel">
        <div class="panel-head"><div><h3 class="panel-title">Последние события</h3><div class="panel-sub">движение от камер через ONVIF</div></div><a class="btn btn--ghost btn--sm" href="/events" data-link>Все события${icon("chevron-right", 14)}</a></div>
        <ul class="event-list">${eventItems}</ul>
      </div>`;

      const resources = `<div class="panel">
        <div class="panel-head"><div><h3 class="panel-title">Ресурсы</h3><div class="panel-sub">${hw.time ? `обновлено ${fmtClock(hw.time)}` : "нет данных"}</div></div>${badge(sys.guard ? "danger" : "ok", sys.guard ? "защита активна" : "норма")}</div>
        <div class="panel-body">
          <div class="resource-row"><div class="resource-head"><span>Процессор</span><strong>${Number(hw.cpu_percent || 0).toFixed(1)}%</strong></div><div class="bar ${hw.cpu_percent >= 85 ? "bar--danger" : hw.cpu_percent >= 70 ? "bar--warn" : ""}"><i style="width:${clamp(Number(hw.cpu_percent) || 0, 0, 100)}%"></i></div></div>
          <div class="resource-row"><div class="resource-head"><span>Память</span><strong>${Number(hw.mem_used_percent || 0).toFixed(1)}%</strong></div><div class="bar ${hw.mem_used_percent >= 90 ? "bar--danger" : hw.mem_used_percent >= 80 ? "bar--warn" : ""}"><i style="width:${clamp(Number(hw.mem_used_percent) || 0, 0, 100)}%"></i></div><div class="small faint mt-8">свободно ${fmtBytes(hw.mem_available_bytes || 0)}</div></div>
          <div class="kv mt-16">
            <dt>Температура</dt><dd>${hw.temp_c != null ? `${Number(hw.temp_c).toFixed(1)} °C` : "нет датчика"}</dd>
            <dt>Загрузка CPU</dt><dd>${hw.load1 != null ? Number(hw.load1).toFixed(2) : "-"}</dd>
            <dt>Запись</dt><dd>${fmtBps(hw.recorder_write_bps || 0)} · CPU ${Number(hw.recorder_cpu_percent || 0).toFixed(1)}%</dd>
            <dt>Сеть</dt><dd>↓ ${fmtBps(hw.net_rx_bps || 0)} ↑ ${fmtBps(hw.net_tx_bps || 0)}</dd>
          </div>
          ${sparkline((sys.history || []).map((h) => h.cpu_percent), 0, 100)}
          <div class="small faint">CPU за последние ${Math.max(1, Math.round(((sys.history || []).length * 5) / 60))} мин</div>
        </div>
      </div>`;

      const budget = Math.max(0, (st.total_bytes || 0) - (st.min_free_bytes || 0));
      const usage = budget > 0 ? clamp((stats.bytes || 0) / budget * 100, 0, 100) : 0;
      const capacity = Number(est.capacity_days || 0);
      const storageBody = !st.configured
        ? emptyBlock("drive", "Хранилище не настроено", "Подключите внешний диск и инициализируйте его как архив NVR.", isAdmin ? `<a class="btn btn--primary btn--sm" href="/storage" data-link>Настроить</a>` : "")
        : !st.valid
          ? `<div class="warning-strip warning-strip--danger">${icon("drive", 18)}<div>${esc(st.message || "хранилище недоступно")}</div></div>`
          : `<div class="resource-row"><div class="resource-head"><span>Занято архивом</span><strong>${fmtBytes(stats.bytes || 0)}</strong></div><div class="bar ${st.low_space ? "bar--danger" : "bar--info"}"><i style="width:${usage}%"></i></div><div class="small faint mt-8">бюджет ${fmtBytes(budget)} · свободно ${fmtBytes(st.free_bytes)}</div></div>
             <dl class="kv mt-16">
               <dt>Резерв</dt><dd>${fmtBytes(st.min_free_bytes)}</dd>
               <dt>Ёмкость</dt><dd>${capacity > 0 ? `${capacity.toFixed(1)} дн. при текущем потоке` : "нет данных"}</dd>
               <dt>Камер в архиве</dt><dd>${(stats.cameras || []).length}</dd>
               <dt>Глубина хранения</dt><dd>до ${est.max_retention_days || 0} дн. по настройкам камер</dd>
             </dl>
             <div class="row mt-16"><a class="btn btn--sm" href="/storage" data-link>${icon("drive", 15)}Хранилище</a></div>`;

      const storagePanel = `<div class="panel">
        <div class="panel-head"><div><h3 class="panel-title">Хранилище</h3><div class="panel-sub">${st.valid ? esc(st.fstype || "") + (st.mountpoint ? ` · ${st.mountpoint}` : "") : "внешний накопитель"}</div></div>${badge(st.valid ? (st.low_space ? "danger" : "ok") : st.configured ? "danger" : "warn", st.valid ? (st.low_space ? "мало места" : "подключено") : st.configured ? "недоступно" : "не настроено")}</div>
        <div class="panel-body">${storageBody}</div>
      </div>`;

      view.innerHTML = `${pageLead("Состояние записи, камер и накопителя на этот момент. Данные обновляются автоматически.", `<button type="button" class="btn btn--sm" data-dashboard-refresh>${icon("refresh", 15)}Обновить</button>`)}
        ${warnings.join("")}
        ${statusBand}
        <div class="dash-grid">
          <div class="dash-col">
            <div class="panel"><div class="panel-head"><div><h3 class="panel-title">Камеры</h3><div class="panel-sub">${enabled.length ? `онлайн ${sum.cameras_online || 0} из ${enabled.length}` : "нет включённых камер"}</div></div><a class="btn btn--ghost btn--sm" href="/live" data-link>${icon("live", 14)}Онлайн</a></div>${livePanel}</div>
            ${eventsPanel}
          </div>
          <div class="dash-col">
            ${resources}
            ${storagePanel}
          </div>
        </div>`;

      view.querySelector("[data-dashboard-refresh]").addEventListener("click", () => load().catch((err) => toast(humanError(err), "error")));
      view.querySelectorAll("[data-preview-img]").forEach((img) => {
        img.addEventListener("error", () => img.remove());
      });
      if (state.shellReady) topbarGuard(!!sys.guard);
    } finally {
      busy = false;
    }
  }

  await load();
  const timer = setInterval(() => {
    if (!document.hidden) load().catch(() => {});
  }, 30000);
  state.timers.push(timer);
}

async function renderLive(view, ctx) {
  const [camsRes, sys] = await Promise.all([api("/api/cameras"), api("/api/system/status")]);
  if (!ctx.isCurrent()) return;
  const cams = (camsRes.cameras || []).filter((c) => c.enabled && c.has_main_url);
  const live = sys.live || {};
  const transport = live.transport === "webrtc" ? "webrtc" : "mse";
  let layout = Number(sessionStorage.getItem("nvr-live-layout"));
  if (!LIVE_LAYOUTS.includes(layout)) {
    const n = cams.length;
    layout = n <= 1 ? 1 : n <= 2 ? 2 : n <= 4 ? 4 : n <= 6 ? 6 : n <= 8 ? 8 : 9;
  }
  let page = 0;

  function draw() {
    const pages = Math.max(1, Math.ceil(cams.length / layout));
    page = clamp(page, 0, pages - 1);
    const start = page * layout;
    const visible = cams.slice(start, start + layout);
    const isOne = layout === 1;
    const liveOK = !!(live.ready && live.enabled);

    if (cams.length === 0) {
      view.innerHTML = `${pageLead("Стена камер в реальном времени. Для просмотра используется дополнительный поток, если он задан.")}
        ${emptyBlock("cameras", "Нет камер для просмотра", "Включите камеру и добавьте RTSP-поток или ONVIF-профиль, чтобы открыть онлайн-просмотр.")}`;
      return;
    }

    const layoutButtons = LIVE_LAYOUTS.map((n) => `<button type="button" data-layout="${n}" class="${n === layout ? "active" : ""}" aria-label="Сетка ${n} камер">${n}</button>`).join("");
    const camSelect = isOne
      ? `<select id="liveCamSelect" aria-label="Камера">${optionList(cams, cams[page] ? cams[page].id : "", null)}</select>`
      : "";
    const pager = !isOne && pages > 1
      ? `<button type="button" class="icon-btn" data-live-prev aria-label="Предыдущая страница" ${page === 0 ? "disabled" : ""}>${icon("chevron-left", 17)}</button><span>${page + 1} / ${pages}</span><button type="button" class="icon-btn" data-live-next aria-label="Следующая страница" ${page >= pages - 1 ? "disabled" : ""}>${icon("chevron-right", 17)}</button>`
      : "";

    const tiles = [];
    for (let i = 0; i < layout; i++) {
      const cam = visible[i];
      if (!cam) {
        tiles.push(`<div class="live-tile tile--empty"><div class="tile-message">${icon("cameras", 25)}<span>Слот свободен</span></div></div>`);
        continue;
      }
      const rec = cam.recorder ? recorderState(cam.recorder.state) : null;
      tiles.push(`<div class="live-tile" data-cam="${esc(cam.id)}">
        <div class="tile-message" data-tile-message><span class="spinner" aria-hidden="true"></span><strong>Подключение</strong><span>${esc(cam.name)}</span></div>
        <div class="tile-overlay">
          <div class="tile-top"><span class="tile-name">${statusDot(cameraTone(cam))}${esc(cam.name)}</span>
            <span class="tile-actions">${cam.onvif && cam.onvif.has_ptz ? `<button type="button" class="icon-btn icon-btn--overlay" data-ptz="${esc(cam.id)}" title="PTZ" aria-label="PTZ ${esc(cam.name)}">${icon("settings", 15)}</button>` : ""}<button type="button" class="icon-btn icon-btn--overlay" data-tile-fullscreen title="На весь экран" aria-label="На весь экран ${esc(cam.name)}">${icon("fullscreen", 15)}</button></span>
          </div>
        </div>
      </div>`);
    }

    const liveBanner = !liveOK
      ? `<div class="warning-strip warning-strip--danger" style="margin-bottom:12px">${icon("warning", 18)}<div>Live-просмотр сейчас недоступен${live.message ? `: ${esc(live.message)}` : ". Проверьте go2rtc и журнал."} Запись при этом продолжает работать.</div></div>`
      : transport === "webrtc"
        ? `<div class="warning-strip warning-strip--info" style="margin-bottom:12px">${icon("info", 18)}<div>WebRTC включён. Браузер должен иметь доступ к TCP/UDP 18555 в локальной сети. Не открывайте этот порт наружу.</div></div>`
        : "";

    view.innerHTML = `${pageLead("Стена камер в реальном времени. Live не влияет на запись: используется отдельное подключение к камере.", `<button type="button" class="btn btn--sm" data-live-wall-fullscreen>${icon("maximize", 15)}На весь экран</button>`)}
      ${liveBanner}
      <div class="live-toolbar">
        <div class="toolbar-left"><span class="section-label" style="margin:0 2px 0 0">Сетка</span><div class="segmented" role="group" aria-label="Раскладка">${layoutButtons}</div>${camSelect}</div>
        <div class="toolbar-right"><span class="small faint">${cams.length} ${cams.length === 1 ? "камера" : "камер"}</span><div class="pager">${pager}</div></div>
      </div>
      <div class="live-grid grid-${layout}" id="liveGrid">${tiles.join("")}</div>
      <p class="live-note">Транспорт: ${transport === "webrtc" ? "WebRTC" : "MSE"}.${transport === "mse" ? " MSE работает через тот же HTTP-порт и не требует дополнительных портов." : ""} H.265 поддерживается не всеми браузерами: для live лучше выбрать H.264-подпоток или включить WebRTC в настройках.</p>`;

    view.querySelectorAll("[data-layout]").forEach((b) => {
      b.addEventListener("click", () => {
        layout = Number(b.dataset.layout);
        page = 0;
        sessionStorage.setItem("nvr-live-layout", String(layout));
        draw();
      });
    });
    const prev = view.querySelector("[data-live-prev]");
    const next = view.querySelector("[data-live-next]");
    if (prev) prev.addEventListener("click", () => { page--; draw(); });
    if (next) next.addEventListener("click", () => { page++; draw(); });
    const sel = view.querySelector("#liveCamSelect");
    if (sel) {
      sel.addEventListener("change", () => {
        page = Math.max(0, cams.findIndex((c) => c.id === sel.value));
        draw();
      });
    }
    const wallBtn = view.querySelector("[data-live-wall-fullscreen]");
    wallBtn.addEventListener("click", () => {
      const grid = view.querySelector("#liveGrid");
      if (!grid) return;
      if (document.fullscreenElement) {
        document.exitFullscreen().catch(() => {});
      } else if (grid.requestFullscreen) {
        grid.requestFullscreen().catch(() => toast("Браузер запретил полноэкранный режим", "warn"));
      } else {
        toast("Браузер не поддерживает полноэкранный режим", "warn");
      }
    });
    if (!liveOK) return;

    view.querySelectorAll(".live-tile[data-cam]").forEach((tile) => {
      const cam = cams.find((c) => c.id === tile.dataset.cam);
      if (!cam) return;
      const msg = tile.querySelector("[data-tile-message]");
      const showMsg = (title, text, iconName = "warning") => {
        msg.innerHTML = `${icon(iconName, 26)}<strong>${esc(title)}</strong><span>${esc(text)}</span>`;
        msg.classList.remove("hidden");
      };
      const feed = document.createElement("nvr-feed");
      feed.mode = transport;
      tile.prepend(feed);
      feed.addEventListener("feed-playing", () => {
        msg.classList.add("hidden");
      });
      feed.addEventListener("feed-error", (ev) => {
        const detail = String((ev && ev.detail) || "");
        if (/stream not found|not found/i.test(detail)) {
          showMsg("Поток не найден", "Камера не отдала поток. Проверьте доступность и параметры камеры.", "camera-off");
        } else if (/codecs|not supported|unsupported/i.test(detail)) {
          showMsg("Формат не поддерживается", "Браузер не может декодировать поток. Для H.265 включите WebRTC или используйте H.264-подпоток.", "info");
        } else {
          showMsg("Нет сигнала", "Не удалось открыть live-поток. Запись может продолжаться независимо от просмотра.", "camera-off");
        }
      });
      feed.addEventListener("feed-video-error", () => {
        showMsg("Ошибка декодирования", "Поток не воспроизводится в этом браузере. Попробуйте MSE/WebRTC или H.264-подпоток.", "warning");
      });
      feed.src = `/live/api/ws?src=${encodeURIComponent(cam.id)}`;
      const fsBtn = tile.querySelector("[data-tile-fullscreen]");
      if (fsBtn) {
        fsBtn.addEventListener("click", () => {
          if (document.fullscreenElement) {
            document.exitFullscreen().catch(() => {});
          } else if (tile.requestFullscreen) {
            tile.requestFullscreen().catch(() => toast("Браузер запретил полноэкранный режим", "warn"));
          }
        });
      }
      const ptzBtn = tile.querySelector("[data-ptz]");
      if (ptzBtn) {
        ptzBtn.addEventListener("click", () => openPtzDialog(cam));
      }
    });
  }

  draw();
}

async function renderEvents(view, ctx) {
  const [camsRes] = await Promise.all([api("/api/cameras")]);
  if (!ctx.isCurrent()) return;
  const cams = camsRes.cameras || [];
  const camById = cameraMap(cams);
  let period = sessionStorage.getItem("nvr-events-period") || "24h";
  let cameraId = sessionStorage.getItem("nvr-events-camera") || "";
  if (!cams.some((c) => c.id === cameraId) && cameraId) cameraId = "";

  view.innerHTML = `${pageLead("ONVIF-события движения. Если камера не поддерживает ONVIF-события, здесь останутся только записи других камер.", `<button type="button" class="btn btn--sm" data-events-refresh>${icon("refresh", 15)}Обновить</button>`)}
    <div class="panel">
      <div class="panel-head">
        <div class="row">
          <label class="field" style="min-width:130px"><span class="field-label">Период</span><select id="eventsPeriod"><option value="24h"${period === "24h" ? " selected" : ""}>24 часа</option><option value="7d"${period === "7d" ? " selected" : ""}>7 дней</option><option value="30d"${period === "30d" ? " selected" : ""}>30 дней</option></select></label>
          <label class="field" style="min-width:180px"><span class="field-label">Камера</span><select id="eventsCamera">${optionList(cams, cameraId, "Все камеры")}</select></label>
        </div>
        <span class="small faint" id="eventsCount"></span>
      </div>
      <div id="eventsBody">${loadingBlock("Загрузка событий")}</div>
    </div>`;

  async function loadEvents() {
    const body = view.querySelector("#eventsBody");
    const count = view.querySelector("#eventsCount");
    if (!body) return;
    body.innerHTML = loadingBlock("Загрузка событий");
    const days = period === "7d" ? 7 : period === "30d" ? 30 : 1;
    const to = new Date();
    const from = new Date(to.getTime() - days * 86400000);
    const q = new URLSearchParams({ from: from.toISOString(), to: to.toISOString(), limit: "500" });
    if (cameraId) q.set("camera", cameraId);
    try {
      const res = await api(`/api/events?${q.toString()}`);
      if (!ctx.isCurrent() || !body.isConnected) return;
      const events = res.events || [];
      if (count) count.textContent = `${events.length} ${events.length === 1 ? "событие" : "событий"}`;
      if (events.length === 0) {
        body.innerHTML = emptyBlock("events", "Событий за период нет", "Проверьте, что камера поддерживает ONVIF-события и подписка активна в карточке камеры.", "");
        return;
      }
      const rows = events.map((e) => {
        const start = new Date(e.start);
        const end = e.active ? new Date() : new Date(e.end || e.start);
        const dur = Math.max(0, (end - start) / 1000);
        const date = localDateString(start);
        const link = `/archive?camera=${encodeURIComponent(e.camera_id)}&date=${date}&t=${encodeURIComponent(`${String(start.getHours()).padStart(2, "0")}:${String(start.getMinutes()).padStart(2, "0")}:${String(start.getSeconds()).padStart(2, "0")}`)}`;
        return `<tr>
          <td class="num">${fmtDateTime(e.start)}</td>
          <td>${fmtDateTime(e.end || (e.active ? new Date() : e.start))}</td>
          <td>${esc(cameraLabel(camById, e.camera_id))}</td>
          <td>Движение</td>
          <td class="num">${fmtDuration(dur)}</td>
          <td>${e.active ? badge("warn", "идёт", true) : badge("neutral", "завершено")}</td>
          <td><div class="cell-actions">${e.active ? "" : `<a class="btn btn--sm btn--ghost" href="${link}" data-link>${icon("play", 14)}Архив</a>`}</div></td>
        </tr>`;
      }).join("");
      body.innerHTML = `<div class="table-wrap"><table class="table"><thead><tr><th>Начало</th><th>Конец</th><th>Камера</th><th>Тип</th><th>Длительность</th><th>Статус</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>`;
    } catch (err) {
      if (!ctx.isCurrent() || !body.isConnected) return;
      body.innerHTML = errorBlock(err);
      const retry = body.querySelector("[data-retry-page]");
      if (retry) retry.addEventListener("click", loadEvents);
    }
  }

  view.querySelector("#eventsPeriod").addEventListener("change", (e) => {
    period = e.target.value;
    sessionStorage.setItem("nvr-events-period", period);
    loadEvents();
  });
  view.querySelector("#eventsCamera").addEventListener("change", (e) => {
    cameraId = e.target.value;
    sessionStorage.setItem("nvr-events-camera", cameraId);
    loadEvents();
  });
  view.querySelector("[data-events-refresh]").addEventListener("click", loadEvents);
  await loadEvents();
}

async function renderArchive(view, ctx) {
  const [camsRes, storageRes] = await Promise.all([api("/api/cameras"), api("/api/storage")]);
  if (!ctx.isCurrent()) return;
  const cameras = camsRes.cameras || [];
  const camById = cameraMap(cameras);
  const archiveCams = (storageRes.archive && storageRes.archive.cameras) || [];
  const allCams = cameras.map((c) => ({ id: c.id, name: c.name }));
  for (const a of archiveCams) {
    if (!camById.has(a.camera_id)) {
      const orphan = { id: a.camera_id, name: `Без камеры (${a.camera_id})` };
      allCams.push(orphan);
      camById.set(orphan.id, orphan);
    }
  }
  const colorIndex = new Map(allCams.map((c, i) => [c.id, i]));
  const params = new URLSearchParams(location.search);
  const hasCamParam = params.has("camera");
  let cameraId = hasCamParam ? (params.get("camera") || "") : (allCams[0] ? allCams[0].id : "");
  if (cameraId && !allCams.some((c) => c.id === cameraId)) cameraId = "";
  let dateStr = params.get("date") || localDateString();
  if (!dayBounds(dateStr)) dateStr = localDateString();
  let pendingT = params.get("t") || "";
  let segments = [];
  let selectedId = null;
  let selectedSet = new Set();
  let tlWindow = 24;
  let tlStartHour = 0;
  let tlWinStart = 0;
  let tlWinEnd = 0;
  let loadSeq = 0;

  view.innerHTML = `${pageLead("Поиск по дате, времени и камере. Видео в оригинальных сегментах записано без перекодирования; при необходимости браузер можно переключить на транскодирование H.265.", "")}
    <div class="panel panel--pad" style="margin-bottom:16px">
      <div class="export-row" style="align-items:flex-end">
        <label class="field" style="flex:1 1 190px"><span class="field-label">Камера</span><select id="archCamera"><option value=""${cameraId === "" ? " selected" : ""}>Все камеры</option>${allCams.map((c) => `<option value="${esc(c.id)}"${c.id === cameraId ? " selected" : ""}>${esc(c.name)}</option>`).join("")}</select></label>
        <label class="field" style="flex:0 1 180px"><span class="field-label">Дата</span><input type="date" id="archDate" value="${esc(dateStr)}"></label>
        <button type="button" class="btn" id="archPrev" aria-label="Предыдущий день">${icon("chevron-left", 16)}</button>
        <button type="button" class="btn" id="archNext" aria-label="Следующий день">${icon("chevron-right", 16)}</button>
        <button type="button" class="btn" id="archToday">Сегодня</button>
        <button type="button" class="btn btn--primary" id="archRefresh">${icon("refresh", 15)}Показать</button>
      </div>
      <div class="row mt-12"><span class="small faint" id="archDayStats">Загрузка...</span></div>
    </div>
    <div class="archive-top">
      <div class="panel">
        <div class="player-frame" id="archPlayer"><div class="player-placeholder">${icon("play", 30)}<strong>Фрагмент не выбран</strong><span>Нажмите на отметку шкалы или выберите сегмент в таблице.</span></div></div>
        <div class="player-meta"><div class="row"><strong id="archPlayerTitle">Плеер</strong><span class="mono" id="archPlayerTime"></span></div><a class="btn btn--sm hidden" id="archDownload" href="#" download>${icon("download", 15)}Скачать оригинал</a></div>
      </div>
      <div class="panel">
        <div class="panel-head"><h3 class="panel-title">Фрагмент</h3></div>
        <div class="panel-body" id="archInfo"><p class="small muted mb-0">Сведения появятся после выбора записи.</p></div>
      </div>
    </div>
    <div class="panel mt-16">
      <div class="panel-head"><div><h3 class="panel-title">Шкала архива</h3><div class="panel-sub">Нажмите на шкалу в нужный момент, чтобы открыть запись в плеере</div></div><div class="legend" id="archLegend"></div></div>
      <div class="panel-body"><div id="archTlControls" class="row row--between" style="margin-bottom:10px"></div><div id="archTimeline">${loadingBlock("Загрузка архива")}</div></div>
    </div>
    <div class="panel mt-16">
      <div class="panel-head"><div><h3 class="panel-title">Сегменты</h3><div class="panel-sub" id="archTableCount"></div></div><button type="button" class="btn btn--sm btn--primary" id="archExportSelected" disabled>${icon("download", 15)}Скачать выбранные <span id="archSelectedCount"></span></button></div>
      <div id="archTable"></div>
      <div class="panel-body" style="border-top:1px solid var(--line)">
        <form id="archRangeForm" class="export-row">
          <label class="field"><span class="field-label">Интервал с</span><input type="time" id="archFromTime" value="00:00" step="1" required></label>
          <label class="field"><span class="field-label">по</span><input type="time" id="archToTime" value="23:59" step="1" required></label>
          <button type="submit" class="btn btn--sm" id="archRangeBtn">${icon("download", 15)}Скачать интервал камеры</button>
          <span class="small faint" id="archRangeHint">Для экспорта интервала выберите одну камеру. Максимум 12 часов.</span>
        </form>
      </div>
    </div>`;

  const el = {
    cam: view.querySelector("#archCamera"),
    date: view.querySelector("#archDate"),
    stats: view.querySelector("#archDayStats"),
    player: view.querySelector("#archPlayer"),
    title: view.querySelector("#archPlayerTitle"),
    time: view.querySelector("#archPlayerTime"),
    download: view.querySelector("#archDownload"),
    info: view.querySelector("#archInfo"),
    legend: view.querySelector("#archLegend"),
    timeline: view.querySelector("#archTimeline"),
    tlControls: view.querySelector("#archTlControls"),
    table: view.querySelector("#archTable"),
    tableCount: view.querySelector("#archTableCount"),
    exportSelected: view.querySelector("#archExportSelected"),
    selectedCount: view.querySelector("#archSelectedCount"),
    rangeForm: view.querySelector("#archRangeForm"),
    rangeBtn: view.querySelector("#archRangeBtn"),
    rangeHint: view.querySelector("#archRangeHint"),
  };

  function updateUrl(includeTime) {
    const q = new URLSearchParams();
    q.set("camera", cameraId);
    q.set("date", dateStr);
    if (includeTime && selectedId) {
      const seg = segments.find((s) => s.id === selectedId);
      if (seg) q.set("t", fmtClock(seg.start));
    }
    history.replaceState({}, "", `/archive?${q.toString()}`);
  }

  function cameraColor(id) {
    const idx = colorIndex.get(id);
    return CAMERA_COLORS[(idx == null ? 0 : idx) % CAMERA_COLORS.length];
  }

  function renderPlayerPlaceholder(text = "Фрагмент не выбран") {
    el.player.innerHTML = `<div class="player-placeholder">${icon("play", 30)}<strong>${esc(text)}</strong><span>Нажмите на отметку шкалы или выберите сегмент в таблице.</span></div>`;
    el.title.textContent = "Плеер";
    el.time.textContent = "";
    el.download.classList.add("hidden");
  }

  function renderInfo(seg) {
    if (!seg) {
      el.info.innerHTML = `<p class="small muted mb-0">Сведения появятся после выбора записи.</p>`;
      return;
    }
    const cam = camById.get(seg.camera_id);
    const dur = Math.max(0, (new Date(seg.end) - new Date(seg.start)) / 1000);
    el.info.innerHTML = `<h3 class="panel-title" style="font-size:14px">${esc(cam ? cam.name : cameraLabel(camById, seg.camera_id))}</h3>
      <dl class="kv mt-12">
        <dt>Начало</dt><dd class="num">${fmtDateTime(seg.start)}</dd>
        <dt>Конец</dt><dd class="num">${seg.ongoing ? "записывается" : fmtDateTime(seg.end)}</dd>
        <dt>Длительность</dt><dd class="num">${fmtDuration(dur)}</dd>
        <dt>Размер</dt><dd class="num">${fmtBytes(seg.size)}</dd>
        <dt>Сегмент</dt><dd class="mono">${esc(String(seg.id).slice(0, 12))}</dd>
      </dl>
      ${seg.ongoing ? `<p class="h265-note">Сегмент ещё записывается. Оригинал можно скачать, но его конец будет неполным.</p>` : ""}
      <p class="h265-note" id="h265Note" hidden>Браузер не воспроизвёл оригинал. Включено транскодирование H.265 в H.264 на роутере: это временная нагрузка на CPU, оригинал в архиве не изменяется.</p>`;
  }

  function markSelection() {
    el.timeline.querySelectorAll(".tl-seg").forEach((b) => b.classList.toggle("selected", b.dataset.seg === selectedId));
    view.querySelectorAll("[data-row-seg]").forEach((row) => row.classList.toggle("is-selected", row.dataset.rowSeg === selectedId));
  }

  function selectSegment(id, viaTimeline = false) {
    const seg = segments.find((s) => s.id === id);
    if (!seg) return;
    selectedId = id;
    markSelection();
    el.title.textContent = cameraLabel(camById, seg.camera_id);
    el.time.textContent = `${fmtClock(seg.start)} - ${seg.ongoing ? "сейчас" : fmtClock(seg.end)}`;
    el.download.href = `/api/archive/segment/${encodeURIComponent(seg.id)}/download`;
    el.download.classList.remove("hidden");
    renderInfo(seg);
    updateUrl(true);
    el.player.innerHTML = "";
    const video = document.createElement("video");
    video.controls = true;
    video.autoplay = true;
    video.playsInline = true;
    video.preload = "auto";
    let triedTranscode = false;
    const tryTranscode = () => {
      if (triedTranscode) return false;
      triedTranscode = true;
      const note = el.info.querySelector("#h265Note");
      if (note) note.hidden = false;
      video.src = `/api/archive/segment/${encodeURIComponent(seg.id)}/play?transcode=1`;
      video.load();
      video.play().catch(() => {});
      return true;
    };
    video.addEventListener("error", () => {
      if (tryTranscode()) return;
      el.player.innerHTML = `<div class="player-placeholder">${icon("camera-off", 30)}<strong>Плеер не смог воспроизвести фрагмент</strong><span>Скачайте оригинальный файл или повторите позже. Если запись ещё идёт, дождитесь завершения сегмента.</span></div>`;
    });
    video.src = `/api/archive/segment/${encodeURIComponent(seg.id)}/play`;
    el.player.appendChild(video);
    video.play().catch(() => {});
    if (viaTimeline) el.player.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  function renderTimeline() {
    const bounds = dayBounds(dateStr);
    if (!bounds) return;
    const dayStart = bounds.start.getTime();
    const dayEnd = bounds.end.getTime();
    const now = Date.now();
    if (tlWindow === 24) tlStartHour = 0;
    tlStartHour = clamp(tlStartHour, 0, Math.max(0, 24 - tlWindow));
    const winStart = dayStart + tlStartHour * 3600000;
    const winEnd = Math.min(dayEnd, winStart + tlWindow * 3600000);
    tlWinStart = winStart;
    tlWinEnd = winEnd;
    const span = Math.max(1, winEnd - winStart);
    const nowPct = now > winStart && now < winEnd ? ((now - winStart) / span) * 100 : null;
    const windowSegs = segments.filter((seg) => new Date(seg.start).getTime() < winEnd && new Date(seg.end).getTime() > winStart);
    const groups = new Map();
    for (const seg of windowSegs) {
      if (!groups.has(seg.camera_id)) groups.set(seg.camera_id, []);
      groups.get(seg.camera_id).push(seg);
    }
    const ids = [...groups.keys()].sort((a, b) => (colorIndex.get(a) ?? 999) - (colorIndex.get(b) ?? 999));
    el.legend.innerHTML = ids.map((id) => `<span><i class="${cameraColor(id)}"></i>${esc(cameraLabel(camById, id))}</span>`).join("");
    if (segments.length === 0) {
      el.tlControls.innerHTML = "";
      el.timeline.innerHTML = emptyBlock("archive", "За выбранный день записей нет", "Измените дату или проверьте, включена ли запись камеры.", "");
      return;
    }
    const endLabel = winEnd >= dayEnd ? "24:00" : fmtTimeShort(new Date(winEnd));
    el.tlControls.innerHTML = `<div class="row"><span class="small faint">Окно</span><div class="segmented" role="group" aria-label="Масштаб шкалы">${[24, 6, 1].map((h) => `<button type="button" data-zoom="${h}" class="${h === tlWindow ? "active" : ""}">${h === 24 ? "24 ч" : `${h} ч`}</button>`).join("")}</div></div><div class="row"><button type="button" class="icon-btn" data-win-prev aria-label="Предыдущее окно" ${tlStartHour <= 0 ? "disabled" : ""}>${icon("chevron-left", 16)}</button><span class="small mono">${fmtTimeShort(new Date(winStart))} - ${endLabel}</span><button type="button" class="icon-btn" data-win-next aria-label="Следующее окно" ${winEnd >= dayEnd ? "disabled" : ""}>${icon("chevron-right", 16)}</button></div>`;
    if (windowSegs.length === 0) {
      el.timeline.innerHTML = `<div class="timeline">${emptyBlock("archive", "В этом окне записей нет", "Выберите другое окно шкалы или вернитесь к суткам.", "")}</div>`;
      return;
    }
    const rows = ids.map((id) => {
      const blocks = groups.get(id).map((seg) => {
        const start = Math.max(winStart, new Date(seg.start).getTime());
        const end = Math.min(winEnd, new Date(seg.end).getTime());
        const left = clamp(((start - winStart) / span) * 100, 0, 100);
        const width = Math.max(0, clamp(((end - start) / span) * 100, 0, 100 - left));
        const title = `${fmtClock(seg.start)} - ${seg.ongoing ? "сейчас" : fmtClock(seg.end)} · ${fmtDuration((new Date(seg.end) - new Date(seg.start)) / 1000)}`;
        return `<button type="button" class="tl-seg ${cameraColor(id)}" style="left:${left.toFixed(4)}%;width:${width.toFixed(4)}%" data-seg="${esc(seg.id)}" title="${esc(title)}" aria-label="${esc(title)}"></button>`;
      }).join("");
      return `<div class="tl-row" data-tl-camera="${esc(id)}"><div class="tl-label" title="${esc(cameraLabel(camById, id))}">${esc(cameraLabel(camById, id))}</div><div class="tl-track" data-tl-track>${blocks}${nowPct != null ? `<span class="tl-now" style="left:${nowPct.toFixed(4)}%" title="Сейчас"></span>` : ""}</div></div>`;
    }).join("");
    const marks = [0, 0.25, 0.5, 0.75, 1].map((f) => {
      const ms = winStart + span * f;
      return `<span>${f === 1 && winEnd >= dayEnd ? "24:00" : fmtTimeShort(new Date(Math.min(ms, winEnd)))}</span>`;
    }).join("");
    el.timeline.innerHTML = `<div class="timeline">${rows}<div class="tl-hours"><span></span><div class="tl-hour-marks">${marks}</div></div></div>`;
    markSelection();
  }

  function updateSelectedUi() {
    el.selectedCount.textContent = selectedSet.size ? `(${selectedSet.size})` : "";
    el.exportSelected.disabled = selectedSet.size === 0;
  }

  function renderTable() {
    const visible = segments.slice(0, 400);
    el.tableCount.textContent = segments.length > 400 ? `Показаны первые 400 из ${segments.length}; для остальных используйте экспорт интервала` : `${segments.length} ${segments.length === 1 ? "сегмент" : "сегментов"}`;
    if (segments.length === 0) {
      el.table.innerHTML = `<div class="panel-body">${emptyBlock("archive", "Сегментов нет", "За выбранный день и камеру записи не найдены.", "")}</div>`;
      updateSelectedUi();
      return;
    }
    const rows = visible.map((seg) => {
      const cam = camById.get(seg.camera_id);
      const duration = (new Date(seg.end) - new Date(seg.start)) / 1000;
      return `<tr data-row-seg="${esc(seg.id)}">
        <td><input type="checkbox" data-select-seg="${esc(seg.id)}" aria-label="Выбрать сегмент ${esc(fmtClock(seg.start))}" ${seg.ongoing ? "disabled" : ""} ${selectedSet.has(seg.id) ? "checked" : ""}></td>
        <td class="num">${fmtClock(seg.start)} - ${seg.ongoing ? "сейчас" : fmtClock(seg.end)}</td>
        <td>${esc(cam ? cam.name : cameraLabel(camById, seg.camera_id))}</td>
        <td class="num">${fmtDuration(duration)}</td>
        <td class="num">${fmtBytes(seg.size)}</td>
        <td>${seg.ongoing ? badge("warn", "запись", true) : badge("neutral", "готов")}</td>
        <td><div class="cell-actions"><button type="button" class="btn btn--sm btn--ghost" data-view-seg="${esc(seg.id)}">${icon("play", 14)}Смотреть</button><a class="btn btn--sm btn--ghost" href="/api/archive/segment/${encodeURIComponent(seg.id)}/download" download title="Скачать оригинал">${icon("download", 14)}</a></div></td>
      </tr>`;
    }).join("");
    el.table.innerHTML = `<div class="table-wrap" style="max-height:460px;overflow:auto"><table class="table"><thead><tr><th style="width:36px"></th><th>Время (локальное)</th><th>Камера</th><th>Длительность</th><th>Размер</th><th>Статус</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>${segments.length > 400 ? `<p class="table-note">Таблица ограничена 400 сегментами для скорости интерфейса. Шкала и плеер работают со всем днём.</p>` : ""}`;
    updateSelectedUi();
    markSelection();
  }

  function selectClosestFromTime(timeStr) {
    const m = /^(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(timeStr || "");
    const bounds = dayBounds(dateStr);
    if (!m || !bounds || segments.length === 0) return;
    const target = new Date(bounds.start.getFullYear(), bounds.start.getMonth(), bounds.start.getDate(), Number(m[1]), Number(m[2]), Number(m[3] || 0)).getTime();
    const inRange = segments.filter((s) => new Date(s.start).getTime() <= target && new Date(s.end).getTime() >= target);
    const pool = inRange.length ? inRange : segments.filter((s) => new Date(s.start).getTime() >= target);
    const pick = (inRange.length ? inRange : pool.length ? pool : segments).slice().sort((a, b) => Math.abs(new Date(a.start).getTime() - target) - Math.abs(new Date(b.start).getTime() - target))[0];
    if (pick) selectSegment(pick.id);
  }

  async function loadDay() {
    const my = ++loadSeq;
    selectedId = null;
    selectedSet.clear();
    updateSelectedUi();
    el.timeline.innerHTML = loadingBlock("Загрузка архива");
    el.table.innerHTML = loadingBlock("Загрузка сегментов");
    el.legend.innerHTML = "";
    el.tableCount.textContent = "";
    renderPlayerPlaceholder();
    renderInfo(null);
    el.rangeBtn.disabled = cameraId === "";
    el.rangeHint.textContent = cameraId === "" ? "Для экспорта интервала выберите одну камеру. Максимум 12 часов." : "Экспорт идёт без перекодирования видео. Максимум 12 часов.";
    updateUrl(false);
    const bounds = dayBounds(dateStr);
    if (!bounds) return;
    const q = new URLSearchParams({ from: bounds.start.toISOString(), to: bounds.end.toISOString() });
    if (cameraId) q.set("camera", cameraId);
    try {
      const res = await api(`/api/archive?${q.toString()}`);
      if (my !== loadSeq || !ctx.isCurrent()) return;
      segments = res.segments || [];
      const duration = segments.reduce((sum, s) => sum + Math.max(0, (new Date(s.end) - new Date(s.start)) / 1000), 0);
      const totalSize = segments.reduce((sum, s) => sum + (s.size || 0), 0);
      el.stats.textContent = `${segments.length} ${segments.length === 1 ? "сегмент" : "сегментов"} · ${fmtDuration(duration)} записи · ${fmtBytes(totalSize)}${res.truncated ? " · ответ ограничен 5000 сегментами" : ""}`;
      renderTimeline();
      renderTable();
      if (pendingT) {
        selectClosestFromTime(pendingT);
        pendingT = "";
      }
    } catch (err) {
      if (my !== loadSeq || !ctx.isCurrent()) return;
      el.timeline.innerHTML = errorBlock(err);
      el.table.innerHTML = "";
      el.stats.textContent = "Ошибка загрузки";
      const retry = el.timeline.querySelector("[data-retry-page]");
      if (retry) retry.addEventListener("click", loadDay);
    }
  }

  function setDate(next) {
    const b = dayBounds(next);
    if (!b) return;
    dateStr = next;
    el.date.value = dateStr;
    pendingT = "";
    loadDay();
  }

  el.cam.addEventListener("change", () => {
    cameraId = el.cam.value;
    pendingT = "";
    loadDay();
  });
  el.date.addEventListener("change", () => setDate(el.date.value));
  view.querySelector("#archPrev").addEventListener("click", () => {
    const b = dayBounds(dateStr);
    const d = new Date(b.start.getFullYear(), b.start.getMonth(), b.start.getDate() - 1);
    setDate(localDateString(d));
  });
  view.querySelector("#archNext").addEventListener("click", () => {
    const b = dayBounds(dateStr);
    const d = new Date(b.start.getFullYear(), b.start.getMonth(), b.start.getDate() + 1);
    setDate(localDateString(d));
  });
  view.querySelector("#archToday").addEventListener("click", () => setDate(localDateString()));
  view.querySelector("#archRefresh").addEventListener("click", loadDay);
  el.tlControls.addEventListener("click", (ev) => {
    const zoom = ev.target.closest("[data-zoom]");
    if (zoom) {
      const nextWindow = Number(zoom.dataset.zoom);
      const center = tlStartHour + tlWindow / 2;
      tlWindow = nextWindow;
      if (tlWindow === 24) {
        tlStartHour = 0;
      } else {
        const candidate = Math.floor((center - tlWindow / 2) / tlWindow) * tlWindow;
        tlStartHour = clamp(candidate, 0, 24 - tlWindow);
      }
      renderTimeline();
      return;
    }
    if (ev.target.closest("[data-win-prev]")) {
      tlStartHour = Math.max(0, tlStartHour - tlWindow);
      renderTimeline();
      return;
    }
    if (ev.target.closest("[data-win-next]")) {
      tlStartHour = Math.min(24 - tlWindow, tlStartHour + tlWindow);
      renderTimeline();
    }
  });
  el.timeline.addEventListener("click", (ev) => {
    const btn = ev.target.closest("[data-seg]");
    if (btn) {
      selectSegment(btn.dataset.seg, true);
      return;
    }
    const track = ev.target.closest("[data-tl-track]");
    const row = track ? track.closest("[data-tl-camera]") : null;
    if (!track || !row) return;
    const rect = track.getBoundingClientRect();
    const ratio = clamp((ev.clientX - rect.left) / Math.max(1, rect.width), 0, 1);
    const targetMs = tlWinStart + ratio * (tlWinEnd - tlWinStart);
    const camID = row.dataset.tlCamera;
    const pick = segments.find((s) => s.camera_id === camID && new Date(s.start).getTime() <= targetMs && new Date(s.end).getTime() >= targetMs);
    if (pick) selectSegment(pick.id, true);
    else toast("В этот момент записей нет", "info", 2500);
  });
  el.table.addEventListener("click", (ev) => {
    const viewBtn = ev.target.closest("[data-view-seg]");
    if (viewBtn) selectSegment(viewBtn.dataset.viewSeg);
  });
  el.table.addEventListener("change", (ev) => {
    const box = ev.target.closest("[data-select-seg]");
    if (!box) return;
    if (box.checked) selectedSet.add(box.dataset.selectSeg);
    else selectedSet.delete(box.dataset.selectSeg);
    updateSelectedUi();
  });
  el.exportSelected.addEventListener("click", async () => {
    if (selectedSet.size === 0) return;
    const btn = el.exportSelected;
    const old = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = `<span class="spinner" style="width:13px;height:13px;border-width:2px"></span>Подготовка...`;
    try {
      const blob = await apiBlob("/api/archive/export", { method: "POST", body: { ids: [...selectedSet] } });
      downloadBlob(blob, `nvr-export-${dateStr}.mp4`);
      toast("Файл сформирован", "ok");
    } catch (err) {
      toast(humanError(err), "error");
    } finally {
      btn.innerHTML = old;
      updateSelectedUi();
    }
  });
  el.rangeForm.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    if (!cameraId) {
      toast("Для экспорта интервала выберите одну камеру", "warn");
      return;
    }
    const bounds = dayBounds(dateStr);
    if (!bounds) return;
    const [fh, fm] = view.querySelector("#archFromTime").value.split(":").map(Number);
    const [th, tm] = view.querySelector("#archToTime").value.split(":").map(Number);
    const from = new Date(bounds.start.getFullYear(), bounds.start.getMonth(), bounds.start.getDate(), fh, fm, 0, 0);
    const to = new Date(bounds.start.getFullYear(), bounds.start.getMonth(), bounds.start.getDate(), th, tm, 0, 0);
    if (!(from < to)) {
      toast("Время окончания должно быть позже времени начала", "warn");
      return;
    }
    const btn = el.rangeBtn;
    const old = btn.innerHTML;
    btn.disabled = true;
    btn.innerHTML = `<span class="spinner" style="width:13px;height:13px;border-width:2px"></span>Подготовка...`;
    try {
      const blob = await apiBlob("/api/archive/export", { method: "POST", body: { camera_id: cameraId, from: from.toISOString(), to: to.toISOString() } });
      downloadBlob(blob, `nvr-${dateStr}-${view.querySelector("#archFromTime").value.replace(":", "")}-${view.querySelector("#archToTime").value.replace(":", "")}.mp4`);
      toast("Файл сформирован", "ok");
    } catch (err) {
      toast(humanError(err), "error");
    } finally {
      btn.innerHTML = old;
      btn.disabled = cameraId === "";
    }
  });

  await loadDay();
}

async function renderCameras(view, ctx) {
  let thumbRetries = 0;
  async function load(initial = false) {
    if (!initial) view.innerHTML = loadingBlock("Загрузка камер");
    const [res, sys] = await Promise.all([api("/api/cameras"), api("/api/system/status")]);
    if (!ctx.isCurrent()) return;
    const cams = res.cameras || [];
    const liveReady = !!(sys.live && sys.live.ready);
    const isAdmin = state.user && state.user.role === "admin";
    const actions = `${isAdmin ? `<button type="button" class="btn btn--primary btn--sm" data-add-camera>${icon("plus", 15)}Добавить камеру</button><button type="button" class="btn btn--sm" data-discover-camera>${icon("search", 15)}Найти ONVIF</button>` : ""}<button type="button" class="btn btn--sm${isAdmin ? "" : " btn--primary"}" data-refresh-cameras>${icon("refresh", 15)}Обновить</button>`;
    const lead = `<div class="page-head"><p>Подключение камер по ONVIF или RTSP, параметры потоков, записи и PTZ. Пароли и RTSP URL с учётными данными хранятся в зашифрованном виде.</p><div class="page-actions">${actions}</div></div>`;
    if (cams.length === 0) {
      view.innerHTML = `${lead}${emptyBlock("cameras", "Камеры не добавлены", "Добавьте камеру по ONVIF (с автоматическим поиском в локальной сети) или укажите RTSP URL вручную.", isAdmin ? `<button type="button" class="btn btn--primary btn--sm" data-add-camera>${icon("plus", 15)}Добавить камеру</button>` : "")}`;
    } else {
      const rows = cams.map((cam) => {
        const probe = cam.runtime && cam.runtime.probe ? cam.runtime.probe : {};
        const recActive = !!(cam.recorder && cam.recorder.state === "recording");
        const probeErr = !!(cam.runtime && cam.runtime.probe_error && !recActive);
        const profile = cam.onvif && Array.isArray(cam.onvif.profiles)
          ? (cam.onvif.profiles.find((p) => p.token === cam.onvif.main_profile) || cam.onvif.profiles[0])
          : null;
        const profileText = profile && profile.encoding
          ? `${String(profile.encoding).toUpperCase()} · ${profile.width || "?"}×${profile.height || "?"} · ${Math.round(Number(profile.fps) || 0)} fps${profile.bitrate > 0 ? ` · ${fmtBps(profile.bitrate)}` : ""}`
          : "";
        const probeText = probeErr
          ? "ошибка проверки"
          : probe.codec
            ? `${String(probe.codec).toUpperCase()} · ${probe.width || "?"}×${probe.height || "?"} · ${Math.round(Number(probe.fps) || 0)} fps${probe.bitrate > 0 ? ` · ${fmtBps(probe.bitrate)}` : ""}`
            : profileText || "ещё не проверялся";
        const rec = cam.recorder ? recorderState(cam.recorder.state) : { label: cameraStateLabel(cam), tone: cameraTone(cam) };
        const ev = eventState(cam.runtime ? cam.runtime.event_state : "none");
        const thumb = liveReady && cam.enabled && cam.has_main_url
          ? `<img src="/live/api/frame.jpeg?src=${encodeURIComponent(cam.id)}&_=${Date.now()}" alt="" loading="lazy" data-cam-thumb>`
          : "";
        const errors = [];
        if (cam.recorder && cam.recorder.last_error) errors.push(`Запись: ${cam.recorder.last_error}`);
        if (probeErr) errors.push(`Проверка потока: ${cam.runtime.probe_error}`);
        if (cam.record_mode === "motion" && cam.runtime && cam.runtime.event_state !== "subscribed") errors.push("Режим движения не получает ONVIF-события");
        if (cam.runtime && cam.runtime.event_error) errors.push(`События: ${cam.runtime.event_error}`);
        const actionsRow = isAdmin
          ? `<button type="button" class="btn btn--sm btn--ghost" data-edit-camera="${esc(cam.id)}">${icon("edit", 14)}Изменить</button>
             <button type="button" class="btn btn--sm btn--ghost" data-probe-camera="${esc(cam.id)}">${icon("monitor", 14)}Проверить</button>
             ${cam.onvif && cam.onvif.has_ptz ? `<button type="button" class="btn btn--sm btn--ghost" data-ptz-camera="${esc(cam.id)}">${icon("settings", 14)}PTZ</button>` : ""}
             <button type="button" class="btn btn--sm btn--ghost" data-delete-camera="${esc(cam.id)}" style="color:var(--danger)">${icon("trash", 14)}Удалить</button>`
          : "";
        return `<div class="camera-row" data-camera-row="${esc(cam.id)}">
          <div class="camera-thumb"><div class="preview-fallback">${icon("camera-off", 24)}</div>${thumb}</div>
          <div class="camera-info">
            <div class="camera-name"><strong>${esc(cam.name)}</strong>${badge(cam.enabled ? "info" : "neutral", cam.enabled ? "включена" : "выключена")}${badge(rec.tone, rec.label, true)}${badge("neutral", cam.source === "onvif" ? "ONVIF" : "RTSP")}${cam.enabled && cam.online ? badge("ok", "онлайн") : cam.enabled ? badge("warn", "нет связи") : ""}</div>
            <div class="camera-sub">${esc(cam.id)} · ${cam.source === "onvif" ? "ONVIF" : "RTSP"}${cam.onvif && cam.onvif.host ? ` · ${esc(cam.onvif.host)}` : ""}</div>
            <div class="camera-meta">
              <div class="meta-item"><span class="meta-label">Поток</span><span class="meta-value">${esc(probeText)}</span></div>
              <div class="meta-item"><span class="meta-label">Запись</span><span class="meta-value">${esc(recordModeLabel(cam.record_mode))} · ${cam.retention_days} дн.</span></div>
              <div class="meta-item"><span class="meta-label">Live</span><span class="meta-value">${cam.live_stream === "main" ? "основной поток" : "дополнительный поток"}</span></div>
              <div class="meta-item"><span class="meta-label">События</span><span class="meta-value">${esc(ev.label)}</span></div>
              ${cam.recorder && cam.recorder.restarts > 0 ? `<div class="meta-item"><span class="meta-label">Переподключений</span><span class="meta-value">${cam.recorder.restarts}</span></div>` : ""}
            </div>
            ${errors.length ? `<div class="camera-error">${errors.map((e) => `<div>${esc(e)}</div>`).join("")}</div>` : ""}
          </div>
          <div class="camera-actions">${actionsRow}</div>
        </div>`;
      }).join("");
      view.innerHTML = `${lead}<div class="panel"><div class="camera-list">${rows}</div></div>`;
    }
    view.querySelectorAll("[data-cam-thumb]").forEach((img) => img.addEventListener("error", () => img.remove()));
    view.querySelectorAll("[data-add-camera]").forEach((b) => b.addEventListener("click", () => openCameraDialog(null, { onSaved: () => load() })));
    view.querySelectorAll("[data-discover-camera]").forEach((b) => b.addEventListener("click", () => openCameraDialog(null, { discover: true, onSaved: () => load() })));
    const refresh = view.querySelector("[data-refresh-cameras]");
    if (refresh) refresh.addEventListener("click", () => load(false).catch((err) => toast(humanError(err), "error")));
    view.querySelectorAll("[data-edit-camera]").forEach((b) => {
      b.addEventListener("click", () => {
        const cam = cams.find((c) => c.id === b.dataset.editCamera);
        if (cam) openCameraDialog(cam, { onSaved: () => load() });
      });
    });
    view.querySelectorAll("[data-probe-camera]").forEach((b) => {
      b.addEventListener("click", async () => {
        const btn = b;
        setBusy(btn, true, "Проверка...");
        try {
          const res = await api(`/api/cameras/${encodeURIComponent(btn.dataset.probeCamera)}/probe`, { method: "POST" });
          const p = res.runtime && res.runtime.probe ? res.runtime.probe : {};
          toast(`Поток доступен: ${(p.codec || "?").toUpperCase()}, ${p.width}×${p.height}, ${Math.round(p.fps || 0)} fps`, "ok");
          await load();
        } catch (err) {
          toast(humanError(err), "error", 7000);
          setBusy(btn, false);
        }
      });
    });
    view.querySelectorAll("[data-ptz-camera]").forEach((b) => {
      b.addEventListener("click", () => {
        const cam = cams.find((c) => c.id === b.dataset.ptzCamera);
        if (cam) openPtzDialog(cam);
      });
    });
    view.querySelectorAll("[data-delete-camera]").forEach((b) => {
      b.addEventListener("click", async () => {
        const cam = cams.find((c) => c.id === b.dataset.deleteCamera);
        if (!cam) return;
        const res = await confirmDialog({
          title: "Удалить камеру?",
          message: `Камера "${cam.name}" будет удалена из NVR Manager. Запись и live для неё остановятся.`,
          confirmLabel: "Удалить камеру",
          danger: true,
          checkboxLabel: "Удалить также все архивные записи этой камеры",
        });
        if (!res.confirmed) return;
        try {
          const out = await api(`/api/cameras/${encodeURIComponent(cam.id)}?delete_files=${res.checked ? "true" : "false"}`, { method: "DELETE" });
          if (out && out.warning) toast(out.warning, "warn", 8000);
          else toast(`Камера "${cam.name}" удалена`, "ok");
          await load();
        } catch (err) {
          toast(humanError(err), "error", 8000);
        }
      });
    });
    const hasProbeTime = (cam) => !!(cam.runtime && cam.runtime.probe_at && new Date(cam.runtime.probe_at).getFullYear() > 2000);
    const needsProbe = cams.some((cam) => cam.enabled && !hasProbeTime(cam));
    if (liveReady && !needsProbe) {
      thumbRetries = 0;
    } else if (((!liveReady && sys.live && sys.live.enabled) || needsProbe) && thumbRetries < 6) {
      // go2rtc is restarted after a camera config change. Wait for it instead
      // of firing snapshot requests that would return 502/503.
      thumbRetries++;
      const timer = setTimeout(() => {
        if (ctx.isCurrent() && !document.querySelector("dialog.modal[open]")) load(true).catch(() => {});
      }, 5000);
      state.cleanup.push(() => clearTimeout(timer));
    }
  }

  await load(true);
}

function openPtzDialog(cam) {
  const d = openModal({
    title: `PTZ: ${cam.name}`,
    body: `<p class="modal-text">Нажимайте и удерживайте кнопку, чтобы двигать камеру. После отпускания движение останавливается.</p>
      <div class="ptz-pad mt-16">
        <span></span><button type="button" data-ptz-move="0,-1,0" aria-label="Вверх" title="Вверх">${icon("arrow-up", 22)}</button><span></span>
        <button type="button" data-ptz-move="-1,0,0" aria-label="Влево" title="Влево">${icon("arrow-left", 22)}</button>
        <button type="button" data-ptz-stop aria-label="Стоп" title="Стоп">${icon("stop", 18)}</button>
        <button type="button" data-ptz-move="1,0,0" aria-label="Вправо" title="Вправо">${icon("arrow-right", 22)}</button>
        <span></span><button type="button" data-ptz-move="0,1,0" aria-label="Вниз" title="Вниз">${icon("arrow-down", 22)}</button><span></span>
      </div>
      <div class="ptz-zoom">
        <button type="button" class="btn" data-ptz-move="0,0,-1" aria-label="Уменьшить" title="Уменьшить">${icon("zoom-out", 18)}Уменьшить</button>
        <button type="button" class="btn" data-ptz-move="0,0,1" aria-label="Увеличить" title="Увеличить">${icon("zoom-in", 18)}Увеличить</button>
      </div>
      <p class="small faint mt-16 mb-0">PTZ доступен через ONVIF-сервис камеры. Если камера не отвечает, проверьте её доступность и профиль.</p>`,
    footer: `<button type="button" class="btn" data-modal-close>Закрыть</button>`,
  });
  const ac = new AbortController();
  let moving = false;
  let moveSeq = 0;
  async function move(pan, tilt, zoom) {
    moveSeq++;
    try {
      await api(`/api/cameras/${encodeURIComponent(cam.id)}/ptz`, { method: "POST", body: { pan, tilt, zoom } });
    } catch (err) {
      toast(humanError(err), "error");
    }
  }
  async function stop() {
    if (!moving) return;
    moving = false;
    try {
      await api(`/api/cameras/${encodeURIComponent(cam.id)}/ptz/stop`, { method: "POST" });
    } catch (err) {
      toast(humanError(err), "error");
    }
  }
  d.querySelectorAll("[data-ptz-move]").forEach((btn) => {
    const [pan, tilt, zoom] = btn.dataset.ptzMove.split(",").map(Number);
    btn.addEventListener("pointerdown", (ev) => {
      if (ev.button !== undefined && ev.button !== 0) return;
      ev.preventDefault();
      if (moving) return;
      moving = true;
      try { btn.setPointerCapture(ev.pointerId); } catch {}
      move(pan, tilt, zoom);
    }, { signal: ac.signal });
    btn.addEventListener("click", (ev) => {
      if (ev.detail !== 0) return;
      move(pan, tilt, zoom).then(() => {
        setTimeout(() => {
          if (!moving) {
            api(`/api/cameras/${encodeURIComponent(cam.id)}/ptz/stop`, { method: "POST" }).catch(() => {});
          }
        }, 350);
      });
    }, { signal: ac.signal });
  });
  window.addEventListener("pointerup", stop, { signal: ac.signal });
  window.addEventListener("pointercancel", stop, { signal: ac.signal });
  d.querySelectorAll("[data-ptz-stop]").forEach((btn) => {
    btn.addEventListener("click", () => { moving = true; stop(); }, { signal: ac.signal });
  });
  d.addEventListener("close", () => {
    ac.abort();
    if (moving) {
      moving = false;
      api(`/api/cameras/${encodeURIComponent(cam.id)}/ptz/stop`, { method: "POST" }).catch(() => {});
    }
  }, { once: true });
}

async function openCameraDialog(cam, opts = {}) {
  const isEdit = !!cam;
  const onvif = cam && cam.onvif ? cam.onvif : null;
  let source = isEdit ? cam.source : "onvif";
  let profiles = onvif && Array.isArray(onvif.profiles) ? onvif.profiles.slice() : [];
  let hasEvents = !!(onvif && onvif.has_events);
  let initialPtz = !!(onvif && onvif.has_ptz);
  const dayNames = ["Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"];
  const modeOptions = ["continuous", "schedule", "motion", "off"].map((m) => `<option value="${m}"${(cam && cam.record_mode === m) || (!cam && m === "continuous") ? " selected" : ""}>${recordModeLabel(m)}</option>`).join("");

  function daysHtml(days) {
    const set = new Set(days || []);
    return dayNames.map((name, i) => `<label class="day-check"><input type="checkbox" data-sched-day value="${i + 1}"${set.has(i + 1) ? " checked" : ""}>${name}</label>`).join("");
  }

  function scheduleRowEl(row) {
    const el = document.createElement("div");
    el.className = "schedule-row";
    el.innerHTML = `<div class="schedule-days">${daysHtml(row && row.days)}</div>
      <input type="time" data-sched-start value="${esc((row && row.start) || "09:00")}" aria-label="Начало интервала">
      <span class="schedule-sep">-</span>
      <input type="time" data-sched-end value="${esc((row && row.end) || "18:00")}" aria-label="Конец интервала">
      <button type="button" class="icon-btn" data-remove-schedule aria-label="Удалить интервал">${icon("x", 15)}</button>`;
    return el;
  }

  const body = `<form id="camForm" novalidate>
    <div id="camFormError" class="error-box hidden" role="alert"></div>
    ${!isEdit ? `<div class="tabs" role="tablist"><button type="button" data-source-tab="onvif" class="${source === "onvif" ? "active" : ""}">ONVIF</button><button type="button" data-source-tab="rtsp" class="${source === "rtsp" ? "active" : ""}">RTSP URL</button></div>` : ""}
    <div class="form-grid">
      <div class="field span-2"><label for="camName">Название камеры</label><input id="camName" type="text" maxlength="80" autocomplete="off" value="${esc(cam ? cam.name : "")}" placeholder="Например, Входная дверь" required></div>
      <label class="check span-2"><input type="checkbox" id="camEnabled"${!cam || cam.enabled ? " checked" : ""}><span>Камера включена<span class="hint">Выключенная камера не записывается и не отдаётся в live.</span></span></label>
      <div class="field"><label for="camRecordMode">Режим записи</label><select id="camRecordMode">${modeOptions}</select><div class="hint" id="motionHint"></div></div>
      <div class="field"><label for="camRetention">Глубина хранения, дней</label><input id="camRetention" type="number" min="1" max="3650" step="1" value="${esc(cam ? cam.retention_days : 7)}"><div class="hint">0 или пустое значение заменяются на 7.</div></div>
      <div class="field"><label for="camLiveStream">Поток для live</label><select id="camLiveStream"><option value="sub"${!cam || cam.live_stream !== "main" ? " selected" : ""}>Дополнительный</option><option value="main"${cam && cam.live_stream === "main" ? " selected" : ""}>Основной</option></select><div class="hint">Если дополнительного потока нет, live использует основной.</div></div>
      <div class="field"><label for="camPre">Движение: предзапись, с</label><input id="camPre" type="number" min="0" max="120" step="1" value="${esc(cam ? cam.motion_pre_sec : 5)}"></div>
      <div class="field"><label for="camPost">Движение: после события, с</label><input id="camPost" type="number" min="0" max="120" step="1" value="${esc(cam ? cam.motion_post_sec : 10)}"></div>
      <div class="span-2" id="scheduleBlock" hidden>
        <div class="row row--between" style="margin-bottom:8px"><div><span class="field-label">Расписание</span><div class="small faint">Интервалы в локальном времени роутера. Конец может быть меньше начала для перехода через ночь.</div></div><button type="button" class="btn btn--sm" id="addScheduleRow">${icon("plus", 14)}Интервал</button></div>
        <div id="scheduleList" class="schedule-list"></div>
      </div>
    </div>

    <div id="onvifSection" style="margin-top:18px">
      ${!isEdit ? `<div class="row" style="margin-bottom:10px"><button type="button" class="btn btn--sm" id="onvifSearch">${icon("search", 15)}Найти камеры в сети</button><span class="small faint">WS-Discovery по локальной сети</span></div><div id="discoverResults"></div>` : ""}
      <div class="form-grid">
        ${!isEdit ? `<div class="field span-2"><label for="onvifDeviceXAddr">Адрес ONVIF-сервиса</label><input id="onvifDeviceXAddr" type="text" placeholder="http://192.168.1.50/onvif/device_service" autocomplete="off"><div class="hint">Заполнится после поиска. Можно указать вручную, если камера использует нестандартный путь.</div></div>` : ""}
        <div class="field"><label for="onvifHost">Адрес камеры</label><input id="onvifHost" type="text" autocomplete="off" value="${esc(onvif ? onvif.host : "")}" placeholder="192.168.1.50"></div>
        <div class="field"><label for="onvifPort">Порт</label><input id="onvifPort" type="number" min="1" max="65535" step="1" value="${esc(onvif && onvif.port ? onvif.port : 80)}"></div>
        <div class="field"><label for="onvifUser">Пользователь ONVIF</label><input id="onvifUser" type="text" autocomplete="off" value="${esc(onvif ? onvif.username : "")}" placeholder="admin"></div>
        <div class="field"><label for="onvifPassword">Пароль ONVIF</label><input id="onvifPassword" type="password" autocomplete="new-password" placeholder="${isEdit ? "не менять" : "если требуется"}"><div class="hint">Пароль хранится на роутере в зашифрованном виде.</div>${isEdit ? `<label class="check"><input type="checkbox" id="onvifClearPassword"><span>Очистить сохранённый пароль</span></label>` : ""}</div>
      </div>
      <div class="row mt-12"><button type="button" class="btn btn--sm" id="onvifProbeBtn">${icon("search", 15)}Получить профили</button><span class="small faint">Запрос к камере выполняется сейчас</span></div>
      <div id="onvifError" class="error-box hidden" style="margin-top:12px"></div>
      <div id="onvifDeviceResult" class="device-result hidden"></div>
      <div id="onvifProfilesBox" class="profile-box hidden">
        <div class="form-grid">
          <div class="field"><label for="onvifMainProfile">Основной профиль для записи</label><select id="onvifMainProfile"></select><div class="hint">Видео пишется без перекодирования, stream copy; звук при наличии переводится в AAC.</div></div>
          <div class="field"><label for="onvifSubProfile">Дополнительный профиль для live</label><select id="onvifSubProfile"></select><div class="hint">Если не выбран, live использует основной поток.</div></div>
        </div>
      </div>
    </div>

    <div id="rtspSection" style="margin-top:18px">
      <div class="form-grid">
        <div class="field span-2"><label for="rtspMain">Основной RTSP URL</label><input id="rtspMain" type="text" autocomplete="off" placeholder="${isEdit ? "Оставьте пустым, чтобы не менять" : "rtsp://192.168.1.50:554/Streaming/Channels/101"}"><div class="hint">Схема rtsp:// или rtsps://. ${isEdit && cam.main_url_masked ? `Сейчас: <span class="mono">${esc(cam.main_url_masked)}</span>.` : "Учётные данные в URL будут зашифрованы."}</div></div>
        <div class="field span-2"><label for="rtspSub">Дополнительный RTSP URL</label><input id="rtspSub" type="text" autocomplete="off" placeholder="${isEdit ? "Оставьте пустым, чтобы не менять" : "необязательно"}"><div class="hint">${isEdit && cam.sub_url_masked ? `Сейчас: <span class="mono">${esc(cam.sub_url_masked)}</span>.` : "Используется для live, если выбран дополнительный поток."}</div>${isEdit && cam.has_sub_url ? `<label class="check"><input type="checkbox" id="rtspClearSub"><span>Удалить дополнительный поток</span></label>` : ""}</div>
      </div>
      ${!isEdit ? `<div class="row mt-12"><button type="button" class="btn btn--sm" id="rtspTestBtn">${icon("search", 15)}Проверить потоки</button><span class="small faint">ffprobe откроет поток и покажет кодек, разрешение и FPS</span></div><div id="rtspTestResult" class="device-result hidden"></div>` : ""}
    </div>
  </form>`;

  const footer = `<button type="button" class="btn" data-modal-close>Отмена</button><button type="submit" form="camForm" class="btn btn--primary" id="camSave">${isEdit ? "Сохранить" : "Добавить камеру"}</button>`;
  const d = openModal({ title: isEdit ? `Изменить камеру: ${cam.name}` : "Добавить камеру", body, footer, wide: true });
  const form = d.querySelector("#camForm");
  const onvifSection = d.querySelector("#onvifSection");
  const rtspSection = d.querySelector("#rtspSection");
  const mode = d.querySelector("#camRecordMode");
  const scheduleBlock = d.querySelector("#scheduleBlock");
  const scheduleList = d.querySelector("#scheduleList");
  const formError = d.querySelector("#camFormError");
  const saveBtn = d.querySelector("#camSave");

  function showError(msg) {
    formError.textContent = msg;
    formError.classList.remove("hidden");
    formError.scrollIntoView({ block: "nearest" });
  }
  function clearError() {
    formError.textContent = "";
    formError.classList.add("hidden");
  }
  function setOnvifError(msg) {
    const box = d.querySelector("#onvifError");
    if (!msg) {
      box.classList.add("hidden");
      return;
    }
    box.textContent = msg;
    box.classList.remove("hidden");
  }

  function updateMotionAvailability() {
    const motionOpt = [...mode.options].find((o) => o.value === "motion");
    const allowed = source === "onvif" && hasEvents;
    if (motionOpt) motionOpt.disabled = !allowed;
    const hint = d.querySelector("#motionHint");
    if (source !== "onvif") {
      hint.textContent = "Для RTSP-камеры доступны непрерывная запись, расписание и отключение.";
    } else if (allowed) {
      hint.textContent = "Доступно: камера сообщила о поддержке ONVIF-событий движения.";
    } else if (!isEdit || profiles.length === 0) {
      hint.textContent = "Сначала получите профили ONVIF: доступность событий станет известна.";
    } else {
      hint.textContent = "Недоступно: камера не сообщила о поддержке ONVIF-событий движения.";
    }
    if (!allowed && mode.value === "motion") mode.value = "continuous";
  }

  function updateScheduleVisibility() {
    const on = mode.value === "schedule";
    scheduleBlock.hidden = !on;
    if (on && scheduleList.children.length === 0) {
      scheduleList.appendChild(scheduleRowEl({ days: [1, 2, 3, 4, 5], start: "09:00", end: "18:00" }));
    }
  }

  function addScheduleRow(row) {
    scheduleList.appendChild(scheduleRowEl(row || { days: [1, 2, 3, 4, 5], start: "09:00", end: "18:00" }));
  }

  for (const row of (cam && cam.schedule && cam.schedule.length ? cam.schedule : [null])) {
    if (row) addScheduleRow(row);
  }
  scheduleList.addEventListener("click", (ev) => {
    const b = ev.target.closest("[data-remove-schedule]");
    if (b) b.closest(".schedule-row").remove();
  });
  d.querySelector("#addScheduleRow").addEventListener("click", () => addScheduleRow());
  mode.addEventListener("change", updateScheduleVisibility);

  d.querySelectorAll("[data-source-tab]").forEach((b) => {
    b.addEventListener("click", () => {
      source = b.dataset.sourceTab;
      d.querySelectorAll("[data-source-tab]").forEach((x) => x.classList.toggle("active", x === b));
      onvifSection.hidden = source !== "onvif";
      rtspSection.hidden = source !== "rtsp";
      updateMotionAvailability();
    });
  });
  onvifSection.hidden = source !== "onvif";
  rtspSection.hidden = source !== "rtsp";
  updateMotionAvailability();
  updateScheduleVisibility();

  const mainSel = d.querySelector("#onvifMainProfile");
  const subSel = d.querySelector("#onvifSubProfile");
  const profilesBox = d.querySelector("#onvifProfilesBox");
  const deviceResult = d.querySelector("#onvifDeviceResult");
  function profileLabel(p) {
    const enc = String(p.encoding || "").toUpperCase();
    return `${p.name || p.token} · ${enc}${p.width ? ` ${p.width}×${p.height}` : ""}${p.fps ? ` · ${Math.round(p.fps)} fps` : ""}`;
  }
  function populateProfiles(selectedMain, selectedSub) {
    const prevMain = selectedMain !== undefined ? selectedMain : mainSel.value;
    const prevSub = selectedSub !== undefined ? selectedSub : subSel.value;
    mainSel.innerHTML = profiles.map((p) => `<option value="${esc(p.token)}">${esc(profileLabel(p))}</option>`).join("");
    subSel.innerHTML = `<option value="">Не использовать</option>` + profiles.map((p) => `<option value="${esc(p.token)}">${esc(profileLabel(p))}</option>`).join("");
    if (profiles.some((p) => p.token === prevMain)) mainSel.value = prevMain;
    else if (profiles.length) mainSel.value = profiles[0].token;
    if (profiles.some((p) => p.token === prevSub)) subSel.value = prevSub;
    else {
      const preferredSub = profiles.find((p) => p.token !== mainSel.value && String(p.encoding || "").toLowerCase() === "h264") || profiles.find((p) => p.token !== mainSel.value);
      subSel.value = preferredSub ? preferredSub.token : "";
    }
    profilesBox.classList.toggle("hidden", profiles.length === 0);
    if (profiles.length) profilesBox.dataset.ready = "1";
  }
  function showDeviceResult(result) {
    const info = result.device || {};
    const parts = [];
    if (info.manufacturer || info.model) parts.push(`<strong>${esc([info.manufacturer, info.model].filter(Boolean).join(" "))}</strong>`);
    if (info.firmware_version) parts.push(`прошивка ${esc(info.firmware_version)}`);
    if (info.serial_number) parts.push(`серийный номер ${esc(info.serial_number)}`);
    parts.push(`${profiles.length} ${profiles.length === 1 ? "профиль" : "профилей"}`);
    parts.push(result.has_ptz ? "PTZ поддерживается" : "PTZ не поддерживается");
    parts.push(result.has_events ? "ONVIF-события поддерживаются" : "ONVIF-события не поддерживаются");
    deviceResult.innerHTML = parts.join(" · ");
    deviceResult.classList.remove("hidden");
  }

  if (profiles.length) {
    profilesBox.classList.remove("hidden");
    populateProfiles(onvif ? onvif.main_profile : "", onvif ? onvif.sub_profile : "");
  } else if (isEdit) {
    deviceResult.innerHTML = "Профили ONVIF ещё не получены. Нажмите Получить профили.";
    deviceResult.classList.remove("hidden");
  }

  d.querySelector("#onvifProbeBtn").addEventListener("click", async () => {
    clearError();
    setOnvifError("");
    const xaddrEl = d.querySelector("#onvifDeviceXAddr");
    const host = d.querySelector("#onvifHost").value.trim();
    const port = Number(d.querySelector("#onvifPort").value) || 80;
    const xaddr = xaddrEl ? xaddrEl.value.trim() : "";
    if (!host && !xaddr) {
      setOnvifError("Укажите адрес камеры или выберите устройство после поиска.");
      return;
    }
    const btn = d.querySelector("#onvifProbeBtn");
    setBusy(btn, true, "Опрос камеры...");
    try {
      const res = await api("/api/onvif/probe", {
        method: "POST",
        body: { device_xaddr: xaddr, host, port, username: d.querySelector("#onvifUser").value.trim(), password: d.querySelector("#onvifPassword").value },
      });
      const result = res.result || {};
      profiles = result.profiles || [];
      hasEvents = !!result.has_events;
      initialPtz = !!result.has_ptz;
      showDeviceResult(result);
      populateProfiles(isEdit && onvif ? onvif.main_profile : undefined, isEdit && onvif ? onvif.sub_profile : undefined);
      updateMotionAvailability();
    } catch (err) {
      setOnvifError(humanError(err));
    } finally {
      setBusy(btn, false);
    }
  });

  const searchBtn = d.querySelector("#onvifSearch");
  if (searchBtn) {
    searchBtn.addEventListener("click", async () => {
      const results = d.querySelector("#discoverResults");
      results.innerHTML = `<div class="device-result">Поиск ONVIF-устройств в локальной сети...</div>`;
      setOnvifError("");
      setBusy(searchBtn, true, "Поиск...");
      try {
        const res = await api("/api/cameras/discover", { method: "POST", body: {} });
        const devices = res.devices || [];
        if (res.warning) setOnvifError(res.warning);
        if (devices.length === 0) {
          results.innerHTML = `<div class="device-result">Устройства не найдены. Убедитесь, что камера в той же локальной сети и ONVIF включён.</div>`;
        } else {
          results.innerHTML = `<div class="discover-list">${devices.map((dev, i) => `<div class="discover-item"><div><strong>${esc(dev.name || `ONVIF-устройство ${i + 1}`)}</strong><span>${esc(dev.address || "")}${dev.hardware ? ` · ${esc(dev.hardware)}` : ""}</span><span>${esc(dev.xaddrs && dev.xaddrs[0] ? dev.xaddrs[0] : "")}</span></div><button type="button" class="btn btn--sm" data-pick-device="${i}">Выбрать</button></div>`).join("")}</div>`;
          results.querySelectorAll("[data-pick-device]").forEach((b) => {
            b.addEventListener("click", () => {
              const dev = devices[Number(b.dataset.pickDevice)];
              if (!dev) return;
              const xaddr = (dev.xaddrs && dev.xaddrs[0]) || "";
              let host = dev.address || "";
              let port = 80;
              try {
                const u = new URL(xaddr);
                if (u.hostname) host = u.hostname;
                if (u.port) port = Number(u.port);
                else if (u.protocol === "https:") port = 443;
              } catch {}
              const xaddrEl = d.querySelector("#onvifDeviceXAddr");
              if (xaddrEl) xaddrEl.value = xaddr;
              d.querySelector("#onvifHost").value = host;
              d.querySelector("#onvifPort").value = port;
              const nameEl = d.querySelector("#camName");
              if (!nameEl.value.trim()) nameEl.value = dev.name || dev.hardware || "ONVIF камера";
              deviceResult.textContent = `Устройство выбрано: ${dev.name || host}. Нажмите "Получить профили".`;
              deviceResult.classList.remove("hidden");
              profiles = [];
              profilesBox.classList.add("hidden");
              updateMotionAvailability();
              d.querySelector("#onvifPassword").focus();
            });
          });
        }
      } catch (err) {
        setOnvifError(humanError(err));
        results.innerHTML = "";
      } finally {
        setBusy(searchBtn, false);
      }
    });
  }

  const clearPw = d.querySelector("#onvifClearPassword");
  if (clearPw) {
    clearPw.addEventListener("change", () => {
      const pw = d.querySelector("#onvifPassword");
      pw.disabled = clearPw.checked;
      if (clearPw.checked) pw.value = "";
    });
  }

  const testBtn = d.querySelector("#rtspTestBtn");
  if (testBtn) {
    testBtn.addEventListener("click", async () => {
      clearError();
      const box = d.querySelector("#rtspTestResult");
      const main = d.querySelector("#rtspMain").value.trim();
      const sub = d.querySelector("#rtspSub").value.trim();
      if (!main) {
        showError("Укажите основной RTSP URL.");
        return;
      }
      box.classList.remove("hidden");
      box.innerHTML = "Проверка потоков через ffprobe...";
      setBusy(testBtn, true, "Проверка...");
      try {
        const res = await api("/api/cameras/test", { method: "POST", body: { main_url: main, sub_url: sub } });
        const describe = (name, r) => {
          if (!r) return "";
          if (r.ok && r.info) return `<div><strong>${name}:</strong> доступен, ${(r.info.codec || "?").toUpperCase()} ${r.info.width}×${r.info.height}, ${Math.round(r.info.fps || 0)} fps${r.info.bitrate ? `, ${fmtBps(r.info.bitrate)}` : ""}</div>`;
          return `<div><strong>${name}:</strong> ошибка: ${esc(r.error || "неизвестно")}</div>`;
        };
        box.innerHTML = describe("Основной поток", res.main) + describe("Дополнительный поток", res.sub);
      } catch (err) {
        box.innerHTML = `Проверка не удалась: ${esc(humanError(err))}`;
      } finally {
        setBusy(testBtn, false);
      }
    });
  }

  function collectSchedule(scheduleMode) {
    const rows = [];
    for (const row of scheduleList.querySelectorAll(".schedule-row")) {
      const days = [...row.querySelectorAll("[data-sched-day]:checked")].map((x) => Number(x.value));
      const start = row.querySelector("[data-sched-start]").value;
      const end = row.querySelector("[data-sched-end]").value;
      if (days.length === 0) {
        if (scheduleMode) throw new Error("В каждом интервале расписания должен быть отмечен хотя бы один день.");
        continue;
      }
      if (!start || !end) throw new Error("Укажите время начала и окончания интервала.");
      rows.push({ days, start, end });
    }
    return rows;
  }

  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    clearError();
    try {
      const name = d.querySelector("#camName").value.trim();
      if (!name) throw new Error("Укажите название камеры.");
      const enabled = d.querySelector("#camEnabled").checked;
      const recordMode = mode.value;
      if (recordMode === "motion" && !(source === "onvif" && hasEvents)) throw new Error("Режим движения недоступен: камера не поддерживает ONVIF-события.");
      const schedule = collectSchedule(recordMode === "schedule");
      const retention = Number(d.querySelector("#camRetention").value) || 0;
      const payload = {
        name,
        enabled,
        record_mode: recordMode,
        schedule,
        retention_days: retention,
        motion_pre_sec: Number(d.querySelector("#camPre").value) || 0,
        motion_post_sec: Number(d.querySelector("#camPost").value) || 0,
        live_stream: d.querySelector("#camLiveStream").value,
      };
      if (!isEdit) payload.source = source;
      if (source === "onvif") {
        if (profiles.length === 0) throw new Error("Получите профили ONVIF перед сохранением камеры.");
        const xaddrEl = d.querySelector("#onvifDeviceXAddr");
        const host = d.querySelector("#onvifHost").value.trim();
        const xaddr = xaddrEl ? xaddrEl.value.trim() : "";
        if (!host && !xaddr) throw new Error("Укажите адрес камеры ONVIF.");
        const userName = d.querySelector("#onvifUser").value.trim();
        const pwInput = d.querySelector("#onvifPassword").value;
        let password = null;
        if (isEdit) {
          if (clearPw && clearPw.checked) password = "";
          else if (pwInput !== "") password = pwInput;
        } else {
          password = pwInput;
        }
        const mainProfile = mainSel.value;
        if (!mainProfile) throw new Error("Выберите основной профиль ONVIF.");
        payload.onvif = {
          device_xaddr: xaddr,
          host,
          port: Number(d.querySelector("#onvifPort").value) || 80,
          username: userName,
          password,
          main_profile: mainProfile,
          sub_profile: subSel.value || "",
        };
      } else {
        const mainVal = d.querySelector("#rtspMain").value.trim();
        const subVal = d.querySelector("#rtspSub").value.trim();
        if (!isEdit && !mainVal) throw new Error("Укажите основной RTSP URL.");
        if (!isEdit) {
          payload.main_url = mainVal;
          payload.sub_url = subVal;
        } else {
          if (mainVal) payload.main_url = mainVal;
          if (subVal) payload.sub_url = subVal;
          const clearSub = d.querySelector("#rtspClearSub");
          if (clearSub && clearSub.checked) payload.clear_sub_url = true;
        }
      }
      setBusy(saveBtn, true, "Сохранение...");
      if (isEdit) await api(`/api/cameras/${encodeURIComponent(cam.id)}`, { method: "PUT", body: payload });
      else await api("/api/cameras", { method: "POST", body: payload });
      closeModal();
      toast(isEdit ? "Камера сохранена" : "Камера добавлена", "ok");
      if (opts.onSaved) opts.onSaved();
    } catch (err) {
      setBusy(saveBtn, false);
      showError(humanError(err));
    }
  });

  if (opts.discover) {
    const btn = d.querySelector("#onvifSearch");
    if (btn) setTimeout(() => btn.click(), 60);
  }
}

async function renderStorage(view, ctx) {
  const isAdmin = state.user && state.user.role === "admin";
  async function load() {
    const [res, sys, camsRes] = await Promise.all([
      api("/api/storage"),
      api("/api/system/status"),
      api("/api/cameras"),
    ]);
    if (!ctx.isCurrent()) return;
    const st = res.storage || {};
    const cfg = res.config || {};
    const candidates = res.candidates || [];
    const archive = res.archive || {};
    const est = sys.estimates || {};
    const camById = cameraMap(camsRes.cameras || []);

    const stateInfo = !st.configured ? ["warn", "не настроено"] : !st.valid ? ["danger", "недоступно"] : st.low_space ? ["danger", "мало места"] : ["ok", "подключено"];
    const usage = st.valid && st.total_bytes > 0 ? clamp(((st.total_bytes - st.free_bytes) / st.total_bytes) * 100, 0, 100) : 0;
    const warnings = [];
    if (!st.configured) {
      warnings.push(`<div class="warning-strip warning-strip--info">${icon("info", 18)}<div>Хранилище не настроено. Запись не запускается, пока не выбран внешний накопитель. Внутренняя память роутера для архива не используется.</div></div>`);
    } else if (!st.valid) {
      warnings.push(`<div class="warning-strip warning-strip--danger">${icon("warning", 18)}<div>Хранилище недоступно: ${esc(st.message || "неизвестная ошибка")}. Запись остановлена и не переключится на системный накопитель.</div></div>`);
    } else if (st.low_space) {
      warnings.push(`<div class="warning-strip warning-strip--danger">${icon("warning", 18)}<div>Свободного места меньше резерва. Запись остановлена до освобождения места; старые сегменты удаляются автоматически.</div></div>`);
    }

    const candidateOptions = [];
    if (st.root && !candidates.some((c) => c.mountpoint === st.root)) {
      candidateOptions.push(`<option value="${esc(st.root)}" selected>${esc(st.root)} (текущий, сейчас не найден среди смонтированных)</option>`);
    }
    for (const c of candidates) {
      const sel = st.root && c.mountpoint === st.root ? " selected" : "";
      candidateOptions.push(`<option value="${esc(c.mountpoint)}"${sel}>${esc(c.mountpoint)} · ${esc(c.device)} · ${esc(c.fstype)} · свободно ${fmtBytes(c.free_bytes)} из ${fmtBytes(c.total_bytes)}${c.initialized ? "" : " · не инициализирован"}</option>`);
    }
    const noCandidates = candidates.length === 0;

    const form = isAdmin ? `<div class="panel panel--pad">
      <div class="panel-head" style="padding:0 0 12px;border-bottom:1px solid var(--line);margin-bottom:14px"><div><h3 class="panel-title">Настройка хранилища</h3><div class="panel-sub">маркер .netcraze-nvr-storage создаётся на выбранном внешнем накопителе</div></div>${badge(stateInfo[0], stateInfo[1])}</div>
      <form id="storageForm" novalidate>
        <div id="storageFormError" class="error-box hidden" role="alert"></div>
        <div class="form-grid">
          <div class="field span-2"><label for="storageRoot">Внешний накопитель (точка монтирования)</label><select id="storageRoot"${noCandidates && !st.root ? " disabled" : ""}>${st.root ? "" : `<option value="" selected disabled>Выберите смонтированный накопитель</option>`}${candidateOptions.join("")}</select><div class="hint">В списке только смонтированные файловые системы, подходящие для архива: внешние диски и сетевые хранилища. Системный раздел, /storage, overlay и tmpfs отклоняются. Список обновляется при открытии страницы.</div></div>
          <div class="field"><label for="storageMin">Свободный резерв, МиБ</label><input id="storageMin" type="number" min="64" step="64" value="${esc(Math.round((st.min_free_bytes || 0) / 1048576))}"><div class="hint">Минимум 64 МиБ. Запись останавливается, если свободного места меньше резерва.</div></div>
          <div class="field"><label for="storageMax">Лимит архива, ГиБ (0 = без лимита)</label><input id="storageMax" type="number" min="0" step="1" value="${esc(st.max_bytes > 0 ? Math.round(st.max_bytes / 1073741824) : 0)}"><div class="hint">При превышении лимита или нехватке места удаляются самые старые сегменты.</div></div>
        </div>
        <div class="form-actions"><button type="button" class="btn btn--sm" id="storageRecheck">${icon("refresh", 15)}Обновить список</button><button type="submit" class="btn btn--primary" id="storageSave">${st.configured ? "Сохранить" : "Инициализировать и сохранить"}</button></div>
      </form>
    </div>` : `<div class="panel panel--pad"><div class="panel-head" style="padding:0 0 12px;border-bottom:1px solid var(--line);margin-bottom:14px"><div><h3 class="panel-title">Параметры</h3><div class="panel-sub">изменение доступно администратору</div></div>${badge(stateInfo[0], stateInfo[1])}</div><dl class="kv"><dt>Корень</dt><dd>${esc(st.root || "не задан")}</dd><dt>Резерв</dt><dd>${fmtBytes(st.min_free_bytes || 0)}</dd><dt>Лимит</dt><dd>${st.max_bytes > 0 ? fmtBytes(st.max_bytes) : "без лимита"}</dd></dl></div>`;

    const archiveRows = (archive.cameras || []).map((c) => `<tr><td>${esc(cameraLabel(camById, c.camera_id))}</td><td class="num">${c.segments}</td><td class="num">${fmtBytes(c.bytes)}</td><td class="num">${c.oldest_start ? fmtDateTime(c.oldest_start) : "-"}</td><td class="num">${c.newest_end ? fmtDateTime(c.newest_end) : "-"}</td></tr>`).join("");

    view.innerHTML = `<div class="page-head"><p>Внешний накопитель для архива. NVR никогда не переключается на системную память роутера: при пропадании накопителя запись останавливается.</p><div class="page-actions"><button type="button" class="btn btn--sm" id="storageRefresh">${icon("refresh", 15)}Обновить</button></div></div>
      ${warnings.join("<div style=\"height:10px\"></div>")}
      <div class="status-band" style="margin-top:${warnings.length ? "12px" : "0"}">
        <div class="stat"><div class="stat-label">Состояние</div><div class="stat-value" style="font-size:20px">${esc(stateInfo[1])}</div><div class="stat-meta">${st.valid ? esc(st.fstype || "") + (st.mountpoint ? ` · ${esc(st.mountpoint)}` : "") : esc(st.message || "нет данных")}</div></div>
        <div class="stat"><div class="stat-label">Свободно</div><div class="stat-value">${fmtBytes(st.free_bytes || 0)}</div><div class="stat-meta">из ${fmtBytes(st.total_bytes || 0)}</div></div>
        <div class="stat"><div class="stat-label">Занято файловой системой</div><div class="stat-value">${usage.toFixed(1)}<span class="unit">%</span></div><div class="stat-meta">резерв ${fmtBytes(st.min_free_bytes || 0)}</div></div>
        <div class="stat"><div class="stat-label">Архив</div><div class="stat-value">${fmtBytes(archive.bytes || 0)}</div><div class="stat-meta">${archive.segments || 0} сегментов${est.capacity_days ? ` · хватит на ${Number(est.capacity_days).toFixed(1)} дн.` : ""}</div></div>
      </div>
      <div class="settings-layout">
        <div class="settings-main">
          ${form}
          <div class="panel">
            <div class="panel-head"><div><h3 class="panel-title">Архив по камерам</h3><div class="panel-sub">только внешний накопитель ${st.root ? esc(st.root) : ""}</div></div></div>
            ${archiveRows ? `<div class="table-wrap"><table class="table"><thead><tr><th>Камера</th><th>Сегментов</th><th>Размер</th><th>Старейший</th><th>Новейший</th></tr></thead><tbody>${archiveRows}</tbody></table></div>` : `<div class="panel-body"><p class="small muted mb-0">Архив пуст. Записи появятся после добавления камер и запуска записи.</p></div>`}
          </div>
        </div>
        <div class="settings-aside">
          <div class="panel panel--pad">
            <h3 class="panel-title">Правила безопасности</h3>
            <ul class="steps" style="margin-top:10px">
              <li>Архив пишется только в выбранный внешний корень.</li>
              <li>При отключении накопителя активные записи безопасно останавливаются.</li>
              <li>Системный накопитель роутера не используется как резервное место.</li>
              <li>Старые сегменты удаляются по сроку хранения и при нехватке места.</li>
              <li>Сетевые хранилища должны быть смонтированы средствами роутера.</li>
            </ul>
          </div>
          <div class="panel panel--pad">
            <h3 class="panel-title">Ёмкость архива</h3>
            <dl class="kv mt-12">
              <dt>Текущий поток</dt><dd>${fmtBps(sys.hardware && sys.hardware.recorder_write_bps || 0)}</dd>
              <dt>Ёмкость</dt><dd>${est.capacity_days > 0 ? `${Number(est.capacity_days).toFixed(1)} дн.` : "нет данных"}</dd>
              <dt>Осталось</dt><dd>${est.remaining_days > 0 ? `${Number(est.remaining_days).toFixed(1)} дн.` : "нет данных"}</dd>
              <dt>Макс. хранение</dt><dd>${est.max_retention_days || 0} дн. по камерам</dd>
            </dl>
            <p class="hint mt-12">Оценка зависит от битрейта потоков и настроек камер; при движении и разных режимах фактическая глубина может отличаться.</p>
          </div>
        </div>
      </div>`;

    view.querySelector("#storageRefresh").addEventListener("click", () => load().catch((err) => toast(humanError(err), "error")));
    const formEl = view.querySelector("#storageForm");
    if (formEl) {
      const errBox = view.querySelector("#storageFormError");
      view.querySelector("#storageRecheck").addEventListener("click", () => load().catch((err) => toast(humanError(err), "error")));
      formEl.addEventListener("submit", async (ev) => {
        ev.preventDefault();
        errBox.classList.add("hidden");
        const root = view.querySelector("#storageRoot").value;
        const minMiB = Number(view.querySelector("#storageMin").value);
        const maxGiB = Number(view.querySelector("#storageMax").value);
        if (!root && !st.configured) {
          errBox.textContent = "Выберите внешний накопитель из списка.";
          errBox.classList.remove("hidden");
          return;
        }
        if (!Number.isFinite(minMiB) || minMiB < 64) {
          errBox.textContent = "Резерв должен быть не меньше 64 МиБ.";
          errBox.classList.remove("hidden");
          return;
        }
        if (!Number.isFinite(maxGiB) || maxGiB < 0) {
          errBox.textContent = "Лимит архива не может быть отрицательным.";
          errBox.classList.remove("hidden");
          return;
        }
        const btn = view.querySelector("#storageSave");
        setBusy(btn, true, "Сохранение...");
        try {
          await api("/api/storage", {
            method: "PUT",
            body: {
              root,
              min_free_bytes: Math.round(minMiB * 1048576),
              max_bytes: Math.round(maxGiB * 1073741824),
              initialize: root !== "",
            },
          });
          toast("Параметры хранилища сохранены", "ok");
          await load();
        } catch (err) {
          setBusy(btn, false);
          errBox.textContent = humanError(err);
          errBox.classList.remove("hidden");
        }
      });
    }
  }

  await load();
}

async function renderMonitor(view, ctx) {
  async function load() {
    const [sys, camsRes] = await Promise.all([api("/api/system/status"), api("/api/cameras")]);
    if (!ctx.isCurrent()) return;
    const hw = sys.hardware || {};
    const est = sys.estimates || {};
    const live = sys.live || {};
    const recs = sys.recorders || [];
    const cams = camsRes.cameras || [];
    const camById = cameraMap(cams);
    const hist = sys.history || [];
    const cpuVals = hist.map((h) => h.cpu_percent);
    const memVals = hist.map((h) => h.mem_used_percent);
    const netVals = hist.map((h) => (h.net_rx_bps || 0) + (h.net_tx_bps || 0));
    const recVals = hist.map((h) => h.recorder_write_bps || 0);
    const maxOf = (arr) => Math.max(1, ...arr);
    const liveLabels = { disabled: "отключён", suspended: "приостановлен", no_sources: "нет источников", starting: "запуск", running: "работает", reconnecting: "переподключение", unavailable: "недоступен", error: "ошибка" };
    const liveTone = live.ready ? "ok" : live.state === "suspended" ? "warn" : ["error", "unavailable"].includes(live.state) ? "danger" : "warn";
    const recRows = recs.length
      ? recs.map((r) => {
          const rs = recorderState(r.state);
          const cam = camById.get(r.camera_id);
          return `<tr><td>${esc(cam ? cam.name : r.camera_id)}</td><td>${badge(rs.tone, rs.label, true)}</td><td class="num">${r.started_at ? fmtClock(r.started_at) : "-"}</td><td class="num">${r.last_segment_at ? fmtClock(r.last_segment_at) : "-"}</td><td class="num">${r.restarts}</td><td class="num">${r.pid || "-"}</td><td class="small">${esc(r.last_error || "")}</td></tr>`;
        }).join("")
      : "";
    const chart = (title, sub, value, svg) => `<div class="panel"><div class="panel-head"><div><h3 class="panel-title">${esc(title)}</h3><div class="panel-sub">${esc(sub)}</div></div><span class="num">${value}</span></div><div class="panel-body" style="padding-top:10px">${svg || '<p class="small faint mb-0">Недостаточно измерений</p>'}</div></div>`;
    view.innerHTML = `<div class="page-head"><p>Нагрузка на роутер, состояние записи и live. При критической нагрузке NVR приостанавливает только live-просмотр; запись остаётся приоритетной.</p><div class="page-actions"><button type="button" class="btn btn--sm" id="monitorRefresh">${icon("refresh", 15)}Обновить</button></div></div>
      ${sys.guard ? `<div class="warning-strip warning-strip--danger" style="margin-bottom:12px">${icon("shield", 18)}<div>Активна защита ресурсов: live-просмотр приостановлен. Запись продолжается, сетевые настройки роутера не изменяются.</div></div>` : ""}
      <div class="status-band">
        <div class="stat"><div class="stat-label">Процессор</div><div class="stat-value">${Number(hw.cpu_percent || 0).toFixed(1)}<span class="unit">%</span></div><div class="stat-meta">${sys.system ? `ядер: ${sys.system.cpu_cores}` : ""}${hw.load1 != null ? ` · load ${Number(hw.load1).toFixed(2)}` : ""}</div></div>
        <div class="stat"><div class="stat-label">Память</div><div class="stat-value">${Number(hw.mem_used_percent || 0).toFixed(1)}<span class="unit">%</span></div><div class="stat-meta">свободно ${fmtBytes(hw.mem_available_bytes || 0)} из ${fmtBytes(hw.mem_total_bytes || 0)}</div></div>
        <div class="stat"><div class="stat-label">Температура</div><div class="stat-value">${hw.temp_c != null ? Number(hw.temp_c).toFixed(1) : "-"}<span class="unit">${hw.temp_c != null ? " °C" : ""}</span></div><div class="stat-meta">${esc(hw.temp_source || "датчик недоступен")}</div></div>
        <div class="stat"><div class="stat-label">Скорость записи</div><div class="stat-value">${fmtBps(hw.recorder_write_bps || 0)}</div><div class="stat-meta">CPU записи ${Number(hw.recorder_cpu_percent || 0).toFixed(1)}%</div></div>
      </div>
      <div class="two-col mt-16">
        ${chart("Процессор", "история измерений", `${Number(hw.cpu_percent || 0).toFixed(1)}%`, sparkline(cpuVals, 0, 100))}
        ${chart("Память", "история измерений", `${Number(hw.mem_used_percent || 0).toFixed(1)}%`, sparkline(memVals, 0, 100))}
        ${chart("Сеть", "суммарно приём и передача", `↓ ${fmtBps(hw.net_rx_bps || 0)} ↑ ${fmtBps(hw.net_tx_bps || 0)}`, sparkline(netVals, 0, maxOf(netVals) * 1.1))}
        ${chart("Запись на накопитель", "суммарный поток ffmpeg", fmtBps(hw.recorder_write_bps || 0), sparkline(recVals, 0, maxOf(recVals) * 1.1))}
      </div>
      <div class="two-col mt-16">
        <div class="panel">
          <div class="panel-head"><div><h3 class="panel-title">Live-просмотр</h3><div class="panel-sub">${esc(live.message || "состояние go2rtc")}</div></div>${badge(liveTone, liveLabels[live.state] || live.state || "-")}</div>
          <div class="panel-body"><dl class="kv"><dt>Транспорт</dt><dd>${esc(String(live.transport || "").toUpperCase() || "-")}</dd><dt>PID</dt><dd class="num">${live.pid || "-"}</dd><dt>Источников</dt><dd class="num">${live.sources || 0}</dd><dt>API</dt><dd class="mono">${esc(live.api_listen || "-")}</dd></dl><p class="hint mt-12">go2rtc слушает API только на loopback. В браузер проксируются только /api/ws и /api/frame.jpeg с проверкой сессии и src.</p></div>
        </div>
        <div class="panel">
          <div class="panel-head"><div><h3 class="panel-title">Оценка ресурсов</h3><div class="panel-sub">эвристика, а не гарантия</div></div><span class="num">${est.max_cameras || "-"} камер</span></div>
          <div class="panel-body">
            <dl class="kv">
              <dt>Целевой максимум</dt><dd class="num">${est.target_max_cameras || "-"}</dd>
              <dt>CPU</dt><dd class="num">${est.cpu_cores || "-"} ядер × 3 = ${est.cpu_factor || "-"}</dd>
              <dt>Память</dt><dd class="num">до ${est.memory_cap_cameras || "-"} камер по ${est.memory_per_camera_mib || 48} МиБ</dd>
              <dt>Текущий поток</dt><dd>${fmtBps(est.measured_write_bps || 0)}${est.bitrate_estimated ? " (оценка)" : ""}</dd>
              <dt>Глубина архива</dt><dd>${est.capacity_days > 0 ? `${Number(est.capacity_days).toFixed(1)} дн.` : "нет данных"}</dd>
              <dt>Свободно в бюджете</dt><dd>${est.remaining_days > 0 ? `${Number(est.remaining_days).toFixed(1)} дн.` : "нет данных"}</dd>
            </dl>
            <p class="hint mt-12">${esc(est.basis || "")}</p>
          </div>
        </div>
      </div>
      <div class="panel mt-16">
        <div class="panel-head"><div><h3 class="panel-title">Процессы записи</h3><div class="panel-sub">${recs.length} активных ffmpeg</div></div><span class="small faint">${sys.version ? `версия ${esc(sys.version)}` : ""}</span></div>
        ${recRows ? `<div class="table-wrap"><table class="table"><thead><tr><th>Камера</th><th>Состояние</th><th>Запуск</th><th>Последний сегмент</th><th>Рестартов</th><th>PID</th><th>Ошибка</th></tr></thead><tbody>${recRows}</tbody></table></div>` : `<div class="panel-body"><p class="small muted mb-0">Нет активных процессов записи. Включите камеру и выберите режим, отличный от "Без записи".</p></div>`}
      </div>
      <p class="small faint mt-16">Система: ${esc(sys.system ? `${sys.system.hostname} · ${sys.system.os}/${sys.system.arch} · ${sys.system.timezone}` : "")} · uptime ${fmtDuration(hw.uptime_seconds || 0)}. Оценка максимального числа камер зависит от модели роутера, битрейта, разрешения и версии прошивки; проверяйте реальную нагрузку после подключения.</p>`;
    const refresh = view.querySelector("#monitorRefresh");
    if (refresh) refresh.addEventListener("click", () => load().catch((err) => toast(humanError(err), "error")));
    topbarGuard(!!sys.guard);
  }
  await load();
  state.timers.push(setInterval(() => {
    if (!document.hidden) load().catch(() => {});
  }, 10000));
}

async function renderSettings(view, ctx) {
  const isAdmin = state.user && state.user.role === "admin";
  const [settingsRes, usersRes] = await Promise.all([
    api("/api/settings"),
    isAdmin ? api("/api/users") : Promise.resolve({ users: [] }),
  ]);
  if (!ctx.isCurrent()) return;
  let cfg = settingsRes.config;
  let users = usersRes.users || [];

  const roleLabel = (role) => (role === "admin" ? "Администратор" : "Наблюдатель");
  const check = (id, checked, label, hint = "") => `<label class="check${hint ? " span-2" : ""}"><input type="checkbox" id="${id}"${checked ? " checked" : ""}><span>${esc(label)}${hint ? `<span class="hint">${esc(hint)}</span>` : ""}</span></label>`;
  const numberField = (id, label, value, min, max, hint = "") => `<div class="field"><label for="${id}">${esc(label)}</label><input id="${id}" type="number" min="${min}" max="${max}" step="1" value="${esc(value)}">${hint ? `<div class="hint">${esc(hint)}</div>` : ""}</div>`;

  const passwordPanel = `<div class="panel">
    <div class="panel-head"><div><h3 class="panel-title">Пароль пользователя</h3><div class="panel-sub">${esc(state.user ? state.user.username : "")} · ${esc(roleLabel(state.user ? state.user.role : ""))}</div></div>${icon("key", 18)}</div>
    <div class="panel-body">
      <form id="passwordForm" class="form-grid" novalidate>
        <div id="passwordError" class="error-box hidden span-2" role="alert"></div>
        <div class="field"><label for="pwCurrent">Текущий пароль</label><input id="pwCurrent" type="password" autocomplete="current-password" required></div>
        <div class="field"><label for="pwNew">Новый пароль</label><input id="pwNew" type="password" autocomplete="new-password" minlength="10" required><div class="hint">Не короче 10 символов.</div></div>
        <div class="field"><label for="pwConfirm">Повторите новый пароль</label><input id="pwConfirm" type="password" autocomplete="new-password" minlength="10" required></div>
        <div class="span-2 form-actions" style="margin-top:0"><button type="submit" class="btn btn--primary" id="pwSave">${icon("save", 15)}Сменить пароль</button></div>
      </form>
    </div>
  </div>`;

  const adminForm = `<form id="settingsForm" class="stack" novalidate>
    <div class="panel">
      <div class="panel-head"><div><h3 class="panel-title">Сеть и доступ</h3><div class="panel-sub">веб-интерфейс и параметры сессий</div></div>${icon("lock", 18)}</div>
      <div class="panel-body">
        <div class="form-grid">
          <div class="field"><label for="setListen">Адрес HTTP-сервера</label><input id="setListen" type="text" value="${esc(cfg.server.listen)}" autocomplete="off"><div class="hint">Например, 0.0.0.0:8088. По умолчанию порт доступен в локальной сети и не пробрасывается наружу.</div></div>
          ${numberField("setSessionTtl", "Срок сессии, часов", cfg.server.session_ttl_hours, 1, 720)}
          ${numberField("setMaxLogin", "Неудачных попыток входа до блокировки", cfg.server.max_login_attempts, 3, 20)}
          ${check("setTrustProxy", cfg.server.trust_proxy_tls, "Доверять X-Forwarded-Proto от обратного прокси", "Включайте только если NVR стоит за настроенным reverse proxy с HTTPS.")}
          <div class="field"><label for="setTlsCert">TLS-сертификат (путь к PEM)</label><input id="setTlsCert" type="text" value="${esc(cfg.server.tls_cert || "")}" autocomplete="off" placeholder="не используется"><div class="hint">Для HTTPS задайте сертификат и ключ. Без них интерфейс работает по HTTP в локальной сети или через VPN.</div></div>
          <div class="field"><label for="setTlsKey">TLS-ключ (путь к PEM)</label><input id="setTlsKey" type="text" value="${esc(cfg.server.tls_key || "")}" autocomplete="off" placeholder="не используется"></div>
        </div>
        <p class="hint mt-12">Изменение адреса, TLS и срока сессии применяется только после перезапуска службы. Не открывайте порт веб-интерфейса в интернет: используйте локальную сеть или VPN.</p>
      </div>
    </div>
    <div class="panel">
      <div class="panel-head"><div><h3 class="panel-title">Запись и архив</h3><div class="panel-sub">видео пишется без перекодирования</div></div>${icon("archive", 18)}</div>
      <div class="panel-body">
        <div class="form-grid">
          ${numberField("setSegment", "Длина сегмента, секунд", cfg.recording.segment_seconds, 10, 600, "Меньше сегмент: точнее шкала и меньше потеря при сбое, но больше файлов.")}
          ${numberField("setProbe", "Периодическая проверка потоков, секунд", cfg.recording.probe_seconds, 30, 3600, "ffprobe периодически проверяет основной поток. 0 не допускается.")}
          ${numberField("setStale", "Сегментов без прогресса до перезапуска", cfg.recording.stale_segments, 2, 20, "Watchdog перезапускает ffmpeg, если новые сегменты не появляются.")}
          ${numberField("setBackoff", "Максимальная пауза переподключения, секунд", cfg.recording.max_backoff_seconds, 5, 300)}
        </div>
        <p class="hint mt-12">Пути к ffmpeg, ffprobe и go2rtc задаются установщиком и через веб-интерфейс не изменяются. Хранилище настраивается в отдельном разделе.</p>
      </div>
    </div>
    <div class="panel">
      <div class="panel-head"><div><h3 class="panel-title">Онлайн-просмотр</h3><div class="panel-sub">локальный go2rtc, только для авторизованных пользователей</div></div>${icon("live", 18)}</div>
      <div class="panel-body">
        <div class="form-grid">
          ${check("setLiveEnabled", cfg.live.enabled, "Включить онлайн-просмотр", "Запись работает независимо от live. go2rtc API слушает только loopback.")}
          <div class="field"><label for="setLiveTransport">Транспорт live</label><select id="setLiveTransport"><option value="mse"${cfg.live.transport === "mse" ? " selected" : ""}>MSE (без дополнительных портов)</option><option value="webrtc"${cfg.live.transport === "webrtc" ? " selected" : ""}>WebRTC (ниже задержка, порт 18555 в LAN)</option></select><div class="hint">MSE работает через тот же HTTP-порт. WebRTC требует доступ к TCP/UDP 18555 в локальной сети.</div></div>
          <div class="field"><label for="setLivePublic">Публичный кандидат WebRTC (необязательно)</label><input id="setLivePublic" type="text" value="${esc(cfg.live.webrtc_public || "")}" autocomplete="off" placeholder="например, 192.168.1.1:18555"><div class="hint">Нужен только если браузер не может определить локальный адрес сам. Не указывайте внешний адрес роутера.</div></div>
          <div class="span-2"><dl class="kv"><dt>API go2rtc</dt><dd class="mono">${esc(cfg.live.api_listen)}</dd><dt>WebRTC listen</dt><dd class="mono">${esc(cfg.live.webrtc_listen)}</dd></dl></div>
        </div>
      </div>
    </div>
    <div class="panel">
      <div class="panel-head"><div><h3 class="panel-title">Мониторинг и защита ресурсов</h3><div class="panel-sub">при критической нагрузке приостанавливается только live</div></div>${icon("shield", 18)}</div>
      <div class="panel-body">
        <div class="form-grid form-grid--3">
          ${check("setGuard", cfg.monitor.guard_enabled, "Включить защиту ресурсов", "Запись сохраняет приоритет. Сетевые настройки роутера NVR не меняет.")}
          ${numberField("setMonInterval", "Интервал измерений, секунд", cfg.monitor.interval_seconds, 2, 60)}
          ${numberField("setCpuHigh", "CPU: порог перегрузки, %", cfg.monitor.cpu_high_percent, 30, 99)}
          ${numberField("setCpuRec", "CPU: порог восстановления, %", cfg.monitor.cpu_recover_percent, 10, 98)}
          ${numberField("setMemLow", "Память: низкий остаток, %", cfg.monitor.mem_low_percent, 2, 50)}
          ${numberField("setMemRec", "Память: восстановление, %", cfg.monitor.mem_recover_percent, 3, 80)}
          ${numberField("setTarget", "Целевой максимум камер", cfg.monitor.target_max_cameras, 1, 16, "Используется в оценке. Реальное число камер зависит от нагрузки.")}
        </div>
      </div>
    </div>
    <div class="form-actions" style="border-top:0;padding-top:0">
      <div id="settingsError" class="error-box hidden" role="alert" style="flex:1 1 100%"></div>
      <div id="settingsSuccess" class="success-box hidden" style="flex:1 1 100%"></div>
      <button type="submit" class="btn btn--primary" id="settingsSave">${icon("save", 15)}Сохранить настройки</button>
    </div>
  </form>`;

  const viewerBox = `<div class="panel"><div class="panel-head"><div><h3 class="panel-title">Параметры</h3><div class="panel-sub">просмотр без права изменения</div></div></div><div class="panel-body"><dl class="kv">
    <dt>Адрес HTTP</dt><dd class="mono">${esc(cfg.server.listen)}</dd>
    <dt>Сегмент записи</dt><dd>${cfg.recording.segment_seconds} с</dd>
    <dt>Проверка потоков</dt><dd>${cfg.recording.probe_seconds} с</dd>
    <dt>Live</dt><dd>${cfg.live.enabled ? `включён (${String(cfg.live.transport).toUpperCase()})` : "отключён"}</dd>
    <dt>Защита ресурсов</dt><dd>${cfg.monitor.guard_enabled ? "включена" : "отключена"}</dd>
  </dl><p class="hint mt-12">Изменение настроек и управление пользователями доступно администратору.</p></div></div>`;

  const usersPanel = isAdmin ? `<div class="panel">
    <div class="panel-head"><div><h3 class="panel-title">Пользователи</h3><div class="panel-sub">роли: администратор и наблюдатель</div></div><span id="usersCount" class="badge badge--neutral">${users.length}</span></div>
    <div id="usersList"></div>
    <div class="panel-body" style="border-top:1px solid var(--line)">
      <div class="field-label" style="margin-bottom:10px">Новый пользователь</div>
      <form id="addUserForm" class="form-grid" novalidate>
        <div class="field"><label for="newUserName">Имя пользователя</label><input id="newUserName" type="text" autocomplete="off" maxlength="32" placeholder="например, operator1"></div>
        <div class="field"><label for="newUserPass">Пароль</label><input id="newUserPass" type="password" autocomplete="new-password" minlength="10"><div class="hint">Не короче 10 символов. Потребуется смена при первом входе.</div></div>
        <div class="field"><label for="newUserRole">Роль</label><select id="newUserRole"><option value="viewer">Наблюдатель</option><option value="admin">Администратор</option></select></div>
        <div class="field" style="justify-content:flex-end"><button type="submit" class="btn" id="addUserBtn">${icon("plus", 15)}Создать</button></div>
      </form>
    </div>
  </div>` : "";

  const backupPanel = isAdmin ? `<div class="panel">
    <div class="panel-head"><div><h3 class="panel-title">Резервная копия</h3><div class="panel-sub">настройки, камеры и пользователи</div></div>${icon("shield", 18)}</div>
    <div class="panel-body">
      <form id="backupForm" class="stack" novalidate>
        <div class="field"><label for="backupPass">Парольная фраза для шифрования</label><input id="backupPass" type="password" autocomplete="new-password" minlength="8" placeholder="не короче 8 символов"><div class="hint">Файл шифруется AES-256-GCM. Без фразы восстановить его невозможно.</div></div>
        <button type="submit" class="btn" id="backupBtn">${icon("download", 15)}Скачать резервную копию</button>
      </form>
      <div class="divider"></div>
      <form id="restoreForm" class="stack" novalidate>
        <div class="field"><label for="restoreFile">Файл .nvrbackup</label><input id="restoreFile" type="file" accept=".nvrbackup,application/octet-stream"></div>
        <div class="field"><label for="restorePass">Парольная фраза</label><input id="restorePass" type="password" autocomplete="off"></div>
        <button type="submit" class="btn btn--danger" id="restoreBtn">${icon("upload", 15)}Восстановить конфигурацию</button>
      </form>
      <div id="restoreNotice" class="success-box hidden mt-12"></div>
      <p class="hint mt-12">Восстановленная конфигурация применяется после перезапуска службы. Текущие сессии будут сброшены.</p>
    </div>
  </div>` : "";

  const infoPanel = `<div class="panel panel--pad">
    <h3 class="panel-title">Доступ и безопасность</h3>
    <ul class="steps" style="margin-top:10px">
      <li>Администратор управляет камерами, хранилищем, настройками и пользователями.</li>
      <li>Наблюдатель может смотреть live, архив, события и журнал, но не менять конфигурацию.</li>
      <li>Пароль администратора по умолчанию одноразовый: смените его при первом входе.</li>
      <li>Сетевые порты роутера NVR не изменяет. Для внешнего доступа используйте VPN.</li>
      <li>Веб-интерфейс не запускает shell-команды и не принимает пути к исполняемым файлам.</li>
    </ul>
  </div>`;

  view.innerHTML = `<div class="page-head"><p>Параметры приложения, пользователи и резервные копии. Часть сетевых настроек применяется после перезапуска службы.</p><div class="page-actions"><button type="button" class="btn btn--sm" id="settingsRefresh">${icon("refresh", 15)}Обновить</button></div></div>
    <div class="settings-layout">
      <div class="settings-main">
        ${passwordPanel}
        ${isAdmin ? adminForm : viewerBox}
      </div>
      <div class="settings-aside">
        ${usersPanel}
        ${backupPanel}
        ${infoPanel}
      </div>
    </div>`;

  view.querySelector("#settingsRefresh").addEventListener("click", () => renderSettings(view, ctx).catch((err) => toast(humanError(err), "error")));

  const passwordForm = view.querySelector("#passwordForm");
  passwordForm.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const errBox = view.querySelector("#passwordError");
    errBox.classList.add("hidden");
    const cur = view.querySelector("#pwCurrent").value;
    const next = view.querySelector("#pwNew").value;
    const confirm = view.querySelector("#pwConfirm").value;
    const fail = (msg) => { errBox.textContent = msg; errBox.classList.remove("hidden"); };
    if (next.length < 10) return fail("Новый пароль должен быть не короче 10 символов.");
    if (next !== confirm) return fail("Новый пароль и подтверждение не совпадают.");
    const btn = view.querySelector("#pwSave");
    setBusy(btn, true, "Смена...");
    try {
      await api("/api/auth/password", { method: "POST", body: { current_password: cur, new_password: next } });
      passwordForm.reset();
      state.user.must_change_password = false;
      toast("Пароль изменён", "ok");
    } catch (err) {
      fail(humanError(err));
    } finally {
      setBusy(btn, false);
    }
  });

  if (isAdmin) {
    const settingsForm = view.querySelector("#settingsForm");
    const errBox = view.querySelector("#settingsError");
    const okBox = view.querySelector("#settingsSuccess");
    settingsForm.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      errBox.classList.add("hidden");
      okBox.classList.add("hidden");
      const out = JSON.parse(JSON.stringify(cfg));
      const val = (id) => view.querySelector(`#${id}`).value;
      out.server.listen = val("setListen").trim();
      out.server.session_ttl_hours = Number(val("setSessionTtl"));
      out.server.max_login_attempts = Number(val("setMaxLogin"));
      out.server.trust_proxy_tls = view.querySelector("#setTrustProxy").checked;
      out.server.tls_cert = val("setTlsCert").trim();
      out.server.tls_key = val("setTlsKey").trim();
      out.recording.segment_seconds = Number(val("setSegment"));
      out.recording.probe_seconds = Number(val("setProbe"));
      out.recording.stale_segments = Number(val("setStale"));
      out.recording.max_backoff_seconds = Number(val("setBackoff"));
      out.live.enabled = view.querySelector("#setLiveEnabled").checked;
      out.live.transport = val("setLiveTransport");
      out.live.webrtc_public = val("setLivePublic").trim();
      out.monitor.guard_enabled = view.querySelector("#setGuard").checked;
      out.monitor.interval_seconds = Number(val("setMonInterval"));
      out.monitor.cpu_high_percent = Number(val("setCpuHigh"));
      out.monitor.cpu_recover_percent = Number(val("setCpuRec"));
      out.monitor.mem_low_percent = Number(val("setMemLow"));
      out.monitor.mem_recover_percent = Number(val("setMemRec"));
      out.monitor.target_max_cameras = Number(val("setTarget"));
      const btn = view.querySelector("#settingsSave");
      setBusy(btn, true, "Сохранение...");
      try {
        const res = await api("/api/settings", { method: "PUT", body: out });
        cfg = res.config;
        okBox.innerHTML = res.restart_required
          ? "Настройки сохранены. Для сетевых параметров, TLS или срока сессии требуется перезапуск службы: он применит новые значения."
          : "Настройки сохранены и применены.";
        okBox.classList.remove("hidden");
        toast("Настройки сохранены", "ok");
      } catch (err) {
        errBox.textContent = humanError(err);
        errBox.classList.remove("hidden");
      } finally {
        setBusy(btn, false);
      }
    });
  }

  if (isAdmin) {
    const usersList = view.querySelector("#usersList");
    function renderUsers() {
      usersList.innerHTML = users.length
        ? users.map((u) => {
            const self = state.user && u.username === state.user.username;
            return `<div class="user-row">
              <div class="row row--between"><div><strong>${esc(u.username)}</strong>${self ? ' <span class="small faint">(вы)</span>' : ""}</div><div class="row">${badge(u.role === "admin" ? "info" : "neutral", roleLabel(u.role))}${u.must_change_password ? badge("warn", "смена пароля") : badge("ok", "активен")}</div></div>
              <div class="row mt-8">${!self ? `<button type="button" class="btn btn--sm btn--ghost" data-reset-user="${esc(u.username)}">${icon("key", 14)}Сбросить пароль</button>` : ""}${!self && u.username !== "admin" ? `<button type="button" class="btn btn--sm btn--ghost" data-delete-user="${esc(u.username)}" style="color:var(--danger)">${icon("trash", 14)}Удалить</button>` : ""}</div>
            </div>`;
          }).join("")
        : '<p class="small muted panel-body mb-0">Пользователей нет.</p>';
      usersList.querySelectorAll("[data-reset-user]").forEach((b) => b.addEventListener("click", () => openResetPasswordDialog(b.dataset.resetUser)));
      usersList.querySelectorAll("[data-delete-user]").forEach((b) => {
        b.addEventListener("click", async () => {
          const username = b.dataset.deleteUser;
          const res = await confirmDialog({ title: "Удалить пользователя?", message: `Учётная запись "${username}" будет удалена, её сессии будут завершены.`, confirmLabel: "Удалить", danger: true });
          if (!res.confirmed) return;
          try {
            await api(`/api/users/${encodeURIComponent(username)}`, { method: "DELETE" });
            toast("Пользователь удалён", "ok");
            await refreshUsers();
          } catch (err) {
            toast(humanError(err), "error");
          }
        });
      });
    }
    async function refreshUsers() {
      const res = await api("/api/users");
      users = res.users || [];
      view.querySelector("#usersCount").textContent = String(users.length);
      renderUsers();
    }
    function openResetPasswordDialog(username) {
      const d = openModal({
        title: `Новый пароль: ${username}`,
        body: `<form id="resetForm" novalidate><p class="modal-text">После сброса пользователь войдёт с временным паролем и должен будет заменить его при первом входе.</p><div class="field mt-12"><label for="resetPass">Временный пароль</label><input id="resetPass" type="password" autocomplete="new-password" minlength="10"></div><div id="resetError" class="error-box hidden mt-12" role="alert"></div></form>`,
        footer: `<button type="button" class="btn" data-modal-close>Отмена</button><button type="submit" form="resetForm" class="btn btn--primary" id="resetSave">Сбросить пароль</button>`,
      });
      d.querySelector("#resetForm").addEventListener("submit", async (ev) => {
        ev.preventDefault();
        const errBox = d.querySelector("#resetError");
        const pass = d.querySelector("#resetPass").value;
        if (pass.length < 10) {
          errBox.textContent = "Пароль должен быть не короче 10 символов.";
          errBox.classList.remove("hidden");
          return;
        }
        const btn = d.querySelector("#resetSave");
        setBusy(btn, true, "Сброс...");
        try {
          await api(`/api/users/${encodeURIComponent(username)}/password`, { method: "POST", body: { password: pass } });
          closeModal();
          toast("Пароль сброшен", "ok");
        } catch (err) {
          setBusy(btn, false);
          errBox.textContent = humanError(err);
          errBox.classList.remove("hidden");
        }
      });
    }
    renderUsers();
    const addForm = view.querySelector("#addUserForm");
    addForm.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const btn = view.querySelector("#addUserBtn");
      setBusy(btn, true, "Создание...");
      try {
        await api("/api/users", { method: "POST", body: { username: view.querySelector("#newUserName").value.trim(), password: view.querySelector("#newUserPass").value, role: view.querySelector("#newUserRole").value } });
        addForm.reset();
        toast("Пользователь создан", "ok");
        await refreshUsers();
      } catch (err) {
        toast(humanError(err), "error");
      } finally {
        setBusy(btn, false);
      }
    });

    view.querySelector("#backupForm").addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const btn = view.querySelector("#backupBtn");
      const pass = view.querySelector("#backupPass").value;
      if (pass.length < 8) {
        toast("Парольная фраза должна быть не короче 8 символов", "warn");
        return;
      }
      setBusy(btn, true, "Шифрование...");
      try {
        const blob = await apiBlob("/api/config/backup", { method: "POST", body: { passphrase: pass } });
        downloadBlob(blob, "netcraze-nvr-backup.nvrbackup");
        toast("Резервная копия сохранена", "ok");
      } catch (err) {
        toast(humanError(err), "error");
      } finally {
        setBusy(btn, false);
      }
    });
    view.querySelector("#restoreForm").addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const btn = view.querySelector("#restoreBtn");
      const file = view.querySelector("#restoreFile").files[0];
      const pass = view.querySelector("#restorePass").value;
      const notice = view.querySelector("#restoreNotice");
      if (!file) return toast("Выберите файл резервной копии", "warn");
      if (pass.length < 8) return toast("Парольная фраза должна быть не короче 8 символов", "warn");
      const res = await confirmDialog({ title: "Восстановить конфигурацию?", message: "Текущие настройки, камеры и пользователи будут заменены данными из резервной копии после перезапуска службы. Текущие сессии будут сброшены.", confirmLabel: "Восстановить", danger: true });
      if (!res.confirmed) return;
      setBusy(btn, true, "Восстановление...");
      try {
        if (file.size > 8 * 1024 * 1024) throw new Error("Файл резервной копии слишком большой.");
        const buf = await file.arrayBuffer();
        const bytes = new Uint8Array(buf);
        let binary = "";
        for (let i = 0; i < bytes.length; i += 0x8000) binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
        const data = btoa(binary);
        await api("/api/config/restore", { method: "POST", body: { passphrase: pass, data } });
        notice.textContent = "Конфигурация записана. Перезапустите службу NVR, после чего войдите снова. До перезапуска текущий процесс продолжает работать по старым настройкам.";
        notice.classList.remove("hidden");
        toast("Конфигурация восстановлена, требуется перезапуск", "ok", 8000);
      } catch (err) {
        toast(humanError(err), "error", 8000);
      } finally {
        setBusy(btn, false);
      }
    });
  }
}

async function renderLogs(view, ctx) {
  let level = "INFO";
  let limit = 200;
  const isAdmin = state.user && state.user.role === "admin";
  async function load() {
    const body = view.querySelector("#logBody");
    if (!body) return;
    body.innerHTML = loadingBlock("Загрузка журнала");
    try {
      const res = await api(`/api/system/logs?level=${encodeURIComponent(level)}&limit=${limit}`);
      if (!ctx.isCurrent() || !body.isConnected) return;
      const entries = (res.entries || []).slice().reverse();
      body.innerHTML = entries.length
        ? `<ul class="log-list">${entries.map((e) => `<li class="log-line"><span class="log-time">${esc(fmtDateTime(e.time))}</span><span class="log-level log-level--${esc(e.level)}">${esc(e.level)}</span><span class="log-message">${esc(e.message)}</span></li>`).join("")}</ul>`
        : emptyBlock("logs", "Журнал пуст", "События появятся после начала работы NVR.", "");
    } catch (err) {
      if (!ctx.isCurrent() || !body.isConnected) return;
      body.innerHTML = errorBlock(err);
      const retry = body.querySelector("[data-retry-page]");
      if (retry) retry.addEventListener("click", load);
    }
  }
  view.innerHTML = `<div class="page-head"><p>Журнал приложения с маскированием паролей и токенов. Файл app.log ограничен 2 МиБ и ротируется.${isAdmin ? ' Кнопка "Скачать диагностику" собирает ZIP с логами и состоянием для передачи разработчику.' : ""}</p><div class="page-actions">${isAdmin ? `<button type="button" class="btn btn--sm btn--primary" id="logsDiag">${icon("download", 15)}Скачать диагностику</button>` : ""}<button type="button" class="btn btn--sm" id="logsRefresh">${icon("refresh", 15)}Обновить</button></div></div>
    <div class="panel">
      <div class="log-toolbar" style="padding:12px 16px;margin:0;border-bottom:1px solid var(--line)">
        <label class="field" style="flex:0 1 150px"><span class="field-label">Минимальный уровень</span><select id="logsLevel"><option value="INFO">INFO и выше</option><option value="WARN">WARN и выше</option><option value="ERROR">Только ошибки</option></select></label>
        <label class="field" style="flex:0 1 120px"><span class="field-label">Записей</span><select id="logsLimit"><option value="100">100</option><option value="200" selected>200</option><option value="500">500</option></select></label>
      </div>
      <div id="logBody">${loadingBlock("Загрузка журнала")}</div>
    </div>`;
  view.querySelector("#logsLevel").addEventListener("change", (e) => { level = e.target.value; load(); });
  view.querySelector("#logsLimit").addEventListener("change", (e) => { limit = Number(e.target.value); load(); });
  view.querySelector("#logsRefresh").addEventListener("click", load);
  const diagBtn = view.querySelector("#logsDiag");
  if (diagBtn) {
    diagBtn.addEventListener("click", async () => {
      setBusy(diagBtn, true, "Сбор диагностики...");
      try {
        const blob = await apiBlob("/api/system/diagnostics", { method: "GET" });
        const stamp = new Date().toISOString().replace(/[-:]/g, "").replace(/\..+$/, "").replace("T", "-");
        downloadBlob(blob, `netcraze-nvr-diagnostics-${stamp}.zip`);
        toast("Диагностика сохранена", "ok");
      } catch (err) {
        toast(humanError(err), "error", 8000);
      } finally {
        setBusy(diagBtn, false);
      }
    });
  }
  await load();
}

async function renderUpdates(view, ctx) {
  async function load() {
    const res = await api("/api/system/updates");
    if (!ctx.isCurrent()) return;
    const comps = res.components || [];
    const update = res.update || {};
    view.innerHTML = `<div class="page-head"><p>Версия приложения и компонентов. Обновление выполняется установщиком из локального пакета: веб-интерфейс не скачивает файлы и не запускает команды.</p><div class="page-actions"><button type="button" class="btn btn--sm" id="updatesRefresh">${icon("refresh", 15)}Обновить</button></div></div>
      <div class="status-band">
        <div class="stat"><div class="stat-label">Netcraze NVR Manager</div><div class="stat-value" style="font-size:22px">${esc(res.version || state.version || "-")}</div><div class="stat-meta">режим обновления: ${esc(res.mode || "offline")}</div></div>
        <div class="stat"><div class="stat-label">Прошивка камер</div><div class="stat-value" style="font-size:22px">ONVIF / RTSP</div><div class="stat-meta">видео stream copy, без перекодирования</div></div>
        <div class="stat"><div class="stat-label">Зависимости</div><div class="stat-value">${comps.filter((c) => c.available).length}<span class="unit"> / ${comps.length}</span></div><div class="stat-meta">ffmpeg, ffprobe, go2rtc</div></div>
        <div class="stat"><div class="stat-label">Автономность</div><div class="stat-value" style="font-size:22px">0</div><div class="stat-meta">облачных сервисов и внешних CDN</div></div>
      </div>
      <div class="settings-layout">
        <div class="settings-main">
          <div class="panel"><div class="panel-head"><div><h3 class="panel-title">Компоненты</h3><div class="panel-sub">пути задаются установщиком</div></div></div><div class="panel-body">
            <div class="component-list">${comps.map((c) => `<div class="component-row"><div><div class="component-name">${esc(c.name)}</div><div class="component-path">${esc(c.path || "")}</div></div><div class="component-version">${c.available ? esc(c.version || "доступен") : `<span style="color:var(--danger)">${esc(c.error || "не найден")}</span>`}</div></div>`).join("")}</div>
          </div></div>
          <div class="panel"><div class="panel-head"><div><h3 class="panel-title">Обновление</h3><div class="panel-sub">офлайн, с сохранением настроек и откатом</div></div>${icon("updates", 18)}</div><div class="panel-body">
            <p class="small muted" style="margin-top:0">${esc(update.summary || "")}</p>
            <ol class="steps">${(update.steps || []).map((s) => `<li>${esc(s)}</li>`).join("")}</ol>
            <div class="field mt-16"><span class="field-label">Откат к предыдущей версии</span><pre class="code-block"><code>${esc(update.rollback || "install.sh rollback")}</code></pre></div>
          </div></div>
        </div>
        <div class="settings-aside">
          <div class="panel panel--pad"><h3 class="panel-title">Контроль обновлений</h3><ul class="steps" style="margin-top:10px"><li>Проверяйте SHA-256 пакета перед установкой.</li><li>Обновление не выполняется из веб-интерфейса: нет удалённого запуска команд.</li><li>Архив и настройки сохраняются при обновлении.</li><li>Перед обновлением скачайте резервную копию конфигурации.</li></ul></div>
          <div class="panel panel--pad"><h3 class="panel-title">Поддержка</h3><p class="hint mt-12">Netcraze NVR Manager: видеть камеры, писать архив и управлять роутером без облака. Автор: vitosamintm.</p></div>
        </div>
      </div>`;
    view.querySelector("#updatesRefresh").addEventListener("click", () => load().catch((err) => toast(humanError(err), "error")));
  }
  await load();
}
