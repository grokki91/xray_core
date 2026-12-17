// Панель xm: вход по разовому токену из фрагмента ссылки, разделы главной, профилей,
// диагностики, истории и обновления Xray.
// Данные в страницу — только через textContent (docs/architecture/interfaces.md §4).
"use strict";

// call — запрос к API панели. Изменяющий запрос несёт собственный заголовок; ответ с ошибкой —
// документ error, его поле error бросается исключением.
async function call(method, path, body) {
  const opt = { method: method, credentials: "same-origin", headers: {} };
  if (method !== "GET") {
    opt.headers["X-XM-Request"] = "1";
  }
  if (body !== undefined) {
    opt.headers["Content-Type"] = "application/json";
    opt.body = JSON.stringify(body);
  }
  const r = await fetch("/api/v1/" + path, opt);
  if (r.status === 204) {
    return null;
  }
  let doc;
  try {
    doc = await r.json();
  } catch (e) {
    throw { message: "ответ панели не прочитан (HTTP " + r.status + ")", hint: "" };
  }
  if (!r.ok) {
    throw doc.error;
  }
  return doc.data;
}

// login меняет токен из фрагмента ссылки на сессию. Фрагмент сразу убирается из адресной строки
// и истории: токен разовый, после обмена он бесполезен, но на виду ему быть незачем.
async function login() {
  const m = /^#token=([A-Za-z0-9_-]+)$/.exec(location.hash);
  if (!m) {
    return;
  }
  history.replaceState(null, "", location.pathname);
  await call("POST", "session", { token: m[1] });
}

// show — сообщение над карточками: успех скрывается через несколько секунд, ошибка остаётся до
// следующего действия.
let shown = 0;
function show(text, isError) {
  const el = document.getElementById("message");
  el.textContent = text;
  el.className = isError ? "error" : "ok";
  el.hidden = text === "";
  const n = ++shown;
  if (text !== "" && !isError) {
    setTimeout(() => {
      if (n === shown) {
        el.hidden = true;
      }
    }, 4000);
  }
}

// icon — значок из шаблона #icons: разметка значков постоянная и лежит в index.html. Имя
// передаётся строкой-литералом прямо в вызове: по таким вызовам тест сверяет шаблон.
function icon(name) {
  const i = document.createElement("i");
  i.className = "ic";
  const svg = document.getElementById("icons").content.querySelector('svg[data-name="' + name + '"]');
  i.append(svg.cloneNode(true));
  return i;
}

// icons — значки для заготовок data-icon в разметке.
function icons() {
  for (const el of document.querySelectorAll("i[data-icon]")) {
    el.replaceWith(Object.assign(icon(el.dataset.icon), { className: el.className }));
  }
}

// Разделы: каждый показывает карточки, в data-views которых он назван; класс view-<раздел> у
// body меняет раскладку (на главной история — короче).
let view = "home";
function go(name) {
  view = name;
  document.body.className = "view-" + name;
  for (const b of document.querySelectorAll("#nav button")) {
    b.classList.toggle("active", b.dataset.view === name);
    if (b.dataset.view === name) {
      document.getElementById("view-title").textContent = b.textContent;
    }
  }
  for (const c of document.querySelectorAll(".card[data-views]")) {
    c.classList.toggle("off", !c.dataset.views.split(" ").includes(name));
  }
  window.scrollTo(0, 0);
}

// Тема: по системе, пока пользователь не выбрал; выбор — light или dark — хранится в браузере.
function dark() {
  const t = document.documentElement.dataset.theme;
  return t ? t === "dark" : matchMedia("(prefers-color-scheme: dark)").matches;
}

// Хранилище браузера может быть отключено: тогда выбор действует до перезагрузки.
function theme() {
  let t = "";
  try {
    t = localStorage.getItem("xm-theme");
  } catch (e) {}
  if (t === "light" || t === "dark") {
    document.documentElement.dataset.theme = t;
  }
  document.getElementById("theme").replaceChildren(dark() ? icon("sun") : icon("moon"));
}

