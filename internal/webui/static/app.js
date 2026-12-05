// Панель xm: вход по разовому токену из фрагмента ссылки, экраны состояния, профилей,
// диагностики и обновления Xray.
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

function show(text, isError) {
  const el = document.getElementById("message");
  el.textContent = text;
  el.className = isError ? "error" : "";
  el.hidden = text === "";
}

// fill заменяет содержимое списка парами «название — значение»; пустые значения пропускаются.
function fill(id, rows) {
  const dl = document.getElementById(id);
  dl.replaceChildren();
  for (const [name, value] of rows) {
    if (value === "") {
      continue;
    }
    const dt = document.createElement("dt");
    dt.textContent = name;
    const dd = document.createElement("dd");
    dd.textContent = value;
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

// render — экран состояния по документу status (как xm status).
function render(st) {
  const h = st.health;
  const yes = (v) => (v ? "да" : "нет");
  fill("server", [
    ["Установлен", yes(st.installed)],
    ["Состояние", verdicts[h.verdict] || h.verdict],
    ["Причина", h.verdict === "ok" ? "" : h.cause],
    ["Что делать", h.verdict === "ok" ? "" : h.action],
    ["Не проверено", h.verdict === "ok" ? h.unchecked : ""],
    ["Версия xm", st.versions.xm],
    ["Профилей", String(st.profiles)],
    ["Конфигурация", st.drift ? "расходится с состоянием: её правили вручную или она повреждена" : "совпадает с состоянием"],
  ].concat(st.clients.map((c) => ["Клиент " + c.name, client(c)])));
  fill("xray", [
    ["Версия", st.versions.xray],
    ["Служба", st.service.active + " (" + st.service.sub + ")"],
    ["Автозапуск", yes(st.service.enabled)],
    ["Перезапусков", String(st.service.restarts)],
    ["Обновление", update(st.update)],
  ]);
  fill("network", [
    ["IPv4", st.addresses.ipv4],
    ["IPv6", st.addresses.ipv6],
    ["Домен", st.addresses.domain],
    ["Порт", String(st.port)],
  ]);
  document.getElementById("status").hidden = false;
}

function button(text, action) {
  const b = document.createElement("button");
  b.type = "button";
  b.textContent = text;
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
function renderProfile(p) {
  document.getElementById("profile-name").textContent = p.name;
  const links = document.getElementById("links");
  links.replaceChildren();
  for (const l of p.links) {
    const li = document.createElement("li");
    const code = document.createElement("code");
    code.textContent = l.uri;
    li.append(l.address + ": ", code, button("Копировать", () => {
      navigator.clipboard.writeText(l.uri).then(() => show("Ссылка скопирована", false), failed);
    }));
    links.append(li);
  }
  document.getElementById("qr-address").textContent = "QR для адреса " + p.qr_address;
  document.getElementById("qr").replaceChildren(svg(p.qr_svg));
  const unfit = document.getElementById("unfit");
  unfit.replaceChildren();
  for (const u of p.unfit) {
    const li = document.createElement("li");
    li.textContent = "Не подключится: " + u.client + " (" + u.reason + ")";
    unfit.append(li);
  }
  document.getElementById("profile").hidden = false;
}

async function openProfile(name) {
  try {
    renderProfile(await call("GET", "profiles/" + encodeURIComponent(name)));
    show("", false);
  } catch (e) {
    failed(e);
  }
}

// removeProfile — удаление с подтверждением: Xray перестанет принимать идентификатор профиля, но
// рукопожатие REALITY по его ссылке проходит — от утечки ссылки защищает только смена ключей.
async function removeProfile(name) {
  if (!confirm("Удалить профиль «" + name + "»? Xray перестанет принимать его идентификатор. " +
      "Ссылка по-прежнему позволит убедиться, что это сервер REALITY: если она могла утечь, нужна смена ключей.")) {
    return;
  }
  try {
    await call("DELETE", "profiles/" + encodeURIComponent(name));
    if (document.getElementById("profile-name").textContent === name) {
      document.getElementById("profile").hidden = true;
    }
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
    renderProfile(p);
    await refresh();
    show("Профиль «" + p.name + "» создан", false);
  } catch (e) {
    failed(e);
  }
}

// loadProfiles — список профилей (как xm list) с действиями.
async function loadProfiles() {
  const list = document.getElementById("profile-list");
  const ps = (await call("GET", "profiles")).profiles;
  list.replaceChildren();
  for (const p of ps) {
    const li = document.createElement("li");
    const name = document.createElement("span");
    name.textContent = p.name + (p.enabled ? "" : " (выключен)");
    li.append(name, button("Показать", () => openProfile(p.name)), button("Удалить", () => removeProfile(p.name)));
    list.append(li);
  }
  if (ps.length === 0) {
    const li = document.createElement("li");
    li.textContent = "Профилей нет";
    list.append(li);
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
  document.getElementById("report-title").textContent = "Отчёт " + r.id + ": " + (diagHealth[r.health] || r.health);
  fill("report-meta", [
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
    show("", false);
  } catch (e) {
    failed(e);
  }
}

// loadHistory — сохранённые отчёты, новые сверху.
async function loadHistory() {
  const runs = (await call("GET", "diag/runs")).runs;
  const list = document.getElementById("diag-history");
  list.replaceChildren();
  for (const run of runs.slice().reverse()) {
    const li = document.createElement("li");
    const name = document.createElement("span");
    name.textContent = run.id + ": " + (diagHealth[run.health] || run.health) + " (" + counts(run.summary) + ")";
    li.append(name, button("Показать", () => openReport(run.id)));
    list.append(li);
  }
  if (runs.length === 0) {
    list.append(item("Отчётов нет"));
  }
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

async function start() {
  try {
    await login();
  } catch (e) {
    show(e.message + (e.hint ? " — " + e.hint : ""), true);
    return;
  }
  document.getElementById("refresh").hidden = false;
  document.getElementById("refresh").addEventListener("click", load);
  document.getElementById("add").addEventListener("click", addProfile);
  document.getElementById("diag-run").addEventListener("click", runDiag);
  document.getElementById("update-check").addEventListener("click", checkUpdate);
  document.getElementById("update-run").addEventListener("click", runUpdate);
  await load();
}

start();
