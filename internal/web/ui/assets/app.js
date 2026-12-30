import {
  state,
  api,
  esc,
  icon,
  applyTheme,
  readTheme,
  closeModal,
  humanError,
  toast,
} from "./core.js";
import { PAGES } from "./pages.js";
import "./player.js";

const root = document.getElementById("app");
let clockTimer = null;
let shellStatusBusy = false;
let shellStatusTimer = null;

const GROUP_ORDER = ["Наблюдение", "Система", "Сервис"];

function nowClock() {
  return new Date().toLocaleTimeString("ru-RU", { hour12: false });
}

function loadingHTML(text = "Загрузка...") {
  return `<div class="loading"><span class="spinner" aria-hidden="true"></span><span>${esc(text)}</span></div>`;
}

function brandMark() {
  return `<span class="brand-mark" aria-hidden="true"><i></i><i></i><i></i><i></i></span>`;
}

function authDiagram() {
  return `<svg class="diagram" viewBox="0 0 540 196" role="img" aria-label="Схема: IP-камеры подключаются к роутеру с NVR, запись идёт на внешний накопитель">
    <rect class="box" x="1" y="12" width="112" height="46" rx="4"/>
    <rect class="box" x="1" y="75" width="112" height="46" rx="4"/>
    <rect class="box" x="1" y="138" width="112" height="46" rx="4"/>
    <text x="16" y="33" class="text-strong">CAM 01</text><text x="16" y="47">RTSP / H.264</text>
    <text x="16" y="96" class="text-strong">CAM 02</text><text x="16" y="110">RTSP / H.265</text>
    <text x="16" y="159" class="text-strong">CAM 03</text><text x="16" y="173">ONVIF / PTZ</text>
    <path class="line" d="M113 35 C145 35 150 92 180 92"/>
    <path class="line" d="M113 98 C145 98 150 98 180 98"/>
    <path class="line" d="M113 161 C145 161 150 104 180 104"/>
    <rect class="box-accent" x="180" y="48" width="170" height="104" rx="6"/>
    <circle class="led" cx="198" cy="67" r="3"/>
    <text x="208" y="71" class="text-strong">РОУТЕР · NVR CORE</text>
    <text x="196" y="92">Go + FFmpeg video copy</text>
    <text x="196" y="108">go2rtc · ONVIF · архив</text>
    <text x="196" y="124">2-8 камер · 1 ГБ RAM</text>
    <path class="line" d="M350 100 H396" stroke-dasharray="3 4"/>
    <path class="line" d="M350 86 C370 86 378 86 396 86" stroke="var(--accent)" stroke-width="1.3"/>
    <rect class="box" x="396" y="60" width="130" height="94" rx="4"/>
    <text x="410" y="82" class="text-strong">USB / NVMe / NAS</text>
    <text x="410" y="100">fMP4-сегменты</text>
    <text x="410" y="116">циклическая запись</text>
    <text x="410" y="132">без облака</text>
    <path class="line" d="M250 152 V174 M242 166 L250 174 L258 166"/>
    <text x="270" y="176">запись</text>
  </svg>`;
}

function loginHTML(notice = "", tone = "error") {
  return `<div class="auth">
    <section class="auth-art">
      <div class="auth-brand">${brandMark()}<span class="brand-text"><strong>Netcraze NVR Manager</strong><span>локальное видеонаблюдение</span></span></div>
      <div class="auth-art-main">
        <h1>Видеонаблюдение остаётся в вашей сети</h1>
        <p class="auth-lead">Роутер сам принимает RTSP-потоки, пишет архив на внешний накопитель и показывает live в браузере. Без облака, без перекодирования видео при записи и без открытых наружу портов по умолчанию.</p>
        ${authDiagram()}
      </div>
      <div class="auth-facts">
        <div class="fact"><strong>2-8</strong><span>камер на роутере</span></div>
        <div class="fact"><strong>H.264 / H.265</strong><span>видео stream copy</span></div>
        <div class="fact"><strong>0</strong><span>облачных сервисов</span></div>
      </div>
    </section>
    <section class="auth-form-side">
      <div class="auth-panel">
        <h2>Вход в NVR</h2>
        <p>Доступ только для пользователей этого роутера. Сессия хранится в памяти службы.</p>
        ${notice ? (tone === "info" ? `<div class="warning-strip warning-strip--info" style="margin-bottom:14px">${icon("info", 17)}<div>${esc(notice)}</div></div>` : `<div class="error-box" role="alert">${esc(notice)}</div>`) : ""}
        <form id="loginForm" class="auth-form" novalidate>
          <div id="loginError" class="error-box hidden" role="alert"></div>
          <div class="field"><label for="loginUser">Пользователь</label><input id="loginUser" name="username" type="text" autocomplete="username" autocapitalize="none" spellcheck="false" required autofocus></div>
          <div class="field"><label for="loginPass">Пароль</label><input id="loginPass" name="password" type="password" autocomplete="current-password" required></div>
          <button class="btn btn--primary btn--block" id="loginBtn" type="submit">${icon("logout", 16)}Войти</button>
        </form>
        <p class="auth-note">Первый пароль администратора задаётся при установке и печатается установщиком. Он также лежит в файле initial-admin-password в каталоге конфигурации, доступном только root. Смените его при первом входе. Если пароль утерян, выполните на роутере netcraze-nvr reset-admin и перезапустите службу.</p>
      </div>
    </section>
  </div>`;
}