function toggleTheme() {
  const t = dark() ? "light" : "dark";
  document.documentElement.dataset.theme = t;
  try {
    localStorage.setItem("xm-theme", t);
  } catch (e) {}
  theme();
}

// fill заменяет содержимое списка парами «название — значение»; пустые значения пропускаются.
// Третий элемент пары — класс значка состояния, в котором показывается значение.
function fill(id, rows) {
  const dl = document.getElementById(id);
  dl.replaceChildren();
  for (const [name, value, badge] of rows) {
    if (value === "") {
      continue;
    }
    const dt = document.createElement("dt");
    dt.textContent = name;
    const dd = document.createElement("dd");
    if (badge) {
      const span = document.createElement("span");
      span.className = "badge " + badge;
      span.textContent = value;
      dd.append(span);
    } else {
      dd.textContent = value;
    }
    dl.append(dt, dd);
  }
}

const verdicts = {
  ok: "работает",
  degraded: "работает не полностью",
  down: "не работает",
  unknown: "не определено",
};

function client(c) {
  if (!c.works) {
    return "не подключится (" + c.reason + ")";
  }
  return c.condition === "" ? "подключится" : "подключится, если " + c.condition;
}

function update(u) {
  if (u.version !== "") {
    return "доступен Xray " + u.version + " (проверено " + u.checked + ")";
  }
  return u.checked === "" ? "" : "новее нет (проверено " + u.checked + ")";
}

// Заголовок главной карточки по вердикту состояния.
const heroTitles = {
  ok: "Сервер работает",
  degraded: "Сервер работает не полностью",
  down: "Сервер не работает",
  unknown: "Состояние не определено",
};

// stats — показатели главной карточки: значок (элемент), подпись, значение; пустые пропускаются.
function stats(rows) {
  const box = document.getElementById("hero-stats");
  box.replaceChildren();
  for (const [ic, name, value] of rows) {
    if (value === "") {
      continue;
    }
    const div = document.createElement("div");
    div.className = "stat";
    const small = document.createElement("small");
    small.textContent = name;
    const b = document.createElement("b");
    b.textContent = value;
    const text = document.createElement("div");
    text.append(small, b);
    div.append(ic, text);
    box.append(div);
  }
}

// tone — класс цвета по вердикту; неизвестный вердикт — как unknown.
function tone(verdict) {
  return verdict in verdicts ? verdict : "unknown";
}

// setTone заменяет класс цвета элемента, не трогая остальные.
function setTone(el, t) {
  el.classList.remove(...Object.keys(verdicts));
  el.classList.add(t);
}

// render — главная по документу status (как xm status): итог, сведения о сервере и Xray, сеть,
// клиенты и строка состояния службы в боковой панели.
function render(st) {
  const h = st.health;
  const ok = h.verdict === "ok";
  const yes = (v) => (v ? "да" : "нет");
  const address = st.addresses.domain || st.addresses.ipv4 || st.addresses.ipv6;
  setTone(document.getElementById("status"), tone(h.verdict));
  document.getElementById("hero-title").textContent = heroTitles[h.verdict] || h.verdict;
  document.getElementById("hero-text").textContent = ok
    ? "Проблем не найдено" + (h.unchecked ? "; не проверено: " + h.unchecked : "")
    : h.cause + (h.action ? " — " + h.action : "");
  stats([
    [icon("globe"), "Адрес", address],
    [icon("server"), "Версия Xray", st.versions.xray],
    [icon("target"), "Порт", String(st.port)],
    [icon("users"), "Профилей", String(st.profiles)],
  ]);
  fill("server", [
    ["Состояние", verdicts[h.verdict] || h.verdict, tone(h.verdict)],
    ["Установлен", yes(st.installed)],
    ["Версия xm", st.versions.xm],
    ["Конфигурация", st.drift ? "расходится с состоянием: её правили вручную или она повреждена" : "совпадает с состоянием"],
    ["Профилей", String(st.profiles)],
  ]);
  fill("xray", [
    ["Версия", st.versions.xray],
    ["Служба", st.service.active + " (" + st.service.sub + ")"],
    ["Автозапуск", yes(st.service.enabled)],
    ["Перезапусков", String(st.service.restarts)],
    ["Обновление", update(st.update)],
  ]);
  fill("net", [
    ["IPv4", st.addresses.ipv4],
    ["IPv6", st.addresses.ipv6],
    ["Домен", st.addresses.domain],
    ["Порт", String(st.port)],
  ]);
  fill("clients", st.clients.map((c) => [c.name, client(c)]));
  const active = st.service.active === "active";
  setTone(document.getElementById("side-status"), active ? "ok" : "down");
  document.getElementById("side-service").textContent = active ? "Служба работает" : "Служба: " + st.service.active;
  document.getElementById("side-port").textContent = "Порт: " + st.port;
  document.getElementById("side-version").textContent = "xm " + st.versions.xm;
  for (const id of ["status", "info", "network", "side-status"]) {
    document.getElementById(id).hidden = false;
  }
}

