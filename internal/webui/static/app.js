// Панель xm: вход по разовому токену из фрагмента ссылки и экран состояния.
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

async function load() {
  try {
    render(await call("GET", "status"));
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
  await load();
}

start();
