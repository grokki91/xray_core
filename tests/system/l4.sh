#!/usr/bin/env bash
# Системный тест L4 (docs/testing.md §2): настоящие install.sh и xm на чистой машине с systemd —
# установка, повторная установка, профили, служба, права, обновление и откат Xray, снимки,
# измерения узла (diag host), панель xm ui, удаление.
# Запуск: sudo bash tests/system/l4.sh /путь/к/xm — только на одноразовой машине (исполнитель CI,
# виртуальная машина): скрипт ставит службу xray и не убирает её. Печатает «ok <шаг>» и в конце
# «l4: PASS|FAIL»; вывод xm и значения из состояния на экран не попадают (docs/security/secrets.md).
# Сценарии следующих фаз добавляются сюда же отдельными функциями.
set -u
src=${1:-} # собранный xm; ставит его install.sh, дальше команды — от установленного xm
[[ -x $src ]] || { echo "usage: sudo bash $0 /path/to/xm" >&2; exit 2; }
root=$(cd "$(dirname "$0")/../.." && pwd)
xm=/usr/local/bin/xm
((EUID == 0)) || { echo "нужен root" >&2; exit 2; }

fails=0
out=$(mktemp -d) # вывод xm: до проверки на секреты на экран не идёт
trap 'rm -rf "$out"' EXIT
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }
check() { # check ШАГ КОМАНДА… — успех команды
	local name=$1
	shift
	if "$@" >/dev/null 2>&1; then ok "$name"; else bad "$name"; fi
}
eq() { # eq ШАГ ПОЛУЧЕНО ОЖИДАЕТСЯ
	if [[ $2 == "$3" ]]; then ok "$1"; else bad "$1: получено «$2», ожидалось «$3»"; fi
}
perm() { # perm ПУТЬ ВЛАДЕЛЕЦ:ГРУППА ПРАВА — строка манифеста data-model.md §1
	local got
	got=$(stat -c '%U:%G %a' "$1" 2>/dev/null)
	if [[ $got == "$2 $3" ]]; then ok "права $1"; else bad "права $1: $got, ожидалось $2 $3"; fi
}

# Адрес сервера: у исполнителя CI публичного адреса нет, а install принимает только публичный.
# Документационный адрес (TEST-NET-3) вешается на петлевой интерфейс: он «публичный» для xm и
# достижим с самой машины — самопроверка в контроле установки (ADR-0033) подключает клиента
# к адресу из состояния. Адрес снимается при выходе.
addr=203.0.113.10
ip addr add "$addr/32" dev lo 2>/dev/null || { echo "l4: FAIL (не удалось назначить $addr на lo)"; exit 1; }
trap 'ip addr del "$addr/32" dev lo 2>/dev/null; rm -rf "$out" "${rel:-}"' EXIT
port=443

# 0. Среда: факты о машине для разбора провалов (секретов здесь нет)
# На свежем раннере systemd — PID 1, но загрузка ещё идёт (starting): xm в этом состоянии
# отказывает по предусловию, поэтому тест сначала дожидается конца загрузки (не дольше 2 минут).
timeout 120 systemctl is-system-running --wait >/dev/null 2>&1
echo "env  is-system-running: $(systemctl is-system-running 2>&1 | head -1)"
echo "env  PID 1: $(ps -p 1 -o comm= 2>&1)"
echo "env  ОС: $(sed -n 's/^PRETTY_NAME=//p' /usr/lib/os-release), память: $(awk '/^MemTotal:/ {print int($2/1024)}' /proc/meminfo) МиБ"

