---
name: release
description: Как выпустить xm — тег vX.Y.Z, конвейер .github/workflows/release.yml (сборка linux/amd64, SHA256SUMS, релиз, подтверждение происхождения), загрузчик install.sh и проверка выпуска командой gh attestation verify. Применять при задачах «выпусти», «релиз», «тег», при правке release.yml или install.sh, при разборе провала задания выпуска.
---

# Выпуск xm

Решения — [ADR-0013](../../../docs/adr/0013-distribution-and-bootstrap.md),
[ADR-0016](../../../docs/adr/0016-ci-and-tooling.md),
[ADR-0055](../../../docs/adr/0055-signed-releases-and-pinned-xray.md); правила конвейера — `docs/security/policy.md` §6.

## 1. Что публикуется

- `xm-linux-amd64` — `go build -trimpath`, `CGO_ENABLED=0`, версия из тега через
  `-ldflags "-X main.version=<тег>"`.
- `install.sh` — загрузчик из корня репозитория той же ревизии.
- `SHA256SUMS` — суммы обоих файлов; `SHA256SUMS.sig` — подпись Ed25519 владельца над ним
  (64 байта). Без подписи ни `install.sh`, ни `xm update --self` релиз не ставят.
- Подтверждение происхождения обоих файлов (artifact attestation) — задание `provenance`.
- Все теги, включая `v0.0.*`, публикуются обычными выпусками (решение владельца 2026-11-23):
  `releases/latest` не видит предварительные, и загрузчик без `XM_VERSION` их бы не нашёл.

## 2. Порядок

1. Выпуск делает владелец: агент тег не создаёт и не отправляет.
2. `main` зелёный: `bash scripts/check.sh` и задания `check.yml` (включая `l4`).
3. Тег на коммите `main`: `git tag -a vX.Y.Z -m vX.Y.Z <коммит> && git push origin vX.Y.Z`.
   Выпуск с приёмкой L5 ([testing.md](../../../docs/testing.md) §7) — сначала кандидат
   (обычный выпуск со следующим свободным патч-номером после последнего выпуска: после `v0.1.0` —
   `v0.1.1`; `xm update --self` видит его новее стоящего и ставит), после приёмки — тег целевого
   номера на тот же коммит. Номер ниже последнего выпуска самообновление не поставит (решение
   владельца 2026-12-04).
4. Задание `build` проверяет вид тега, запускает `scripts/check.sh`, собирает и создаёт
   черновик релиза; `provenance` скачивает файлы черновика, сверяет `SHA256SUMS` и подписывает
   происхождение.
5. Владелец на своей машине, где лежит закрытый ключ выпусков (агенту ключ не передаётся):
   ```bash
   gh release download vX.Y.Z --repo grokki91/xray_core --pattern SHA256SUMS --dir rel
   openssl pkeyutl -sign -inkey xm-release.key -rawin -in rel/SHA256SUMS -out rel/SHA256SUMS.sig
   gh release upload vX.Y.Z rel/SHA256SUMS.sig --repo grokki91/xray_core
   gh release edit vX.Y.Z --draft=false --repo grokki91/xray_core
   ```
6. Провал — тег и релиз удаляет владелец; повтор — новым номером, не переносом тега.

## 3. Проверка выпуска

```bash
gh release download vX.Y.Z --repo grokki91/xray_core --dir /tmp/xm-rel
cd /tmp/xm-rel && sha256sum -c SHA256SUMS
openssl pkeyutl -verify -pubin -inkey xm-release.pub -rawin -in SHA256SUMS -sigfile SHA256SUMS.sig
gh attestation verify xm-linux-amd64 --repo grokki91/xray_core
gh attestation verify install.sh --repo grokki91/xray_core
```

`install.sh` на сервере проверяет подпись и SHA-256 (у него нет `gh`); подтверждение
происхождения проверяет тот, у кого `gh` есть.

## 4. Загрузчик

- Только: root, `x86_64`, наличие `curl`, `sha256sum`, `openssl` и закреплённого ключа →
  скачать бинарник, `SHA256SUMS` и `SHA256SUMS.sig` → проверить подпись → сверить SHA-256 → `/usr/local/bin/xm` → `xm install "$@"`. Логика установки — в `xm install`.
- Тело — в функции, вызов последней строкой; `set -euo pipefail`.
- Фиксированная версия — переменная `XM_VERSION=vX.Y.Z`; без неё — последний релиз.
- Ключ — PEM «PUBLIC KEY»: строка `local release_key=$'…'` в `install.sh` и `update.ReleaseKey` в
  Go — одно значение (`TestReleaseKeyMatchesInstaller`). Голое тело base64 в переменной с `key`
  в имени gitleaks принимает за секрет.
- Тест — `tests/test-install.sh`: подменяет `curl`, `id`, `uname`, `install` через `PATH`, ключ —
  созданный в тесте в копии скрипта; второго
  пути загрузки в `install.sh` нет. Новая проверка загрузчика — новый сценарий там же.
- Действие CI или его версия меняются — хэш коммита по тегу на GitHub (`git ls-remote --tags`),
  строка в `docs/dev/dependencies.md` §3 в той же правке.