// button — кнопка с подписью, классом вида и необязательным значком (элементом).
function button(text, action, cls, ic) {
  const b = document.createElement("button");
  b.type = "button";
  b.className = "btn " + (cls || "soft small");
  if (ic) {
    b.append(ic);
  }
  b.append(text);
  b.addEventListener("click", action);
  return b;
}

function failed(e) {
  show(e.message + (e.hint ? " — " + e.hint : ""), true);
}

// svg — QR с сервера: готовый SVG разбирается как документ SVG и переносится узлами, без вставки
// разметки строкой; скрипты в нём политика содержимого не пустит.
function svg(text) {
  const doc = new DOMParser().parseFromString(text, "image/svg+xml");
  const root = doc.documentElement;
  if (root.localName !== "svg" || doc.getElementsByTagName("parsererror").length > 0) {
    throw { message: "QR не прочитан", hint: "" };
  }
  return document.importNode(root, true);
}

// renderProfile — ссылки профиля с копированием, QR и клиенты, которым ссылка не подойдёт.
let current = "";
function renderProfile(p) {
  current = p.name;
  document.getElementById("profile-name").textContent = p.name;
  const links = document.getElementById("links");
  links.replaceChildren();
  for (const l of p.links) {
    const li = document.createElement("li");
    const head = document.createElement("div");
    head.className = "addr";
    const addr = document.createElement("span");
    addr.textContent = l.address;
    head.append(addr, button("Копировать", () => {
      navigator.clipboard.writeText(l.uri).then(() => show("Ссылка скопирована", false), failed);
    }, "soft small", icon("copy")));
    const code = document.createElement("code");
    code.textContent = l.uri;
    li.append(head, code);
    links.append(li);
  }
  document.getElementById("qr-address").textContent = "QR для адреса " + p.qr_address;
  document.getElementById("qr").replaceChildren(svg(p.qr_svg));
  const unfit = document.getElementById("unfit");
  unfit.replaceChildren();
  for (const u of p.unfit) {
    unfit.append(item("Не подключится: " + u.client + " (" + u.reason + ")"));
  }
  for (const c of document.querySelectorAll("#profile-list .chip")) {
    c.classList.toggle("active", c.dataset.name === current);
  }
  document.getElementById("profile").hidden = false;
}

async function openProfile(name) {
  try {
    renderProfile(await call("GET", "profiles/" + encodeURIComponent(name)));
    go("profiles");
    show("", false);
  } catch (e) {
    failed(e);
  }
}