# 1. Установка настоящим install.sh. Выпуска с этой сборкой нет, поэтому сеть загрузчика
# подменена: curl из каталога-заглушки в начале PATH отдаёт файлы релиза из локального каталога,
# остальной install.sh — без изменений (скачать, проверить подпись, сверить SHA-256, положить,
# запустить xm install). Ключ выпусков — созданный здесь, подставлен в копию install.sh вместо
# закреплённого; SHA256SUMS обоих каталогов подписан им.
# xm качает Xray сам (Go, не curl), подмена его не касается.
rel=$(mktemp -d)
mkdir "$rel/bin" "$rel/good" "$rel/bad"
cat >"$rel/bin/curl" <<'SHIM'
#!/usr/bin/env bash
# Заглушка curl для L4: -o ФАЙЛ URL релиза v0.0.0 → копия из $L4_RELEASE; остальное — отказ.
o= url=
while (($#)); do case $1 in -o) o=$2; shift 2 ;; -w) shift 2 ;; https://*) url=$1; shift ;; *) shift ;; esac; done
f=${url#https://github.com/grokki91/xray_core/releases/download/v0.0.0/}
[[ $f != "$url" && $f =~ ^[A-Za-z0-9._-]+$ && -f $L4_RELEASE/$f && -n $o ]] || exit 22
cp "$L4_RELEASE/$f" "$o"
SHIM
chmod 755 "$rel/bin/curl"
cp "$src" "$rel/good/xm-linux-amd64"
(cd "$rel/good" && sha256sum xm-linux-amd64 >SHA256SUMS)
# Испорченный бинарник: сумма — от настоящего, в файле лишний байт.
cp "$rel/good/xm-linux-amd64" "$rel/good/SHA256SUMS" "$rel/bad/" && printf x >>"$rel/bad/xm-linux-amd64"
openssl genpkey -algorithm ed25519 -out "$rel/key" 2>/dev/null
for d in good bad; do
	openssl pkeyutl -sign -inkey "$rel/key" -rawin -in "$rel/$d/SHA256SUMS" -out "$rel/$d/SHA256SUMS.sig"
done
pem=$(openssl pkey -in "$rel/key" -pubout)
keyline="  local release_key=\$'${pem//$'\n'/\\n}\\n'"
KEYLINE=$keyline awk '/^  local release_key=/ { print ENVIRON["KEYLINE"]; next } { print }' "$root/install.sh" >"$rel/install.sh"
check "install.sh: тестовый ключ выпусков подставлен" grep -qxF "$keyline" "$rel/install.sh"
loader() { # loader КАТАЛОГ_РЕЛИЗА ВЫВОД — install.sh с аргументами установки
	PATH="$rel/bin:$PATH" L4_RELEASE=$1 XM_VERSION=v0.0.0 bash "$rel/install.sh" --address "$addr" --port "$port" >"$2" 2>&1
}
loader "$rel/bad" "$out/loader-bad"
rc=$?
if [[ $rc != 0 ]]; then ok "install.sh: испорченный бинарник отвергнут (код $rc)"; else bad "install.sh: испорченный бинарник принят"; fi
check "install.sh: отказ по сумме назван" grep -q 'SHA-256' "$out/loader-bad"
check "install.sh: после отказа нет ни xm, ни юнита" bash -c '[[ ! -e /usr/local/bin/xm && ! -e /etc/systemd/system/xray.service ]]'

loader "$rel/good" "$out/install"
rc=$?
if [[ $rc == 0 ]]; then
	ok "install: код 0"
else
	bad "install: код $rc"
	# Состояния нет — ключей нет: вывод отказа (он и так проходит редактор xm) печатается целиком.
	[[ -e /etc/xm/state.json ]] || sed 's/^/     | /' "$out/install"
fi

# 2. Служба и процесс
check "служба активна" systemctl is-active --quiet xray.service
check "автозапуск включён" systemctl is-enabled --quiet xray.service
pid=$(systemctl show -p MainPID --value xray.service)
user=$(ps -o user= -p "${pid:-0}" 2>/dev/null | tr -d ' ')
eq "процесс от пользователя xray" "$user" xray
# CAP_NET_BIND_SERVICE — бит 10 → 0x400; NoNewPrivs — из NoNewPrivileges юнита
cap=$(awk '/^CapEff:/ {print $2}' "/proc/${pid:-0}/status" 2>/dev/null)
eq "возможности процесса: только CAP_NET_BIND_SERVICE" "$((16#${cap:-0}))" 1024
nnp=$(awk '/^NoNewPrivs:/ {print $2}' "/proc/${pid:-0}/status" 2>/dev/null)
eq "NoNewPrivs" "${nnp:-нет}" 1
check "порт $port слушается" bash -c "ss -ltnH 'sport = :$port' | grep -q ."
# Память Xray на конфигурации пресета без клиентов и трафика — факт для compatibility.md
echo "env  память xray: VmRSS $(awk '/^VmRSS:/ {print $2, $3}' "/proc/${pid:-0}/status" 2>/dev/null), VmHWM $(awk '/^VmHWM:/ {print $2, $3}' "/proc/${pid:-0}/status" 2>/dev/null)"

# 3. Манифест прав (data-model.md §1)
perm /usr/local/lib/xm root:root 755
perm /usr/local/lib/xm/core root:root 755
ver=$(readlink /usr/local/lib/xm/core/current 2>/dev/null)
if [[ $ver =~ ^[0-9A-Za-z._-]+$ ]]; then ok "current указывает на каталог версии"; else bad "current: «$ver»"; fi
perm "/usr/local/lib/xm/core/$ver" root:root 755
perm "/usr/local/lib/xm/core/$ver/xray" root:root 755
perm /etc/xm root:root 700
perm /etc/xm/state.json root:root 600
perm /usr/local/etc/xray root:xray 750
perm /usr/local/etc/xray/config.json root:xray 640
perm /etc/systemd/system/xray.service root:root 644
perm /var/lib/xm root:root 700
perm /var/lib/xm/backups root:root 700
perm /var/lib/xm/tx root:root 700
perm /var/lib/xm/cache root:root 700

# 4. status
"$xm" status --json >"$out/status" 2>&1
# shellcheck disable=SC2016 # $p — переменная jq, не оболочки
check "status: версия Xray и порт" jq -e --argjson p "$port" \
	'.data.installed and .data.service.active == "active" and .data.versions.xray != "" and .data.port == $p and (.data.drift | not)' "$out/status"

# 5. Повторная установка тем же install.sh ничего не меняет: код 0, состояние, конфигурация и
# юнит побайтно те же, ключи не перевыпущены (они в состоянии)
sums() { sha256sum /etc/xm/state.json /usr/local/etc/xray/config.json /etc/systemd/system/xray.service | cut -d' ' -f1 | tr '\n' ' '; }
before=$(sums)
loader "$rel/good" "$out/again"
rc=$?
eq "повторная установка: код" "$rc" 0
eq "повторная установка: состояние, конфигурация и юнит не изменились" "$(sums)" "$before"

# 6. stop → start: служба и порт
"$xm" stop >"$out/stop" 2>&1
check "stop: служба неактивна" bash -c '! systemctl is-active --quiet xray.service'
check "stop: порт свободен" bash -c "! ss -ltnH 'sport = :$port' | grep -q ."
"$xm" start >"$out/start" 2>&1
check "start: служба активна" systemctl is-active --quiet xray.service

# 7. Контроль после падения (A5, ADR-0026): xm restart проходит контроль у службы, которую
# systemd уже перезапускал сам, — и когда она снова работает, и в окне ожидания авто-перезапуска
# (RestartSec=5s), где ручной перезапуск NRestarts не обнуляет. Значения счётчика — факты среды.
nrestarts() { systemctl show -p NRestarts --value xray.service; }
# shellcheck disable=SC2317 # crash и waiting вызываются через check
crash() { # crash — убить процесс и дождаться авто-перезапуска systemd (не дольше 20 с)
	local n
	n=$(nrestarts)
	systemctl kill -s SIGKILL xray.service
	for _ in $(seq 40); do
		[[ $(nrestarts) -gt $n ]] && systemctl is-active --quiet xray.service && return 0
		sleep 0.5
	done
	return 1
}
check "падение: systemd перезапустил службу сам" crash
"$xm" restart >"$out/restart" 2>&1
eq "restart после падения: код" "$?" 0
echo "env  NRestarts после ручного restart работающей службы: $(nrestarts)"
waiting() { # waiting — убить процесс и дождаться, пока systemd ждёт авто-перезапуска
	systemctl kill -s SIGKILL xray.service
	for _ in $(seq 20); do
		[[ $(systemctl show -p SubState --value xray.service) == auto-restart ]] && return 0
		sleep 0.2
	done
	return 1
}
check "падение в окне: systemd перезапустил службу сам" crash
check "падение в окне: systemd ждёт авто-перезапуска" waiting
before=$(nrestarts)
"$xm" restart >"$out/restart-window" 2>&1
eq "restart в окне авто-перезапуска: код" "$?" 0
check "restart в окне: служба активна" systemctl is-active --quiet xray.service
# Счётчик не вырос и не обнулился — restart попал в окно, а не после авто-перезапуска systemd
# (тот дал бы before+1, а ручной restart после него — 0); значение — факт compatibility.md §1.
((before > 0)) || bad "restart в окне: счётчик до restart $before, ожидался больше 0"
eq "restart в окне: NRestarts сохранён" "$(nrestarts)" "$before"

# 8. Первый профиль: установка завершается его ссылкой (секрет печатают только install, add и
# show), а xm list ссылки не содержит. Идентификатор клиента — секрет: он идёт через файл с
# правами 600, а не аргументами процесса (их видно в ps и /proc).
touch "$out/.link" && chmod 600 "$out/.link"
jq -j '"vless://" + .profiles[0].id + "@"' /etc/xm/state.json >"$out/.link" 2>/dev/null
if [[ $(wc -c <"$out/.link") -lt 20 ]]; then bad "первый профиль: в состоянии его нет"; fi
check "install: ссылка первого профиля в выводе" grep -qF -f "$out/.link" "$out/install"
"$xm" list >"$out/list" 2>&1
eq "list: код" "$?" 0
check "list: профиль profile-1" grep -q '^profile-1 ' "$out/list"
"$xm" show profile-1 >"$out/show" 2>&1
eq "show: код" "$?" 0
check "show: ссылка профиля" grep -qF -f "$out/.link" "$out/show"
# Второй профиль: xm add — новая ссылка, xm list видит оба
"$xm" add >"$out/add" 2>&1
eq "add: код" "$?" 0
jq -j '"vless://" + .profiles[1].id + "@"' /etc/xm/state.json >"$out/.link2" 2>/dev/null
chmod 600 "$out/.link2"
if [[ $(wc -c <"$out/.link2") -lt 20 ]]; then bad "add: второго профиля в состоянии нет"; else check "add: ссылка второго профиля в выводе" grep -qF -f "$out/.link2" "$out/add"; fi
"$xm" list >"$out/list2" 2>&1
check "list: оба профиля" bash -c "grep -q '^profile-1 ' '$out/list2' && grep -q '^profile-2 ' '$out/list2'"
# Приватный ключ REALITY не печатает ни одна команда, в том числе install и show.
jq -r '.inbounds[].reality.private_key' /etc/xm/state.json >"$out/.private" 2>/dev/null
chmod 600 "$out/.private"
if [[ -s $out/.private ]]; then
	if grep -qF -f "$out/.private" "$out/install" "$out/again" "$out/show" "$out/add"; then bad "приватный ключ в выводе install, повторного install, show или add"; else ok "install, повторный install, show и add без приватного ключа"; fi
else
	bad "приватный ключ не найден в состоянии"
fi

# 9. Секреты не попали в вывод команд, чьё назначение — не показывать их: значения из состояния —
# канарейка (install, повторный install, add и show показывают ссылку намеренно, поэтому не проверяются). Значения
# идут через файл, а не аргументы процесса; пустой список — провал, а не «чисто».
jq -r '(.inbounds[].reality | .private_key, .public_key, .short_ids[]), (.profiles[]?.id)' /etc/xm/state.json >"$out/.secrets" 2>/dev/null
chmod 600 "$out/.secrets"
n=$(grep -c . "$out/.secrets")
if ((n < 3)); then
	bad "канарейка: в состоянии найдено $n значений, нужно не меньше 3"
else
	grep -qF -f "$out/.secrets" "$out/list" "$out/list2" "$out/status" "$out/stop" "$out/start" "$out/restart" "$out/restart-window"
	case $? in
	0) bad "секрет состояния в выводе команд" ;;
	1) ok "вывод команд без секретов состояния" ;;
	*) bad "канарейка: grep не прочитал вывод команд" ;;
	esac
