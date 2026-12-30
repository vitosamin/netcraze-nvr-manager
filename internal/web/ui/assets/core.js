export const state = {
  user: null,
  csrf: "",
  version: "",
  shellReady: false,
  timers: [],
  cleanup: [],
  onUnauthorized: null,
  onPasswordRequired: null,
  routeSeq: 0,
  shellStatusTimer: null,
};

const ESC = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" };
export function esc(value) {
  return String(value ?? "").replace(/[&<>"']/g, (c) => ESC[c]);
}

const ICONS = {
  dashboard: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
  live: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="m10 9 5 3-5 3z"/>',
  archive: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 4v16M3 9h4M3 15h4M17 8.5l3 3.5-3 3.5"/>',
  cameras: '<rect x="3" y="7" width="13" height="10" rx="2"/><path d="m16 10 5-3v10l-5-3"/><path d="M7 17v3"/>',
  events: '<path d="M3 12h4l2-7 4 14 2-7h6"/>',
  storage: '<rect x="3" y="5" width="18" height="6" rx="2"/><rect x="3" y="14" width="18" height="6" rx="2"/><path d="M7 8h.01M7 17h.01"/>',
  monitor: '<path d="M3 13h4l2-8 4 14 2-8h6"/>',
  settings: '<path d="M4 6h9M16 6h4M4 12h3M10 12h10M4 18h7M14 18h6"/><circle cx="15" cy="6" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="12.5" cy="18" r="2"/>',
  logs: '<path d="M5 4h14v16H5z"/><path d="M8 8h8M8 12h8M8 16h5"/>',
  updates: '<path d="M12 3v12m0 0 4-4m-4 4-4-4"/><path d="M4 20h16"/>',
  menu: '<path d="M4 7h16M4 12h16M4 17h16"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
  moon: '<path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5Z"/>',
  logout: '<path d="M10 4H5v16h5M14 8l4 4-4 4M18 12H9"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  refresh: '<path d="M20 7v5h-5M4 17v-5h5"/><path d="M6.2 8.5A7 7 0 0 1 19 12M4.8 15.5A7 7 0 0 0 17.8 15.5"/>',
  search: '<circle cx="11" cy="11" r="6"/><path d="m16 16 4 4"/>',
  x: '<path d="m6 6 12 12M18 6 6 18"/>',
  check: '<path d="m5 12 4 4L19 6"/>',
  "chevron-left": '<path d="m15 5-7 7 7 7"/>',
  "chevron-right": '<path d="m9 5 7 7-7 7"/>',
  play: '<path d="m8 5 11 7-11 7z"/>',
  download: '<path d="M12 4v11m0 0 4-4m-4 4-4-4M4 20h16"/>',
  upload: '<path d="M12 16V5m0 0 4 4m-4-4-4 4M4 20h16"/>',
  edit: '<path d="m4 20 4.5-1 10-10-3.5-3.5-10 10z"/><path d="m13.5 6.5 3.5 3.5"/>',
  trash: '<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 10v7M14 10v7"/>',
  fullscreen: '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>',
  maximize: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M8 9h8M8 13h5"/>',
  shield: '<path d="M12 3 5 6v6c0 4 3 7 7 9 4-2 7-5 7-9V6z"/><path d="m9 12 2 2 4-4"/>',
  warning: '<path d="M12 4 3 20h18z"/><path d="M12 10v5M12 17.5v.1"/>',
  info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7.5v.1"/>',
  "camera-off": '<rect x="3" y="7" width="13" height="10" rx="2"/><path d="m16 10 5-3v10l-5-3M3 3l18 18"/>',
  lock: '<rect x="5" y="10" width="14" height="10" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/>',
  user: '<circle cx="12" cy="8" r="4"/><path d="M4 21c1-4 4-6 8-6s7 2 8 6"/>',
  key: '<circle cx="8" cy="15" r="4"/><path d="m11 12 8-8 2 2-2 2 2 2-3 3-2-2-2 2"/>',
  save: '<path d="M5 4h12l2 2v14H5z"/><path d="M8 4v5h7V4M8 20v-6h8v6"/>',
  clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
  "arrow-up": '<path d="m6 15 6-6 6 6"/>',
  "arrow-down": '<path d="m6 9 6 6 6-6"/>',
  "arrow-left": '<path d="m15 6-6 6 6 6"/>',
  "arrow-right": '<path d="m9 6 6 6-6 6"/>',
  "zoom-in": '<circle cx="11" cy="11" r="6"/><path d="m16 16 4 4M11 8v6M8 11h6"/>',
  "zoom-out": '<circle cx="11" cy="11" r="6"/><path d="m16 16 4 4M8 11h6"/>',
  stop: '<rect x="6" y="6" width="12" height="12" rx="1"/>',
  drive: '<path d="M4 6h16v12H4z"/><path d="M4 12h16M8 9h.01M8 15h.01"/>',
  router: '<rect x="4" y="9" width="16" height="10" rx="2"/><path d="M8 14h.01M12 14h.01M16 14h.01M8 6h8M12 3v3"/>',
  eye: '<path d="M2 12s4-7 10-7 10 7 10 7-4 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>',
  "chevron-down": '<path d="m6 9 6 6 6-6"/>',
};

export function icon(name, size = 18) {
  const body = ICONS[name];
  if (!body) return "";
  return `<svg class="icon" aria-hidden="true" width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">${body}</svg>`;
}

export function fmtBytes(n) {
  n = Number(n) || 0;
  if (n < 1024) return `${Math.round(n)} Б`;
  const units = ["КБ", "МБ", "ГБ", "ТБ"];
  let v = n;
  let i = -1;
  do {
    v /= 1024;
    i++;
  } while (v >= 1024 && i < units.length - 1);
  return `${v >= 100 ? v.toFixed(0) : v.toFixed(v >= 10 ? 1 : 2)} ${units[i]}`;
}

export function fmtBps(n) {
  n = Number(n) || 0;
  const units = ["бит/с", "Кбит/с", "Мбит/с", "Гбит/с"];
  let v = n;
  let i = 0;
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000;
    i++;
  }
  return `${v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)} ${units[i]}`;
}

export function fmtDuration(seconds) {
  seconds = Math.max(0, Number(seconds) || 0);
  if (seconds < 60) return `${Math.round(seconds)} с`;
  const total = Math.round(seconds);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  if (h > 0) return `${h} ч ${String(m).padStart(2, "0")} мин`;
  return `${m} мин ${String(s).padStart(2, "0")} с`;
}

export function pad2(n) {
  return String(n).padStart(2, "0");
}

export function parseDate(v) {
  if (!v) return null;
  const d = v instanceof Date ? v : new Date(v);
  return Number.isNaN(d.getTime()) ? null : d;
}

export function fmtClock(v) {
  const d = parseDate(v);
  if (!d) return "-";
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

export function fmtDate(v) {
  const d = parseDate(v);
  if (!d) return "-";
  return `${pad2(d.getDate())}.${pad2(d.getMonth() + 1)}.${d.getFullYear()}`;
}

export function fmtDateTime(v) {
  const d = parseDate(v);
  if (!d) return "-";
  return `${pad2(d.getDate())}.${pad2(d.getMonth() + 1)} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

export function fmtTimeShort(v) {
  const d = parseDate(v);
  if (!d) return "-";
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

export function localDateString(d = new Date()) {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

export function localDatetimeString(d = new Date()) {
  return `${localDateString(d)}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`;
}

export function dayBounds(dateStr) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(dateStr || "");
  if (!m) return null;
  const start = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]), 0, 0, 0, 0);
  const end = new Date(start.getFullYear(), start.getMonth(), start.getDate() + 1, 0, 0, 0, 0);
  return { start, end };
}

export function relativeTime(v) {
  const d = parseDate(v);
  if (!d) return "-";
  const diff = (Date.now() - d.getTime()) / 1000;
  if (diff >= 0 && diff < 60) return "только что";
  if (diff >= 0 && diff < 3600) return `${Math.floor(diff / 60)} мин назад`;
  if (diff >= 0 && diff < 86400) return `${Math.floor(diff / 3600)} ч назад`;
  return fmtDateTime(d);
}

export function recordModeLabel(mode) {
  return { continuous: "Непрерывно", schedule: "По расписанию", motion: "По движению", off: "Без записи" }[mode] || mode;
}

const RECORDER_STATES = {
  recording: { label: "Запись", tone: "ok" },
  starting: { label: "Запуск", tone: "info" },
  reconnecting: { label: "Переподключение", tone: "warn" },
  waiting_schedule: { label: "Вне расписания", tone: "neutral" },
  storage_not_configured: { label: "Хранилище не настроено", tone: "warn" },
  storage_missing: { label: "Хранилище недоступно", tone: "danger" },
  storage_low: { label: "Мало места", tone: "danger" },
  error: { label: "Ошибка", tone: "danger" },
};

export function recorderState(st) {
  return RECORDER_STATES[st] || { label: st || "Нет данных", tone: "neutral" };
}

const EVENT_STATES = {
  subscribed: { label: "ONVIF-события активны", tone: "ok" },
  connecting: { label: "Подключение событий", tone: "info" },
  error: { label: "События недоступны", tone: "danger" },
  unsupported: { label: "События не поддерживаются", tone: "neutral" },
  none: { label: "Нет ONVIF-событий", tone: "neutral" },
};

export function eventState(st) {
  return EVENT_STATES[st] || { label: st || "Нет данных", tone: "neutral" };
}

export function badge(tone, label, dot = false) {
  return `<span class="badge badge--${tone}">${dot ? '<i class="dot"></i>' : ""}${esc(label)}</span>`;
}

export function statusDot(tone) {
  return `<i class="dot dot--${tone || "off"}"></i>`;
}

export function isHevcSupported() {
  const v = document.createElement("video");
  const a = v.canPlayType('video/mp4; codecs="hvc1.1.6.L153.B0"');
  const b = v.canPlayType('video/mp4; codecs="hev1.1.6.L153.B0"');
  return ["probably", "maybe"].includes(a) || ["probably", "maybe"].includes(b);
}

export function humanError(err) {
  return err && err.message ? err.message : "Неизвестная ошибка";
}

export async function api(path, opts = {}) {
  const { method = "GET", body, raw = false, suppressAuth = false, signal } = opts;
  const headers = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (!["GET", "HEAD", "OPTIONS"].includes(method)) headers["X-CSRF-Token"] = state.csrf;
  let res;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      body: body !== undefined ? JSON.stringify(body) : undefined,
      signal,
    });
  } catch (e) {
    if (e && e.name === "AbortError") throw e;
    const err = new Error("Нет связи с ядром NVR. Проверьте, запущена ли служба.");
    err.network = true;
    throw err;
  }
  let data = null;
  const ct = res.headers.get("content-type") || "";
  if (ct.includes("application/json")) {
    try {
      data = await res.json();
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    if (res.status === 401 && !suppressAuth) {
      if (state.onUnauthorized) state.onUnauthorized();
      const err = new Error((data && data.error) || "Сессия истекла. Войдите снова.");
      err.code = "unauthorized";
      err.status = 401;
      throw err;
    }
    const err = new Error((data && data.error) || `Ошибка запроса (${res.status})`);
    err.code = data && data.code;
    err.status = res.status;
    if (res.status === 403 && err.code === "password_change_required" && !suppressAuth) {
      if (state.onPasswordRequired) state.onPasswordRequired();
    }
    throw err;
  }
  if (raw) return res;
  return data;
}

export async function apiBlob(path, { method = "POST", body } = {}) {
  const headers = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (!["GET", "HEAD"].includes(method)) headers["X-CSRF-Token"] = state.csrf;
  let res;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: "same-origin",
      cache: "no-store",
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new Error("Нет связи с ядром NVR. Проверьте, запущена ли служба.");
  }
  if (!res.ok) {
    let data = null;
    try {
      data = await res.json();
    } catch {
      data = null;
    }
    if (res.status === 401) {
      if (state.onUnauthorized) state.onUnauthorized();
    }
    if (res.status === 403 && data && data.code === "password_change_required") {
      if (state.onPasswordRequired) state.onPasswordRequired();
    }
    const err = new Error((data && data.error) || `Ошибка запроса (${res.status})`);
    err.code = data && data.code;
    throw err;
  }
  return res.blob();
}

export function downloadBlob(blob, filename) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 2000);
}

let toastHost = null;
export function toast(message, kind = "info", ms = 5000) {
  if (!toastHost) {
    toastHost = document.createElement("div");
    toastHost.className = "toasts";
    toastHost.setAttribute("aria-live", "polite");
    document.body.appendChild(toastHost);
  }
  const el = document.createElement("div");
  el.className = `toast toast--${kind}`;
  el.innerHTML = `<div class="toast-text">${esc(message)}</div><button class="toast-close icon-btn" aria-label="Закрыть" type="button">${icon("x", 14)}</button>`;
  el.querySelector(".toast-close").addEventListener("click", () => el.remove());
  toastHost.appendChild(el);
  setTimeout(() => {
    if (el.isConnected) el.remove();
  }, ms);
}

let modalEl = null;
function ensureModal() {
  if (modalEl) return modalEl;
  modalEl = document.createElement("dialog");
  modalEl.className = "modal";
  document.body.appendChild(modalEl);
  modalEl.addEventListener("click", (ev) => {
    if (ev.target === modalEl) closeModal();
  });
  return modalEl;
}

export function closeModal() {
  if (!modalEl) return;
  if (modalEl.open) modalEl.close();
  modalEl.innerHTML = "";
}

export function openModal({ title, body, footer = "", wide = false, onClose = null }) {
  const d = ensureModal();
  d.className = `modal${wide ? " modal--wide" : ""}`;
  d.setAttribute("aria-label", title);
  d.innerHTML = `<div class="modal-inner">
    <div class="modal-head"><h2 class="modal-title">${esc(title)}</h2><button type="button" class="icon-btn" data-modal-close aria-label="Закрыть">${icon("x", 18)}</button></div>
    <div class="modal-body">${body}</div>
    ${footer ? `<div class="modal-foot">${footer}</div>` : ""}
  </div>`;
  d.querySelectorAll("[data-modal-close]").forEach((b) => b.addEventListener("click", closeModal));
  if (onClose) d.addEventListener("close", onClose, { once: true });
  if (!d.open) d.showModal();
  return d;
}

export function confirmDialog({ title, message, confirmLabel = "Подтвердить", danger = false, checkboxLabel = "" }) {
  return new Promise((resolve) => {
    let result = { confirmed: false, checked: false };
    const close = (val) => {
      result = val;
      closeModal();
    };
    const d = openModal({
      title,
      body: `<p class="modal-text">${esc(message)}</p>${checkboxLabel ? `<label class="check modal-check"><input type="checkbox" id="confirmBox"><span>${esc(checkboxLabel)}</span></label>` : ""}`,
      footer: `<button type="button" class="btn" id="confirmCancel">Отмена</button><button type="button" class="btn ${danger ? "btn--danger" : "btn--primary"}" id="confirmOk">${esc(confirmLabel)}</button>`,
      onClose: () => resolve(result),
    });
    d.querySelector("#confirmCancel").addEventListener("click", () => close({ confirmed: false, checked: false }));
    d.querySelector("#confirmOk").addEventListener("click", () => {
      const box = d.querySelector("#confirmBox");
      close({ confirmed: true, checked: !!(box && box.checked) });
    });
  });
}

export function readTheme() {
  const t = document.documentElement.getAttribute("data-theme");
  return t === "light" ? "light" : "dark";
}

export function applyTheme(theme) {
  const next = theme === "light" ? "light" : "dark";
  document.documentElement.setAttribute("data-theme", next);
  try {
    localStorage.setItem("nvr-theme", next);
  } catch {
    /* storage may be disabled */
  }
  document.querySelectorAll("[data-theme-label]").forEach((el) => {
    el.textContent = next === "light" ? "Тёмная тема" : "Светлая тема";
  });
  document.querySelectorAll("[data-theme-icon]").forEach((el) => {
    el.innerHTML = icon(next === "light" ? "moon" : "sun", 16);
  });
}

export function toggleTheme() {
  applyTheme(readTheme() === "light" ? "dark" : "light");
}

export function clamp(v, lo, hi) {
  return Math.min(hi, Math.max(lo, v));
}

export function safeJson(v) {
  try {
    return JSON.parse(v);
  } catch {
    return null;
  }
}