// removeProfile — удаление открытого профиля с подтверждением: Xray перестанет принимать
// идентификатор и shortId профиля; у профилей, созданных до shortId на профиль (ADR-0054), shortId
// общий — рукопожатие REALITY по их ссылке проходит, от утечки защищает только смена ключей.
async function removeProfile() {
  const name = current;
  if (!confirm("Удалить профиль «" + name + "»? Xray перестанет принимать его идентификатор и shortId. " +
      "Профиль, созданный до shortId на профиль, делит shortId с другими: его ссылка по-прежнему позволит " +
      "убедиться, что это сервер REALITY; если она могла утечь, нужна смена ключей: xm rotate-keys.")) {
    return;
  }
  try {
    await call("DELETE", "profiles/" + encodeURIComponent(name));
    current = "";
    document.getElementById("profile").hidden = true;
    await refresh();
    show("Профиль «" + name + "» удалён", false);
  } catch (e) {
    failed(e);
  }
}

async function addProfile() {
  const input = document.getElementById("new-name");
  try {
    const p = await call("POST", "profiles", { name: input.value.trim() });
    input.value = "";
    await refresh();
    renderProfile(p);
    go("profiles");
    show("Профиль «" + p.name + "» создан", false);
  } catch (e) {
    failed(e);
  }
}

// loadProfiles — список профилей (как xm list): плитка открывает профиль.
async function loadProfiles() {
  const list = document.getElementById("profile-list");
  const ps = (await call("GET", "profiles")).profiles;
  list.replaceChildren();
  for (const p of ps) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "chip" + (p.enabled ? "" : " disabled") + (p.name === current ? " active" : "");
    b.dataset.name = p.name;
    b.title = p.enabled ? p.name : p.name + " (выключен)";
    b.append(p.name, icon("chevron"));
    b.addEventListener("click", () => openProfile(p.name));
    const li = document.createElement("li");
    li.append(b);
    list.append(li);
  }
  if (ps.length === 0) {
    list.append(item("Профилей нет", "muted"));
  }
  document.getElementById("profiles").hidden = false;
}

// Диагностика (как xm diag): запуск длительной операцией, ход по /api/v1/jobs/{id}, отчёт и
// история. Выводы — раздельно: факты, вероятные причины, гипотезы (diagnostics.md §1).
const diagHealth = {
  ok: "проблем не найдено",
  degraded: "работает не полностью",
  down: "не работает",
  unknown: "не определено",
};
// Этапы длительных операций (схема job).
const jobStages = { local: "проверки с самого сервера", update: "обновление Xray" };
const diagMarks = { ok: "ok", fail: "FAIL", skip: "skip", error: "ERR" };
const jobPoll = 1000;

function item(text, cls) {
  const li = document.createElement("li");
  li.textContent = text;
  if (cls) {
    li.className = cls;
  }
  return li;
}

function counts(s) {
  return "ok " + s.ok + ", fail " + s.fail + ", skip " + s.skip + ", error " + s.error;
}

// value — значение наблюдения: строка или число как есть, прочее — JSON-текстом.
function value(v) {
  return typeof v === "string" || typeof v === "number" || typeof v === "boolean" ? String(v) : JSON.stringify(v);
}

function finding(f) {
  const li = item(f.title);
  const more = [];
  if (f.alternatives && f.alternatives.length > 0) {
    more.push("Другие объяснения: " + f.alternatives.join("; "));
  }
  if (f.confirm) {
    more.push("Подтвердит: " + f.confirm);
  }
  if (f.refute) {
    more.push("Опровергнет: " + f.refute);
  }
  if (f.actions && f.actions.length > 0) {
    more.push("Что делать: " + f.actions.join("; "));
  }
  if (more.length > 0) {
    const ul = document.createElement("ul");
    ul.append(...more.map((t) => item(t, "muted")));
    li.append(ul);
  }
  return li;
}