fi

# 10. Токен API GitHub (ADR-0031): только в памяти xm — его нет в выводе команд, в файлах xm и
# Xray и в их записях журнала (весь журнал машины — не предмет проверки: там пишет и CI).
# Значение — через файл, не аргументом; при провале печатаются только имена файлов. Без токена
# проверять нечего.
if [[ -n ${XM_GITHUB_TOKEN:-} ]]; then
	(umask 077 && printf '%s\n' "$XM_GITHUB_TOKEN" >"$out/.token")
	journalctl --no-pager -o cat -t xm -u xray >"$out/.journal" 2>/dev/null
	hits=$(grep -rlF -f "$out/.token" "$out"/[!.]* "$out/.journal" /etc/xm /var/lib/xm /usr/local/etc/xray)
	case $? in
	0) bad "токен API найден: $(tr '\n' ' ' <<<"$hits")" ;;
	1) ok "токен API только в памяти" ;;
	*) bad "токен API: grep не прочитал файлы" ;;
	esac
else
	echo "env  XM_GITHUB_TOKEN не задан: проверка токена не выполнялась"
fi

# 11. Обновление и откат между двумя версиями Xray (updates.md §4–§6): установка стоит на
# верхней границе проверенного диапазона, update --to ставит нижнюю (настоящая загрузка с
# github.com и проверки xm), update --rollback возвращает верхнюю; оба раза служба проходит контроль.
# Состояние сравнивается без applied.at: время применения пишет каждая транзакция, restore тоже.
state_core() { jq -S 'del(.applied.at)' /etc/xm/state.json 2>/dev/null; }
sums_core() { { state_core | sha256sum; sha256sum </usr/local/etc/xray/config.json; } | cut -d' ' -f1 | tr '\n' ' '; }
"$xm" update --check --json >"$out/update-check" 2>&1
hi=$(jq -r '.data.current' "$out/update-check" 2>/dev/null)
lo=$(jq -r '.data.range.min' "$out/update-check" 2>/dev/null)
if [[ $hi =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $lo =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $hi != "$lo" ]]; then
	ok "update --check: активная $hi, нижняя граница $lo"
