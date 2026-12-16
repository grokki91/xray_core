# Данные на VPS

Что `xm` хранит, где, с какими правами и сколько. В репозитории этих данных нет: только шаблоны и
примеры с фиктивными значениями ([secrets.md](../security/secrets.md) §4).

## 1. Раскладка и манифест прав

Одна таблица — источник для `security.EnsureBaseline` (создать недостающее, при расхождении — отказ) и `security.Audit` (сверить).

| Путь | Владелец | Права | Секреты | Назначение |
|---|---|---|---|---|
| `/usr/local/bin/xm` | root:root | 0755 | нет | менеджер |
| `/usr/local/bin/xm.previous` | root:root | 0755 | нет | прежний `xm` после `xm update --self`; его версия — `xm.previous` в состоянии ([ADR-0045](../adr/0045-self-update-via-staged-binary.md)) |
| `/usr/local/lib/xm/xm.next` | root:root | 0755 | нет | новый `xm` на время `xm update --self`: выложен после сверки SHA-256, убирается в конце команды ([ADR-0045](../adr/0045-self-update-via-staged-binary.md)) |
| `/usr/local/lib/xm/`, `core/`, `core/<версия>/` | root:root | 0755 | нет | каталоги версий Xray; создаёт `core.Stage` |
| `/usr/local/lib/xm/core/<версия>/xray` | root:root | 0755 | нет | бинарники Xray (две версии) |
| `/usr/local/lib/xm/core/current` | root:root | ссылка | нет | активная версия: цель — имя каталога версии ([ADR-0019](../adr/0019-versioned-xray-exec-and-current-link.md)) |
| `/etc/xm/` | root:root | 0700 | да | каталог состояния |
| `/etc/xm/state.json` | root:root | 0600 | да | источник правды |
| `/usr/local/etc/xray/` | root:xray | 0750 | да | каталог конфигурации Xray |
| `/usr/local/etc/xray/config.json` | root:xray | 0640 | да | производный артефакт |
| `/etc/systemd/system/xray.service` | root:root | 0644 | нет | юнит с меткой `xm` |
| `/var/lib/xm/` | root:root | 0700 | да | данные менеджера |
| `/var/lib/xm/backups/` | root:root | 0700, файлы 0600 | да | снимки |
| `/var/lib/xm/tx/` | root:root | 0700 | да | журнал незавершённой транзакции `pending.json` (0600; в нём и порт правила UFW, которое транзакция добавляет) и файл-кандидат `config.candidate.json` (0600) для `xray run -test` ([ADR-0023](../adr/0023-transaction-control-and-rollback-scope.md)) |
| `/var/lib/xm/diag/` | root:root | 0700, файлы 0600 | нет (отредактировано) | история диагностики |
| `/var/lib/xm/monitor/` | root:root | 0700, файлы 0600 | нет | хронология замеров |
| `/var/lib/xm/cache/` | root:root | 0700, файлы 0600 | нет | загруженные архивы релизов: `<тег>-<файл>`, например `v26.11.9-Xray-linux-64.zip`, и итог последней проверки обновления `update-check.json` ([ADR-0043](../adr/0043-verified-range-and-update-check.md)); создаёт `update` до базовой защиты |
| `/run/xm/` | root:root | 0700 | да | блокировка, блокировка единственного `xm ui` `ui.lock` (сессия — только в памяти, [ADR-0049](../adr/0049-web-ui-process-and-api-contract.md)), сокет клиента самопроверки `selftest.sock` (0600) и его `selftest.sock.lock` на время проверки ([ADR-0032](../adr/0032-selftest-client-and-l3-target.md)) |

Журналы — journald (`xray.service` и идентификатор `xm`), собственных файлов журналов нет.

## 2. Состояние `state.json`

Единственный файл, который описывает установку. Пишется атомарно и только внутри транзакции.
Пример с фиктивными данными:

```json
{
  "schema_version": 5,
  "server": {
    "addresses": {"ipv4": "203.0.113.10", "ipv6": "2001:db8::10", "domain": ""},
    "port": 443
  },
  "inbounds": [
    {
      "preset": "reality-xhttp",
      "reality": {
        "target": "example.com:443",
        "server_names": ["example.com"],
        "private_key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
        "public_key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
      },
      "params": {"path": "/example"}
    }
  ],
  "profiles": [
    {"name": "phone", "id": "00000000-0000-4000-8000-000000000001", "short_id": "0123456789abcdef", "created": "2026-01-01T00:00:00Z", "enabled": true}
  ],
  "selftest": {"id": "00000000-0000-4000-8000-0000000000aa", "short_id": "fedcba9876543210"},
  "dns": {"doh": ["https://1.1.1.1/dns-query"], "strategy": "UseIP"},
  "firewall": {"ufw_rule": false},
  "core": {"version": "26.11.9", "previous": "26.10.31", "hold": false},
  "xm": {"version": "0.1.0", "previous": "0.0.3"},
  "applied": {"config_sha256": "<sha256 последнего применённого config.json>", "at": "2026-01-01T00:00:00Z"}
}
```