// renderReport — документ diag-report: итог, выводы по классам, проверки с причинами и пределами.
function renderReport(r) {
  document.getElementById("report-title").textContent = "Отчёт " + r.id;
  fill("report-meta", [
    ["Итог", diagHealth[r.health] || r.health, tone(r.health)],
    ["Точка наблюдения", r.vantage.kind + " (" + r.vantage.id + ")"],
    ["Версия xm", r.env.xm],
    ["Версия Xray", r.env.xray],
    ["ОС", r.env.os],
    ["Проверки", counts(r.summary)],
  ]);
  const box = document.getElementById("report-findings");
  box.replaceChildren();
  // Класс вне трёх известных (новая версия схемы) — отдельной группой: не теряется и не
  // смешивается с фактами.
  const known = ["fact", "probable", "hypothesis"];
  for (const [cls, title] of [["fact", "Факты"], ["probable", "Вероятные причины"], ["hypothesis", "Гипотезы"], ["", "Прочее"]]) {
    const fs = r.findings.filter((f) => (cls === "" ? !known.includes(f.class) : f.class === cls));
    if (fs.length === 0) {
      continue;
    }
    const h = document.createElement("h4");
    h.textContent = title;
    const ul = document.createElement("ul");
    ul.append(...fs.map(finding));
    box.append(h, ul);
  }
  const checks = document.getElementById("report-checks");
  checks.replaceChildren();
  for (const o of r.observations) {
    const li = document.createElement("li");
    const mark = document.createElement("span");
    mark.className = "mark " + o.status;
    mark.textContent = diagMarks[o.status] || o.status;
    let text = o.check + (o.target ? " (" + o.target + ")" : "");
    if (o.value !== undefined) {
      text += ": " + value(o.value);
    }
    if (o.reason) {
      text += " — " + o.reason;
    }
    const span = document.createElement("span");
    span.textContent = text;
    li.append(mark, span);
    if (o.limits && o.limits.length > 0) {
      const lim = document.createElement("span");
      lim.className = "muted";
      lim.textContent = "предел: " + o.limits.join("; ");
      li.append(lim);
    }
    checks.append(li);
  }
  document.getElementById("report-note").textContent = r.health === "ok"
    ? "Проверено только с самого сервера: доступность порта снаружи и из сети клиента не измерена."
    : "";
  document.getElementById("report").hidden = false;
}

async function openReport(id) {
  try {
    renderReport(await call("GET", "diag/runs/" + encodeURIComponent(id)));
    go("diag");
    show("", false);
  } catch (e) {
    failed(e);
  }
}

// loadHistory — сохранённые отчёты, новые сверху; значок — итог и наличие провалов проверок.
async function loadHistory() {
  const runs = (await call("GET", "diag/runs")).runs;
  const list = document.getElementById("diag-history");
  list.replaceChildren();
  for (const run of runs.slice().reverse()) {
    const bad = run.summary.fail + run.summary.error > 0;
    const t = run.health === "ok" && bad ? "degraded" : tone(run.health);
    const mark = t === "ok" ? icon("ok") : t === "down" ? icon("fail") : icon("warn");
    mark.classList.add("state", t);
    const id = document.createElement("span");
    id.className = "id";
    id.textContent = run.id;
    const sum = document.createElement("span");
    sum.className = "sum";
    sum.textContent = (diagHealth[run.health] || run.health) + " (" + counts(run.summary) + ")";
    const li = document.createElement("li");
    li.append(mark, id, sum, button("Показать", () => openReport(run.id)));
    list.append(li);
  }
  if (runs.length === 0) {
    list.append(item("Отчётов нет", "empty"));
  }
  document.getElementById("history").hidden = false;
  document.getElementById("diag").hidden = false;
}

const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// follow запускает длительную операцию (POST path) и опрашивает её задание до итога: данные
// документа итога или исключение с его ошибкой. Ход — этап и время начала — в progress.
// Закрытие вкладки операцию не прерывает.
async function follow(path, progress, failure) {
  let job = await call("POST", path);
  const since = new Date(job.started * 1000).toLocaleTimeString();
  try {
    while (job.state === "running") {
      progress.textContent = "Идёт: " + (jobStages[job.stage] || job.stage) + ", с " + since;
      await sleep(jobPoll);
      job = await call("GET", "jobs/" + encodeURIComponent(job.id));
    }
  } finally {
    progress.textContent = "";
  }
  if (job.state !== "done") {
    throw (job.result && job.result.error) || { message: failure, hint: "" };
  }
  return job.result.data;
}