function passwordGateHTML() {
  return `<div class="gate">
    <div class="gate-panel">
      <div class="gate-brand">${brandMark()}<span class="brand-text"><strong>Netcraze NVR Manager</strong><span>первый вход</span></span></div>
      <div class="panel">
        <div class="panel-head"><div><h2 class="panel-title" style="font-size:15px">Задайте постоянный пароль</h2><div class="panel-sub">${esc(state.user ? state.user.username : "admin")} · временный пароль нужно заменить</div></div>${icon("key", 18)}</div>
        <div class="panel-body">
          <p class="small muted" style="margin-top:0">Одноразовый пароль выдан установщиком. Придумайте новый пароль не короче 10 символов. После смены временный файл удаляется, а другие сессии пользователя завершаются.</p>
          <form id="gateForm" class="stack" novalidate>
            <div id="gateError" class="error-box hidden" role="alert"></div>
            <div class="field"><label for="gateCurrent">Временный пароль</label><input id="gateCurrent" type="password" autocomplete="current-password" required></div>
            <div class="field"><label for="gateNew">Новый пароль</label><input id="gateNew" type="password" autocomplete="new-password" minlength="10" required><div class="hint">Не короче 10 символов.</div></div>
            <div class="field"><label for="gateConfirm">Повторите новый пароль</label><input id="gateConfirm" type="password" autocomplete="new-password" minlength="10" required></div>
            <div class="row row--between"><button type="button" class="btn btn--ghost" id="gateLogout">Выйти</button><button type="submit" class="btn btn--primary" id="gateSave">${icon("save", 15)}Сменить и продолжить</button></div>
          </form>
        </div>
      </div>
    </div>
  </div>`;
}

function setAuth(data) {
  state.user = data.user || null;
  state.csrf = data.csrf_token || "";
  state.version = data.version || "";
}

function stopShellTimers() {
  if (clockTimer) clearInterval(clockTimer);
  clockTimer = null;
  if (shellStatusTimer) clearInterval(shellStatusTimer);
  shellStatusTimer = null;
  if (state.shellStatusTimer) clearInterval(state.shellStatusTimer);
  state.shellStatusTimer = null;
}

function softCleanup() {
  for (const id of state.timers) clearInterval(id);
  state.timers = [];
  for (const fn of state.cleanup) {
    try {
      fn();
    } catch {
      /* cleanup must not break navigation */
    }
  }
  state.cleanup = [];
  closeModal();
  document.body.classList.remove("nav-open");
}