else
	bad "update --check: активная «$hi», нижняя граница «$lo»"
	sed 's/^/     | /' "$out/update-check" # ответ xm уже прошёл редактор: без него причину не найти
fi
"$xm" update --to "$lo" --json >"$out/update-to" 2>&1
eq "update --to: код" "$?" 0
eq "update --to: current" "$(readlink /usr/local/lib/xm/core/current)" "$lo"
check "update --to: служба активна, порт слушается" bash -c "systemctl is-active --quiet xray.service && ss -ltnH 'sport = :$port' | grep -q ."
eq "update --to: в состоянии версия и предыдущая" "$(jq -r '.core.version + " " + .core.previous' /etc/xm/state.json)" "$lo $hi"
"$xm" update --rollback --json >"$out/update-rollback" 2>&1
eq "update --rollback: код" "$?" 0
check "update --rollback: итог updated" jq -e '.data.updated' "$out/update-rollback"
eq "update --rollback: current" "$(readlink /usr/local/lib/xm/core/current)" "$hi"
check "update --rollback: служба активна, порт слушается" bash -c "systemctl is-active --quiet xray.service && ss -ltnH 'sport = :$port' | grep -q ."
eq "update --rollback: в состоянии версия и предыдущая" "$(jq -r '.core.version + " " + .core.previous' /etc/xm/state.json)" "$hi $lo"
check "update --rollback: обе версии на диске" test -x "/usr/local/lib/xm/core/$lo/xray" -a -x "/usr/local/lib/xm/core/$hi/xray"