// busy — на время операции кнопки экрана недоступны.
async function busy(ids, action) {
  const btns = ids.map((id) => document.getElementById(id));
  btns.forEach((b) => (b.disabled = true));
  try {
    await action();
  } catch (e) {
    failed(e);
  } finally {
    btns.forEach((b) => (b.disabled = false));
  }
}

// runDiag — диагностика: итог diag-report; отчёт появится и в истории.
function runDiag() {
  return busy(["diag-run"], async () => {
    renderReport(await follow("diag/runs", document.getElementById("diag-progress"), "диагностика не завершилась"));
    await loadHistory();
    show("Диагностика завершена", false);
  });
}

// renderUpdate — документ update (как xm update): версии, проверенный диапазон, удержание.
function renderUpdate(u) {
  const yes = (v) => (v ? "да" : "нет");
  fill("update-result", [
    // current — версия до вызова: после обновления это прежняя.
    [u.updated ? "Была" : "Текущая", u.current],
    ["Рекомендуемая", u.target],
    ["Новейшая", u.latest],
    ["Проверенный диапазон", u.range.min + " — " + u.range.max],
    ["В диапазоне", u.target === "" ? "" : yes(u.in_range)],
    ["Удержание", u.held ? "включено: обновление только из CLI после снятия" : ""],
    ["Обновлено", u.updated ? "да" : ""],
    ["Проверено", u.checked],
    ["Не проверено", u.unchecked],
  ]);
  // Кнопка — только когда есть на что обновлять и версию не удерживают.
  document.getElementById("update-run").hidden = u.updated || u.held || u.target === "" || u.target === u.current;
}

function checkUpdate() {
  return busy(["update-check", "update-run"], async () => {
    renderUpdate(await call("POST", "update/check"));
    show("", false);
  });
}

// runUpdate — обновление Xray транзакцией с контролем; провал контроля — откат, итог — ошибка
// app.rolled_back. Перед запуском — подтверждение: служба перезапустится.
function runUpdate() {
  if (!confirm("Обновить Xray? Служба перезапустится, клиенты переподключатся; при провале контроля версия вернётся.")) {
    return Promise.resolve();
  }
  return busy(["update-check", "update-run"], async () => {
    renderUpdate(await follow("update", document.getElementById("update-progress"), "обновление не завершилось"));
    render(await call("GET", "status"));
    show("Xray обновлён", false);
  });
}

// refresh — состояние, список профилей и история диагностики: число профилей есть в первых двух.
async function refresh() {
  render(await call("GET", "status"));
  await loadProfiles();
  await loadHistory();
  document.getElementById("update").hidden = false;
}

async function load() {
  try {
    await refresh();
    show("", false);
  } catch (e) {
    show(e.message + (e.hint ? " — " + e.hint : ""), true);
  }
}

// start: вход — первым делом, чтобы фрагмент с токеном ушёл из адресной строки раньше любого
// другого кода страницы.
async function start() {
  let entered = true;
  try {
    await login();
  } catch (e) {
    show(e.message + (e.hint ? " — " + e.hint : ""), true);
    entered = false;
  }
  icons();
  theme();
  document.getElementById("theme").addEventListener("click", toggleTheme);
  if (!entered) {
    return;
  }
  for (const b of document.querySelectorAll("#nav button")) {
    b.addEventListener("click", () => go(b.dataset.view));
  }
  document.getElementById("history-all").addEventListener("click", () => go("history"));
  document.getElementById("to-diag").addEventListener("click", () => go("diag"));
  document.getElementById("refresh").hidden = false;
  document.getElementById("refresh").addEventListener("click", load);
  document.getElementById("add").addEventListener("click", addProfile);
  document.getElementById("new-name").addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      addProfile();
    }
  });
  document.getElementById("profile-remove").addEventListener("click", removeProfile);
  document.getElementById("diag-run").addEventListener("click", runDiag);
  document.getElementById("update-check").addEventListener("click", checkUpdate);
  document.getElementById("update-run").addEventListener("click", runUpdate);
  go("home");
  await load();
}

start();