function showLogin(notice = "", tone = "error") {
  state.routeSeq++;
  stopShellTimers();
  softCleanup();
  state.shellReady = false;
  state.user = null;
  state.csrf = "";
  state.version = "";
  document.title = "Вход - Netcraze NVR Manager";
  history.replaceState({}, "", "/");
  root.innerHTML = loginHTML(notice, tone);
  const form = root.querySelector("#loginForm");
  const errBox = root.querySelector("#loginError");
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    errBox.classList.add("hidden");
    const username = root.querySelector("#loginUser").value.trim();
    const password = root.querySelector("#loginPass").value;
    if (!username || !password) {
      errBox.textContent = "Введите имя пользователя и пароль.";
      errBox.classList.remove("hidden");
      return;
    }
    const btn = root.querySelector("#loginBtn");
    btn.disabled = true;
    btn.innerHTML = `<span class="spinner" style="width:14px;height:14px;border-width:2px"></span><span>Проверка...</span>`;
    try {
      const data = await api("/api/auth/login", { method: "POST", body: { username, password }, suppressAuth: true });
      setAuth(data);
      if (data.password_change_required) {
        showPasswordGate();
        return;
      }
      history.replaceState({}, "", "/");
      startShell();
    } catch (err) {
      errBox.textContent = humanError(err);
      errBox.classList.remove("hidden");
      root.querySelector("#loginPass").focus();
    } finally {
      btn.disabled = false;
      btn.innerHTML = `${icon("logout", 16)}Войти`;
    }
  });
  const userInput = root.querySelector("#loginUser");
  if (userInput) setTimeout(() => userInput.focus(), 30);
}

function showPasswordGate() {
  state.routeSeq++;
  stopShellTimers();
  softCleanup();
  state.shellReady = false;
  document.title = "Смена пароля - Netcraze NVR Manager";
  root.innerHTML = passwordGateHTML();
  const form = root.querySelector("#gateForm");
  const errBox = root.querySelector("#gateError");
  root.querySelector("#gateLogout").addEventListener("click", doLogout);
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    errBox.classList.add("hidden");
    const cur = root.querySelector("#gateCurrent").value;
    const next = root.querySelector("#gateNew").value;
    const confirm = root.querySelector("#gateConfirm").value;
    const fail = (msg) => {
      errBox.textContent = msg;
      errBox.classList.remove("hidden");
    };
    if (next.length < 10) return fail("Новый пароль должен быть не короче 10 символов.");
    if (next !== confirm) return fail("Новый пароль и подтверждение не совпадают.");
    const btn = root.querySelector("#gateSave");
    btn.disabled = true;
    btn.innerHTML = `<span class="spinner" style="width:14px;height:14px;border-width:2px"></span><span>Сохранение...</span>`;
    try {
      await api("/api/auth/password", { method: "POST", body: { current_password: cur, new_password: next } });
      const me = await api("/api/auth/me", { suppressAuth: true });
      setAuth(me);
      if (me.user && me.user.must_change_password) {
        fail("Пароль не был принят, попробуйте ещё раз.");
        return;
      }
      toast("Пароль изменён", "ok");
      startShell();
    } catch (err) {
      fail(humanError(err));
    } finally {
      btn.disabled = false;
      btn.innerHTML = `${icon("save", 15)}Сменить и продолжить`;
    }
  });
  setTimeout(() => {
    const el = root.querySelector("#gateCurrent");
    if (el) el.focus();
  }, 30);
}

async function doLogout() {
  try {
    await api("/api/auth/logout", { method: "POST", suppressAuth: true });
  } catch {
    /* logout must still clear the local screen */
  }
  showLogin("Вы вышли из системы.", "info");
}

function navGroups() {
  const groups = [];
  for (const label of GROUP_ORDER) {
    const items = Object.entries(PAGES).filter(([, p]) => p.group === label);
    if (items.length) groups.push({ label, items });
  }
  return groups;
}