# 12. Снимки (data-model.md §4): xm backup → порча состояния → xm restore возвращает его,
# служба проходит контроль.
before=$(sums_core)
(umask 077 && state_core >"$out/.state-before")
"$xm" backup --json >"$out/backup" 2>&1
eq "backup: код" "$?" 0
id=$(jq -r '.data.backups[0].id' "$out/backup" 2>/dev/null)
if [[ $id =~ ^[0-9A-Za-z._-]+$ ]]; then ok "backup: id снимка"; else bad "backup: id «$id»"; fi
printf '{испорчено' >/etc/xm/state.json
echo restore | "$xm" restore "$id" >"$out/restore" 2>&1
eq "restore: код" "$?" 0
eq "restore: состояние (кроме applied.at) и конфигурация вернулись" "$(sums_core)" "$before"
if [[ $(sums_core) != "$before" ]]; then # только имена расходящихся ключей: значения — секреты
	echo "env  restore: расходятся ключи $(state_core | jq -r --slurpfile b "$out/.state-before" '[paths(scalars) as $p | select(getpath($p) != ($b[0] | getpath($p))) | $p | map(tostring) | join(".")] | join(", ")' 2>&1)"
fi
check "restore: служба активна, порт слушается" bash -c "systemctl is-active --quiet xray.service && ss -ltnH 'sport = :$port' | grep -q ."
"$xm" status --json >"$out/status-restored" 2>&1
check "restore: status — вердикт ok" jq -e '.data.health.verdict == "ok"' "$out/status-restored"

# 12a. Категория host (шаг 5.5 фазы 5): измерения узла на настоящем systemd — место (statfs),
# память, часы (timedatectl) и завершения xray по нехватке памяти: запись systemd с
# UNIT_RESULT=oom-kill (compatibility.md §1). OOM вызывается ограничением памяти службы только на
# время выполнения (--runtime, /run), затем ограничение снимается.
diag_host() { "$xm" diag --only host --json >"$out/$1" 2>&1; }
obs() { jq -c --arg c "$2" '[.data.observations[] | select(.check == $c)]' "$out/$1" 2>/dev/null; }
measured() { jq -e 'length > 0 and all(.status == "ok" or .status == "fail")' <<<"$1" >/dev/null 2>&1; }
oomcount() { journalctl --no-pager --quiet --boot --output=cat _PID=1 UNIT=xray.service UNIT_RESULT=oom-kill | grep -c .; }
diag_host diag-host
code=$?
if ((code == 0 || code == 4)); then ok "diag --only host: код $code"; else bad "diag --only host: код $code"; fi
eq "host.disk: два раздела" "$(obs diag-host host.disk | jq length 2>/dev/null)" 2
for c in host.disk host.memory host.clock host.kernel host.os.autoupdates; do
	if measured "$(obs diag-host "$c")"; then ok "$c: измерено"; else bad "$c: не измерено: $(obs diag-host "$c" | jq -c 'map(.status)' 2>/dev/null)"; fi