- `schema_version` меняется только вместе с миграцией в `store`; миграция выполняется внутри
  транзакции и покрыта тестом «старый файл → новый файл».
- `selftest.id` — служебный клиент самопроверки ([ADR-0032](../adr/0032-selftest-client-and-l3-target.md)): не
  профиль, не экспортируется и не показывается (`list`, `status`, `rm` работают только с
  `profiles`); `config` отрисовывает его в клиентах входящего последним. Пустой id — клиента нет:
  миграция 1 → 2 оставляет его пустым, а любая транзакция `app` с пустым id создаёт UUID через
  `security.NewClientID` (установка — тоже). Секрет класса S1: в снимках, в редакторе — UUID.
- `profiles[].short_id`, `selftest.short_id` — свой shortId REALITY профиля и самопроверки
  ([ADR-0054](../adr/0054-short-id-per-profile.md)); `shortIds` сервера `config` выводит из
  включённых профилей и самопроверки, своего поля во входящем нет. Миграция 4 → 5 даёт профилям
  прежний общий shortId, самопроверке — пустой: его заполняет транзакция `app`, как `selftest.id`.
  Секрет класса S1.
- `xm.version` — версия `xm`, применившая последнюю транзакцию: её правила отрисовали
  конфигурацию; `xm.previous` — версия до последнего `xm update --self`
  ([ADR-0045](../adr/0045-self-update-via-staged-binary.md)). Миграция 3 → 4 ставит пустые строки.
- `firewall.ufw_rule` — правило UFW для порта сервера поставил `xm` ([ADR-0041](../adr/0041-ufw-rule-in-install-transaction.md)):
  снимает правило только `xm` и только по этой метке. Миграция 2 → 3 ставит `false`.
- `inbounds` — список, в MVP ровно один элемент: второй пресет добавляется без миграции.
- Профиль — пользователь сервера: присутствует во всех входящих; экспорт даёт по артефакту на
  каждую пару «входящий × адрес».
- Формат — JSON: разбирается стандартной библиотекой, руками не правится.

## 3. Конфигурация Xray

`/usr/local/etc/xray/config.json` получается из состояния функцией `config.Render` и содержит
секреты (приватный ключ REALITY, идентификаторы клиентов), поэтому читается только root и
пользователем службы. Сравнение SHA-256 файла с `applied.config_sha256` выявляет ручную правку
(дрейф).

## 4. Снимки

`/var/lib/xm/backups/<UTC-время>-<причина>.tar.gz` (время `ГГГГММДДTччммссZ`, причина `[a-z0-9-]`): `state.json`, `config.json`, `manifest.json`
(версии `xm` и Xray, версия схемы, SHA-256 каждого файла).

| Вид | Когда создаётся | Хранится |
|---|---|---|
| автоматический | перед каждой транзакцией | 10 последних |
| ручной | `xm backup` | 20 последних |

Вид снимка — по причине в имени: `manual` — ручной, остальные — автоматические. Восстановление
(`xm restore`, после ввода слова `restore`): проверить манифест → снимок текущего состояния →
обычная транзакция с состоянием из архива. Снимок не шифруется на диске (он не секретнее соседнего `state.json`); выгрузка за
пределы VPS — отдельное решение после MVP.

## 5. История диагностики и мониторинга

| Данные | Формат | Предел |
|---|---|---|
| отчёты `xm diag` | JSON на отчёт, уже отредактированный | 50 отчётов |
| замеры `monitor` | JSONL, файл на сутки | 14 суток |

Значения пределов — исходные, уточняются замером при реализации мониторинга. Превышение предела удаляет самое
старое; общий объём `/var/lib/xm` входит в бюджет [overview.md](overview.md) §8.

## 6. Удаление

Порядок шагов и поведение при сбое — [ADR-0042](../adr/0042-uninstall-ordered-idempotent.md).

- `xm uninstall` делает снимок, останавливает службу, снимает юнит, бинарники Xray
  (`/usr/local/lib/xm`) и `xm`; `/etc/xm`, `/usr/local/etc/xray` и `/var/lib/xm` остаются.
  Повторная установка поверх сохранённого состояния пока не поддерживается: `xm install` видит
  состояние без Xray и отказывает с кодом 3 `preflight.uninstalled_state`, называя
  `xm uninstall --purge`; состояние не трогает.
- Правило UFW, поставленное `xm` (`firewall.ufw_rule`), `xm uninstall` снимает по метке
  ([ADR-0041](../adr/0041-ufw-rule-in-install-transaction.md)); чужое правило не трогает.
- `xm uninstall --purge` после подтверждения вводом слова `purge` удаляет всё из таблицы §1 и
  пользователя `xray`; `/etc/xm` — последним, поэтому повтор после сбоя видит установку и
  доводит удаление.
- Файлы и каталоги вне таблицы §1 `xm` не удаляет никогда.
