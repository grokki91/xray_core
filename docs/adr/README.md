# Записи архитектурных решений (ADR)

Одно решение — один короткий файл: контекст, решение, альтернативы, последствия. Архитектурные
документы описывают, что получилось; ADR — почему. Когда нужен ADR и как его писать — скил `adr`
(`.claude/skills/adr/SKILL.md`), шаблон — [0000-template.md](0000-template.md).

Статусы:

- **Принято** — действует. В PR фазы 0 это решения, принятые в рамках задания; они вступают в
  силу со слиянием PR, и владелец может вернуть любое на обсуждение.
- **Ждёт решения** — рекомендация записана, выбор за владельцем (номер вопроса в
  [open-questions.md](../open-questions.md)).
- **Заменено ADR-NNNN**, **Отклонено** — для истории; файл не удаляется.

Принятый ADR не переписывается: решение меняется новым ADR.

| № | Решение | Статус |
|---|---|---|
| [0001](0001-xray-upstream-binary.md) | Xray-core — внешний upstream-бинарник | Принято |
| [0002](0002-go-single-binary.md) | Go, один статический бинарник | Принято |
| [0003](0003-process-model.md) | Модель процессов без постоянного демона | Принято |
| [0004](0004-state-and-rendered-config.md) | Одно состояние; конфигурация Xray — производная | Принято |
| [0005](0005-transactions-and-rollback.md) | Изменение системы — транзакция с откатом | Принято |
| [0006](0006-interfaces-and-contract.md) | Один прикладной слой, версионируемый контракт, SSH как транспорт | Принято |
| [0007](0007-web-ui-access.md) | Web UI: петля, токен, SSH-туннель | Принято |
| [0008](0008-presets-and-client-compat.md) | Пресеты и совместимость клиентов данными | Принято |
| [0009](0009-update-source-and-verification.md) | Источник и проверка обновлений Xray | Принято |
| [0010](0010-secrets-and-redaction.md) | Секреты только на VPS; редактор на границе | Принято |
| [0011](0011-diagnostics-evidence-model.md) | Диагностика: наблюдения, классы выводов, точки наблюдения | Принято |
| [0012](0012-os-support-tiers.md) | Уровни поддержки ОС | Ждёт решения (Q8) |
| [0013](0013-distribution-and-bootstrap.md) | Распространение `xm` и загрузчик | Принято |
| [0014](0014-ai-ecosystem.md) | Экосистема инструкций для LLM | Принято |
| [0015](0015-command-name.md) | Имя команды `xm`, без миграции предшественника | Принято |
| [0016](0016-ci-and-tooling.md) | CI и инструменты проверки | Принято |
| [0017](0017-pr-description.md) | Описание PR без подписи ассистента | Заменено ADR-0018 |
| [0018](0018-short-pr-and-draft-only.md) | Короткое описание PR; агент — только черновики | Принято |
| [0019](0019-versioned-xray-exec-and-current-link.md) | Запуск Xray по версии и ссылка `current` | Принято |
| [0020](0020-l3-stand.md) | Стенд L3 с настоящим Xray | Принято |
| [0021](0021-owner-integration-check.md) | Проверка владельцем на реальной интеграции | Принято |
| [0022](0022-journald-from-platform.md) | Журнал `xm` — запись в journald через `platform` | Принято |
| [0023](0023-transaction-control-and-rollback-scope.md) | Контроль и границы отката транзакции | Принято |
| [0024](0024-health-verdict-and-shared-checks.md) | Вердикт здоровья и один набор проверок | Принято |
| [0025](0025-stopped-service-and-install-scenario.md) | Остановленная служба в транзакции и сценарий `xm install` фазы 2 | Принято |
| [0026](0026-restart-counter-from-baseline.md) | Контроль перезапусков от базы | Принято |
| [0027](0027-private-destinations-via-final-rules.md) | Запрет частных адресов назначения — `freedom.finalRules` | Принято |
| [0028](0028-qr-library-and-selftest-address.md) | Библиотека QR и адрес самопроверки | Принято |
| [0029](0029-facts-from-checks.md) | Факт строит проверка, предположения — правила анализа | Принято |
| [0030](0030-diag-checks-in-package.md) | Проверки diag — в пакете diag, без подпакета checks | Принято |
| [0031](0031-github-api-token.md) | Токен API GitHub из окружения | Принято |
| [0032](0032-selftest-client-and-l3-target.md) | Самопроверка — служебный клиент, процесс клиента Xray и цель L3 | Принято |
| [0033](0033-selftest-only-in-change-control.md) | Самопроверка — только в контроле изменения, `skip` не провал | Принято |
| [0034](0034-own-final-rules-over-upstream-default.md) | Свой запрет частных адресов при встроенном запрете upstream | Принято |
| [0035](0035-reality-target-candidates.md) | Цель REALITY — список кандидатов с живой проверкой | Принято |
| [0036](0036-install-changes-only-own.md) | Установка меняет только своё; чужие правила фаервола — факт и команда | Принято |
| [0037](0037-license-mit.md) | Лицензия MIT | Принято |
| [0038](0038-client-egress-restrictions.md) | Исходящий трафик клиентов — запрет порта 25 и BitTorrent | Принято |
| [0039](0039-client-dns-via-dns-outbound.md) | Запросы клиентов на :53 — исходящий `dns` с явными правилами | Принято |
| [0040](0040-reality-target-root-redirect.md) | Цель REALITY не перенаправляет корень на другое имя | Принято |
| [0041](0041-ufw-rule-in-install-transaction.md) | Правило UFW ставит транзакция установки, метка — в состоянии | Принято |
| [0042](0042-uninstall-ordered-idempotent.md) | `uninstall` — упорядоченные идемпотентные шаги без отката | Принято |
| [0043](0043-verified-range-and-update-check.md) | Проверенный диапазон версий Xray и итог проверки обновления | Принято |
| [0044](0044-journal-read-via-journalctl-stream.md) | Чтение журнала — `journalctl` через `platform.Stream` | Принято |
| [0045](0045-self-update-via-staged-binary.md) | `xm update --self` — новый бинарник применяет себя сам | Принято |
| [0046](0046-filtering-resistance-default.md) | Устойчивость к фильтрации — цель выбора по умолчанию, без гарантии | Принято |
| [0047](0047-phase-issue-write.md) | Запись через `gh api` — только в issue фаз из таблицы плана | Принято |
| [0048](0048-phase-issue-create.md) | Создание issue фазы через `gh api` — по строке плана без ссылки | Принято |
| [0049](0049-web-ui-process-and-api-contract.md) | Процесс `xm ui`, контракт API и длительные операции | Принято |
| [0050](0050-ui-update-lock.md) | Блокировка у обновления Xray из панели: итог операции и 409 у проверки | Принято |
| [0051](0051-xray-security-floor.md) | Граница безопасности Xray: отказ у `--to` и `--rollback` ниже неё | Принято |
| [0052](0052-kernel-and-os-updates-in-diag.md) | Ядро и автообновления ОС — наблюдения `xm diag` | Принято |
| [0053](0053-own-server-addresses-and-cgnat-blocked.md) | Собственные адреса сервера и CGNAT в запрете назначений | Принято |
| [0054](0054-short-id-per-profile.md) | `shortId` на профиль | Принято |
| [0055](0055-signed-releases-and-pinned-xray.md) | Подпись выпусков `xm` и закреплённые суммы Xray | Принято |
| [0056](0056-field-measurement-from-client-network.md) | Полевой замер из сети клиента — строки `curl` от `xm field` | Принято |
| [0057](0057-stop-signals-cancel-command.md) | `SIGTERM` и `SIGHUP` отменяют команду, как Ctrl-C | Принято |