done
echo "env  NTPSynchronized: $(timedatectl show --property=NTPSynchronized --value 2>&1)"
eq "host.memory.oom до OOM: ok" "$(obs diag-host host.memory.oom | jq -r '.[0].status + " " + (.[0].value|tostring)' 2>/dev/null)" "ok 0"
# Маршрут по умолчанию (шаг 5.6): у исполнителя CI маршрут IPv4 есть — ipv4.route по настоящей
# таблице ядра должен быть ok; IPv6 у исполнителя зависит от сети — только строка env.
"$xm" diag --only ipv4 --json >"$out/diag-ipv4" 2>&1
eq "ipv4.route: маршрут по умолчанию" "$(obs diag-ipv4 ipv4.route | jq -r '.[0].status' 2>/dev/null)" ok
"$xm" diag --only ipv6 --json >"$out/diag-ipv6" 2>&1
echo "env  ipv6.route: $(obs diag-ipv6 ipv6.route | jq -r '.[0].status' 2>/dev/null)"
# Цель REALITY (шаг 8.2): настоящая проверка цели из состояния (выбрана установкой выше) — измерена,
# не error; ok или fail зависит от цели в момент прогона — строка env.
"$xm" diag --only tls --json >"$out/diag-tls" 2>&1
if measured "$(obs diag-tls tls.target)"; then ok "tls.target: измерено"; else bad "tls.target: не измерено: $(obs diag-tls tls.target | jq -c 'map(.status)' 2>/dev/null)"; fi
echo "env  tls.target: $(obs diag-tls tls.target | jq -c '.[0] | [.status, .value]' 2>/dev/null)"
# shellcheck disable=SC2317 # вызывается через check
oom() { # oom — служба падает по нехватке памяти, systemd пишет итог oom-kill (не дольше 30 с)
	systemctl set-property --runtime xray.service MemoryMax=4M MemorySwapMax=0 || return 1
	systemctl restart xray.service
	for _ in $(seq 60); do
		(($(oomcount) > 0)) && return 0
		sleep 0.5
	done
	return 1
}
check "OOM: systemd записал итог oom-kill службы xray" oom
systemctl set-property --runtime xray.service MemoryMax=infinity MemorySwapMax=infinity
systemctl reset-failed xray.service
systemctl restart xray.service
check "OOM: служба снова активна без ограничения" systemctl is-active --quiet xray.service
diag_host diag-oom
eq "diag после OOM: код 4" "$?" 4
want=$(oomcount)
eq "host.memory.oom после OOM: fail и число записей" "$(obs diag-oom host.memory.oom | jq -r '.[0].status + " " + (.[0].value|tostring)' 2>/dev/null)" "fail $want"
check "diag после OOM: вывод host.memory.oom" jq -e '.data.findings | any(.code == "host.memory.oom")' "$out/diag-oom"

# 12b. Бюджеты (overview.md §8, шаг 8 фазы 5). Память разовой команды — пик VmHWM самого xm (без
# дочерних xray), снятый опросом /proc, пока процесс жив: нижняя оценка пика; итог печатается
# строкой env для записи замера. Нет ни одного отсчёта — провал, а не ноль.
peak() { # peak ВЫВОД КОМАНДА… — пик RSS xm в КБ на stdout
	local pid hwm last=""
	"$xm" "${@:2}" >"$out/$1" 2>&1 </dev/null &
	pid=$!
	while hwm=$(awk '/^VmHWM:/ {print $2}' "/proc/$pid/status" 2>/dev/null) && [[ -n $hwm ]]; do
		last=$hwm
		sleep 0.01
	done
	wait "$pid"
	echo "$last"
}
for c in "status --json" "diag --json" "add budget --json" "backup --json" "update --check --json" "logs"; do
	read -ra argv <<<"$c"
	kb=$(peak "budget-${argv[0]}" "${argv[@]}")
	echo "env  память xm ${argv[0]}: ${kb:-нет отсчёта} КБ"
	if [[ $kb =~ ^[0-9]+$ ]] && ((kb <= 20480)); then ok "бюджет памяти: xm ${argv[0]} ≤ 20 МБ"; else bad "бюджет памяти: xm ${argv[0]} — «$kb» КБ"; fi