function shellHTML() {
  const groups = navGroups();
  const nav = groups.map((g) => `<div class="nav-label">${esc(g.label)}</div>${g.items.map(([path, page]) => `<a class="nav-link" href="${path}" data-link data-nav="${path}">${icon(page.icon, 17)}<span>${esc(page.title)}</span></a>`).join("")}`).join("");
  const isAdmin = state.user && state.user.role === "admin";
  return `<div class="shell">
    <aside class="sidebar" id="sidebar" aria-label="Навигация">
      <a class="brand" href="/" data-link>${brandMark()}<span class="brand-text"><strong>Netcraze NVR</strong><span>Manager</span></span></a>
      <nav class="nav">${nav}</nav>
      <div class="sidebar-foot">
        <div class="server-state"><i class="dot dot--info" id="sidebarDot"></i><div><strong id="sidebarMain">Проверка состояния</strong><span id="sidebarSub">данные обновляются</span></div></div>
        <button type="button" class="theme-button" data-theme-toggle><span data-theme-icon>${icon(readTheme() === "light" ? "moon" : "sun", 16)}</span><span data-theme-label>${readTheme() === "light" ? "Тёмная тема" : "Светлая тема"}</span></button>
        <div class="author">v${esc(state.version || "dev")} · vitosamintm</div>
      </div>
    </aside>
    <div class="main">
      <header class="topbar">
        <button type="button" class="icon-btn nav-toggle" id="navToggle" aria-label="Открыть меню" aria-controls="sidebar" aria-expanded="false">${icon("menu", 20)}</button>
        <div class="topbar-title"><span class="crumb">Netcraze NVR</span><h1 class="page-title" id="pageTitle">Сводка</h1></div>
        <div class="topbar-right">
          <span class="chip hidden" id="guardChip" style="padding:4px 8px">${icon("shield", 14)}<span>Защита ресурсов</span></span>
          <span class="clock" id="clock">${esc(nowClock())}</span>
          <span class="userbox"><span class="user-name">${esc(state.user ? state.user.username : "")}</span><span class="user-role">${isAdmin ? "администратор" : "наблюдатель"}</span></span>
          <button type="button" class="icon-btn" id="logoutBtn" title="Выйти" aria-label="Выйти">${icon("logout", 18)}</button>
        </div>
      </header>
      <main id="view" class="view" tabindex="-1"></main>
    </div>
    <div class="scrim" id="scrim"></div>
  </div>`;
}

function setActiveNav(path) {
  document.querySelectorAll("[data-nav]").forEach((a) => {
    const active = a.dataset.nav === path;
    a.classList.toggle("active", active);
    if (active) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  });
}

function closeMobileNav() {
  document.body.classList.remove("nav-open");
  const btn = document.getElementById("navToggle");
  if (btn) btn.setAttribute("aria-expanded", "false");
}

function openMobileNav() {
  document.body.classList.add("nav-open");
  const btn = document.getElementById("navToggle");
  if (btn) btn.setAttribute("aria-expanded", "true");
}

async function refreshShellStatus() {
  if (shellStatusBusy || !state.shellReady) return;
  shellStatusBusy = true;
  try {
    const sys = await api("/api/system/status");
    if (!state.shellReady) return;
    const chip = document.getElementById("guardChip");
    if (chip) chip.classList.toggle("hidden", !sys.guard);
    const main = document.getElementById("sidebarMain");
    const sub = document.getElementById("sidebarSub");
    const dot = document.getElementById("sidebarDot");
    if (!main || !sub || !dot) return;
    const sum = sys.summary || {};
    if (sum.cameras_total === 0) {
      main.textContent = "Камеры не добавлены";
      sub.textContent = "Настройте камеры и хранилище";
      dot.className = "dot dot--warn";
    } else if (!sys.storage || !sys.storage.valid) {
      main.textContent = `${sum.recording || 0} пишут · ${sum.cameras_online || 0}/${sum.cameras_enabled || 0} онлайн`;
      sub.textContent = sys.storage && sys.storage.configured ? "Хранилище недоступно" : "Хранилище не настроено";
      dot.className = "dot dot--danger";
    } else {
      main.textContent = `${sum.recording || 0} пишут · ${sum.cameras_online || 0}/${sum.cameras_enabled || 0} онлайн`;
      sub.textContent = sys.guard ? "Live приостановлен защитой" : "Архив и запись активны";
      dot.className = `dot ${sys.guard ? "dot--warn" : sum.reconnecting > 0 ? "dot--warn" : "dot--ok"}`;
    }
  } catch {
    if (state.shellReady) {
      const main = document.getElementById("sidebarMain");
      if (main) {
        main.textContent = "Нет связи с ядром";
        const sub = document.getElementById("sidebarSub");
        if (sub) sub.textContent = "Проверьте службу NVR";
      }
    }
  } finally {
    shellStatusBusy = false;
  }
}

function startClock() {
  if (clockTimer) clearInterval(clockTimer);
  const tick = () => {
    const el = document.getElementById("clock");
    if (el) el.textContent = nowClock();
  };
  tick();
  clockTimer = setInterval(tick, 1000);
}