done
size=$(stat -c %s "$xm")
echo "env  размер xm (сборка CI, без -s -w): $size байт"
if ((size <= 15 * 1024 * 1024)); then ok "бюджет: размер xm ≤ 15 МБ"; else bad "бюджет: размер xm $size"; fi
if pgrep -x xm >/dev/null; then bad "бюджет: процессы xm в простое"; else ok "бюджет: процессов xm в простое нет"; fi
data=$(du -sk /var/lib/xm | cut -f1)
echo "env  данные /var/lib/xm: $data КБ"
if [[ $data =~ ^[0-9]+$ ]] && ((data <= 102400)); then ok "бюджет: /var/lib/xm ≤ 100 МБ"; else bad "бюджет: /var/lib/xm «$data» КБ"; fi

# 12c. xm ui (фаза 6, шаг 6; ADR-0007, ADR-0049): слушатель только на 127.0.0.1, вход по разовому
# токену, отказ чужому Host, порт закрыт после выхода, память в бюджете (overview.md §8). Запрет
# частных адресов назначения для клиента VPN через тоннель доказан на трафике уже задачей A1
# (TestL3PrivateDestinationsBlocked, roadmap.md §7): правило общее для любого адреса и порта
# петли, отдельного трафикового теста с клиентом Xray здесь не требуется.
uiport=8088
"$xm" ui >"$out/ui" 2>"$out/ui.err" &
uipid=$!
uiline=""
for _ in $(seq 50); do
	uiline=$(grep -m1 '^Панель: ' "$out/ui" 2>/dev/null) && [[ -n $uiline ]] && break
	kill -0 "$uipid" 2>/dev/null || break
	sleep 0.1
done
uitoken=$(grep -oP 'token=\K[A-Za-z0-9_-]+' <<<"$uiline")
if kill -0 "$uipid" 2>/dev/null && [[ $uitoken =~ ^[A-Za-z0-9_-]{43}$ ]]; then
	ok "xm ui: запущен, ссылка с токеном в stdout"
else
	bad "xm ui: не запустился или нет токена в выводе"
fi
check "xm ui: порт $uiport слушается только на 127.0.0.1" bash -c "[[ \$(ss -ltnH 'sport = :$uiport' | awk '{print \$4}' | sort -u) == '127.0.0.1:$uiport' ]]"
# Та же петля, но публичный адрес из шага 1 (addr на lo): слушателя там нет — соединение отвергается.
check "xm ui: недостижим по публичному адресу $addr" bash -c "! curl -s -o /dev/null --max-time 2 http://$addr:$uiport/"
eq "xm ui: чужой Host — отказ" "$(curl -s -o /dev/null -w '%{http_code}' -H 'Host: evil.example' "http://127.0.0.1:$uiport/")" 403
# Токен — секрет (Redactor): телу запроса — через файл с правами 600, не аргументом процесса.
# X-XM-Request обязателен и для /api/v1/session: изменяющий запрос проверяется до маршрутизации
# (api.go ServeHTTP).
jar=$out/.ui.jar
(umask 077 && : >"$jar")
tokbody=$out/.ui-token.json
(umask 077 && printf '{"token":"%s"}' "$uitoken" >"$tokbody")
eq "xm ui: обмен неверного токена — отказ" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-XM-Request: 1' --data '{"token":"bad"}' "http://127.0.0.1:$uiport/api/v1/session")" 401
eq "xm ui: обмен токена на сессию" "$(curl -s -c "$jar" -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-XM-Request: 1' --data-binary "@$tokbody" "http://127.0.0.1:$uiport/api/v1/session")" 204
eq "xm ui: повторный обмен того же токена — отказ" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -H 'X-XM-Request: 1' --data-binary "@$tokbody" "http://127.0.0.1:$uiport/api/v1/session")" 401
eq "xm ui: без сессии — отказ" "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$uiport/api/v1/status")" 401
eq "xm ui: страница панели" "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:$uiport/")" 200
check "xm ui: status с сессией" bash -c "curl -s -b '$jar' 'http://127.0.0.1:$uiport/api/v1/status' | jq -e '.data.installed'"
eq "xm ui: изменяющий запрос без X-XM-Request — отказ" "$(curl -s -b "$jar" -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' --data '{"name":""}' "http://127.0.0.1:$uiport/api/v1/profiles")" 403
uikb=$(awk '/^VmHWM:/ {print $2}' "/proc/$uipid/status" 2>/dev/null)
echo "env  память xm ui: ${uikb:-нет отсчёта} КБ"
if [[ $uikb =~ ^[0-9]+$ ]] && ((uikb <= 30720)); then ok "бюджет памяти: xm ui ≤ 30 МБ"; else bad "бюджет памяти: xm ui — «$uikb» КБ"; fi
kill -INT "$uipid" 2>/dev/null
for _ in $(seq 50); do kill -0 "$uipid" 2>/dev/null || break; sleep 0.1; done
check "xm ui: процесс завершился по Ctrl-C" bash -c "! kill -0 $uipid 2>/dev/null"
check "xm ui: после выхода порт $uiport свободен" bash -c "! ss -ltnH 'sport = :$uiport' | grep -q ."
rm -f "$jar"

# 13. Удаление (data-model.md §6, ADR-0042) — последним: дальше службы нет. Посторонние файлы
# рядом с путями манифеста должны остаться.
foreign=(/usr/local/lib/l4-foreign /usr/local/etc/l4-foreign /var/lib/l4-foreign /etc/l4-foreign)
for f in "${foreign[@]}"; do echo l4 >"$f"; done
"$xm" uninstall >"$out/uninstall" 2>&1
eq "uninstall: код" "$?" 0
check "uninstall: служба и юнит сняты" bash -c '! systemctl is-active --quiet xray.service && [[ ! -e /etc/systemd/system/xray.service ]]'
check "uninstall: бинарники Xray и xm сняты" bash -c '[[ ! -e /usr/local/lib/xm && ! -e /usr/local/bin/xm ]]'
check "uninstall: состояние и конфигурация на месте" test -s /etc/xm/state.json -a -s /usr/local/etc/xray/config.json
check "uninstall: снимок сделан" bash -c 'compgen -G "/var/lib/xm/backups/*-uninstall.tar.gz" >/dev/null'
check "uninstall: порт $port свободен" bash -c "! ss -ltnH 'sport = :$port' | grep -q ."
# xm удалён вместе со службой: --purge — от собранного бинарника (ADR-0042, «Последствия»).
echo no | "$src" uninstall --purge >"$out/purge-no" 2>&1
eq "uninstall --purge без слова: код" "$?" 2
check "uninstall --purge без слова: состояние на месте" test -s /etc/xm/state.json
echo purge | "$src" uninstall --purge >"$out/purge" 2>&1
eq "uninstall --purge: код" "$?" 0
gone=0
for p in /usr/local/bin/xm /usr/local/lib/xm /etc/xm /usr/local/etc/xray /etc/systemd/system/xray.service /var/lib/xm /run/xm; do
	[[ -e $p || -L $p ]] && { bad "uninstall --purge: остался $p"; gone=1; }
done
((gone == 0)) && ok "uninstall --purge: путей манифеста нет"
check "uninstall --purge: пользователя xray нет" bash -c '! getent passwd xray >/dev/null'
for f in "${foreign[@]}"; do check "посторонний файл цел: $f" grep -qx l4 "$f"; done
rm -f "${foreign[@]}"
"$src" uninstall >"$out/uninstall-again" 2>&1
eq "uninstall после --purge: не установлено, код" "$?" 3
# Вывод обновления, снимков и удаления — тоже канарейка: секретов состояния и токена API в нём нет (значения сняты до удаления).
(umask 077 && cat "$out/.secrets" >"$out/.canary")
[[ -s $out/.token ]] && cat "$out/.token" >>"$out/.canary"
grep -qF -f "$out/.canary" "$out/update-check" "$out/update-to" "$out/update-rollback" "$out/backup" "$out/restore" "$out/status-restored" "$out/diag-host" "$out/diag-oom" "$out/diag-ipv4" "$out/diag-ipv6" "$out/diag-tls" "$out/budget-status" "$out/budget-diag" "$out/budget-backup" "$out/budget-update" "$out/budget-logs" "$out/uninstall" "$out/purge-no" "$out/purge" "$out/uninstall-again"
case $? in
0) bad "секрет состояния в выводе update, backup, restore или uninstall" ;;
1) ok "вывод update, backup, restore и uninstall без секретов состояния" ;;
*) bad "канарейка uninstall: grep не прочитал вывод" ;;
esac

if ((fails == 0)); then echo "l4: PASS"; else echo "l4: FAIL ($fails)"; fi
((fails == 0))