function startShell() {
  softCleanup();
  stopShellTimers();
  root.innerHTML = shellHTML();
  state.shellReady = true;
  applyTheme(readTheme());
  const navToggle = document.getElementById("navToggle");
  const scrim = document.getElementById("scrim");
  const logout = document.getElementById("logoutBtn");
  if (navToggle) navToggle.addEventListener("click", () => (document.body.classList.contains("nav-open") ? closeMobileNav() : openMobileNav()));
  if (scrim) scrim.addEventListener("click", closeMobileNav);
  if (logout) logout.addEventListener("click", doLogout);
  startClock();
  refreshShellStatus();
  shellStatusTimer = setInterval(() => {
    if (!document.hidden) refreshShellStatus();
  }, 45000);
  state.shellStatusTimer = shellStatusTimer;
  renderRoute();
}

function normalizePath(pathname) {
  let p = pathname || "/";
  if (p === "/index.html") return "/";
  p = p.replace(/\/+$/, "");
  return p === "" ? "/" : p;
}

function routeErrorHTML(err) {
  return `<div class="error-panel"><span>${icon("warning", 20)}</span><div><h3>Не удалось открыть раздел</h3><p>${esc(humanError(err))}</p><button type="button" class="btn btn--sm" id="routeRetry">${icon("refresh", 15)}Повторить</button></div></div>`;
}

function renderRoute() {
  if (!state.shellReady) return;
  softCleanup();
  closeMobileNav();
  const path = normalizePath(location.pathname);
  const page = PAGES[path];
  const seq = ++state.routeSeq;
  const view = document.getElementById("view");
  const titleEl = document.getElementById("pageTitle");
  setActiveNav(path);
  if (!page) {
    document.title = "Страница не найдена - Netcraze NVR Manager";
    if (titleEl) titleEl.textContent = "Страница не найдена";
    if (view) {
      view.innerHTML = `<div class="empty" style="margin-top:16px">${icon("search", 30)}<h3>Раздел не найден</h3><p>Проверьте адрес или вернитесь на сводку.</p><a class="btn btn--primary btn--sm" href="/" data-link>На сводку</a></div>`;
      view.focus({ preventScroll: true });
    }
    return;
  }
  document.title = `${page.title} - Netcraze NVR Manager`;
  if (titleEl) titleEl.textContent = page.title;
  if (!view) return;
  view.innerHTML = loadingHTML();
  view.focus({ preventScroll: true });
  const ctx = { isCurrent: () => seq === state.routeSeq };
  Promise.resolve()
    .then(() => page.render(view, ctx))
    .catch((err) => {
      if (seq !== state.routeSeq) return;
      if (err && (err.code === "unauthorized" || err.code === "password_change_required")) return;
      view.innerHTML = routeErrorHTML(err);
      const retry = view.querySelector("#routeRetry");
      if (retry) retry.addEventListener("click", renderRoute);
    });
}

function navigate(url, replace = false) {
  if (!state.shellReady) return;
  if (replace) history.replaceState({}, "", url);
  else history.pushState({}, "", url);
  renderRoute();
}

function bindGlobalOnce() {
  if (document.body.dataset.nvrBound === "1") return;
  document.body.dataset.nvrBound = "1";
  document.addEventListener("click", (ev) => {
    const themeBtn = ev.target.closest("[data-theme-toggle]");
    if (themeBtn) {
      const next = readTheme() === "light" ? "dark" : "light";
      applyTheme(next);
      return;
    }
    const link = ev.target.closest("a[data-link]");
    if (!link) return;
    if (ev.defaultPrevented || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey || (ev.button !== undefined && ev.button !== 0)) return;
    const url = new URL(link.getAttribute("href"), location.origin);
    if (url.origin !== location.origin) return;
    ev.preventDefault();
    if (!state.shellReady) return;
    navigate(url.pathname + url.search + url.hash);
  });
  window.addEventListener("popstate", () => {
    if (state.shellReady) renderRoute();
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") closeMobileNav();
  });
}

async function boot() {
  bindGlobalOnce();
  applyTheme(readTheme());
  state.onUnauthorized = () => {
    if (state.shellReady || state.user) showLogin("Сессия истекла. Войдите снова.", "info");
  };
  state.onPasswordRequired = () => {
    if (state.user) showPasswordGate();
    else showLogin("Требуется войти снова.", "error");
  };
  try {
    const me = await api("/api/auth/me", { suppressAuth: true });
    setAuth(me);
    if (me.user && me.user.must_change_password) showPasswordGate();
    else startShell();
  } catch (err) {
    showLogin(err && err.network ? "Не удалось связаться с ядром NVR. Убедитесь, что служба запущена." : "", "error");
  }
}

boot();
