#!/usr/bin/env bash
# Приёмка L5 (docs/testing.md §7) на живом VPS одной командой. Пункты 1 и 3–11 скрипт проверяет
# сам; «клиент подключается» — клиентом Xray на этом же сервере через его публичный адрес
# (решение владельца 2026-12-01). Пункт 2 — настоящие клиенты на устройствах владельца: скрипт
# показывает ссылки и QR, ждёт ответов и стирает экран терминала (прокрутку tmux и screen и журнал
# SSH-клиента скрипт не стирает).
#
# РАЗРУШАЕТ текущую установку xm: начинает с uninstall --purge — ключи и ссылки сменятся.
#   sudo bash tests/acceptance/l5.sh --from vX.Y.Z --purge-current
# Кандидат — последний выпуск (команда установки из README); --from — прежний выпуск для п. 11.
# Порядок: очистка → 1 → 2 … 9 → 10 (purge) → 11 (прежний выпуск → update --self).
# Вывод: ход по шагам и в конце блок «итог» — строки для issue фазы 5. Адресов, ссылок, ключей и
# вывода xm в нём нет (docs/security/secrets.md); вывод xm — во временном каталоге 0700,
# удаляется при выходе. Нет jq — ставится через apt и снимается при выходе.
set -u
export LC_ALL=C.UTF-8
here=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo=grokki91/xray_core
xm=/usr/local/bin/xm
probe=http://cp.cloudflare.com/generate_204 # тестовый адрес самопроверки (diagnostics.md §4); через клиента — внутри VLESS
manifest=(/usr/local/bin/xm /usr/local/lib/xm /etc/xm /usr/local/etc/xray /etc/systemd/system/xray.service /var/lib/xm /run/xm)

usage() {
	echo "usage: sudo bash $0 --from vX.Y.Z --purge-current" >&2
	exit 2
}
from='' agreed=0
while (($#)); do
	case $1 in
	--from)
		from=${2:-}
		shift 2 || usage
		;;
	--purge-current)
		agreed=1
		shift
		;;
	*) usage ;;
	esac
done
[[ $from =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || usage
((agreed)) || {
	echo "l5: скрипт удаляет текущую установку xm вместе с ключами; согласие — флаг --purge-current" >&2
	exit 2
}
((EUID == 0)) || {
	echo "l5: нужен root" >&2
	exit 2
}
for t in curl sha256sum ss systemctl getent dpkg-query apt-get; do
	command -v "$t" >/dev/null || {
		echo "l5: нет утилиты $t" >&2
		exit 1
	}
done

box=$(mktemp -d) # вывод xm и конфигурация клиента: на экран не идут
new_pkgs=()
traffic_pid='' screen=0
cleanup() {
	((screen)) && printf '\033[3J\033[H\033[2J' >/dev/tty # ссылки и QR пункта 2, если выход посреди него
	[[ -n $traffic_pid ]] && kill "$traffic_pid" 2>/dev/null
	pkill -f "^$box/" 2>/dev/null
	rm -rf -- "$box" "${export_file:-}"
	if ((${#new_pkgs[@]})); then
		DEBIAN_FRONTEND=noninteractive apt-get purge -y -qq "${new_pkgs[@]}" >/dev/null 2>&1 ||
			echo "l5: не удалось снять поставленные пакеты: ${new_pkgs[*]}" >&2
	fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if ! command -v jq >/dev/null; then # только jq и его библиотеки, которых не было до скрипта
	for p in jq libjq1 libonig5; do
		dpkg-query -W -f='${Status}' "$p" 2>/dev/null | grep -q 'ok installed' || new_pkgs+=("$p")
	done
	{ apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq jq; } >/dev/null 2>&1 || {
		echo "l5: не удалось поставить jq" >&2
		exit 1
	}
fi

# ─── Вывод: ход — строками ok/FAIL; итог — по пункту
point=0
declare -A why skip
ok() { echo "ok   $point. $1"; }
bad() {
	echo "FAIL $point. $1"
	why[$point]+="${why[$point]:+; }$1"
}
eq() { # eq ЧТО ПОЛУЧЕНО ОЖИДАЕТСЯ
	if [[ $2 == "$3" ]]; then ok "$1"; else bad "$1: получено «$2», ожидалось «$3»"; fi
}
is() { # is ЧТО КОМАНДА… — успех команды
	local what=$1
	shift
	if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi
}
rc=0
x() { # x ФАЙЛ АРГУМЕНТЫ_XM… — запуск xm без ввода; код — в rc
	local f=$1
	shift
	"$xm" "$@" >"$box/$f" 2>&1 </dev/null
	rc=$?
}
code() { # code ЧТО ОЖИДАЕМЫЙ_КОД [ФАЙЛ] — провал печатает конец вывода xm: команды без секретов, он прошёл редактор xm
	if [[ $rc == "$2" ]]; then
		ok "$1: код $rc"
	else
		bad "$1: код $rc, ожидался $2"
		[[ -n ${3:-} ]] && tail -n 3 "$box/$3" | sed 's/^/     | /'
	fi
}

# ─── Состояние и клиент
st() { jq -r "$@" /etc/xm/state.json 2>/dev/null; }
id_of() { st --arg n "$1" '.profiles[] | select(.name == $n) | .id'; }
installed() { [[ -x $xm && -s /etc/xm/state.json ]]; }
present() {
	local p
	for p in "${manifest[@]}"; do [[ -e $p || -L $p ]] && return 0; done
	getent passwd xray >/dev/null
}
active() { systemctl is-active --quiet xray.service; }
xray_version() { "$xm" status --json 2>/dev/null | jq -r '.data.versions.xray' 2>/dev/null; }
xm_version() { "$xm" version 2>/dev/null; }
links() { grep -o 'vless://[^[:space:]]*' "$box/$1" | sort | sha256sum | cut -c1-16; } # отпечаток ссылок, не сами ссылки

client() { # client UUID СЕМЕЙСТВО — клиент Xray к публичному адресу семейства; на stdout «НОМЕР PID»
	# Как у самопроверки (ADR-0032): HTTP-прокси на сокете 0600 в каталоге 0700 — чужим процессам
	# клиент недоступен; UUID — через файл, адрес — из состояния: в аргументах процессов секретов нет.
	local n=$BASHPID sock # client идёт в подстановке команды: номер — PID подоболочки, у каждого вызова свой
	sock=$box/c$n.sock
	(umask 077 && printf '%s\n' "$1" >"$box/id$n" &&
		jq --rawfile id "$box/id$n" --arg fam "$2" --arg sock "$sock" -f "$here/client.jq" /etc/xm/state.json >"$box/client$n.json") 2>/dev/null || {
		rm -f "$box/id$n"
		[[ -n $(st ".server.addresses.ipv$2 // empty") ]] || return 2
		return 3
	}
	rm -f "$box/id$n"
	cp /usr/local/lib/xm/core/current/xray "$box/xray$n" 2>/dev/null || return 3
	"$box/xray$n" run -c "$box/client$n.json" >/dev/null 2>&1 &
	for _ in $(seq 50); do
		[[ -S $sock ]] && break
		sleep 0.1
	done
	echo "$n $!"
}
get() { # get СОКЕТ — код ответа тестового адреса через клиента; запрос по HTTP с абсолютным адресом — прокси Xray
	curl -s --noproxy '' --unix-socket "$1" --request-target "$probe" -o /dev/null -w '%{http_code}' -m 15 "$probe"
}
connect() { # connect UUID СЕМЕЙСТВО — 0: тестовый адрес ответил 204 через сервер; 1: нет; 2: нет адреса семейства; 3: клиент не собран
	local c n pid got
	c=$(client "$1" "$2") || return $?
	read -r n pid <<<"$c"
	got=$(get "$box/c$n.sock")
	kill "$pid" 2>/dev/null
	wait "$pid" 2>/dev/null
	rm -f "$box/c$n.sock" "$box/client$n.json" "$box/xray$n"
	[[ $got == 204 ]]
}
reach() { # reach UUID ИМЯ — клиент профиля подключается по IPv4 и IPv6
	local f r
	[[ -n $1 ]] || {
		bad "клиент $2: профиля нет в состоянии"
		return
	}
	for f in 4 6; do
		connect "$1" "$f"
		r=$?
		case $r in
		0) ok "клиент $2 по IPv$f подключается" ;;
		1) bad "клиент $2 по IPv$f не подключается" ;;
		2) bad "клиент $2: у сервера нет адреса IPv$f" ;;
		*) bad "клиент $2 по IPv$f: клиент не собран из состояния" ;;
		esac
	done
}
noreach() { # noreach UUID ИМЯ — клиент удалённого профиля не подключается
	connect "$1" 4
	case $? in
	1) ok "клиент $2 (профиль удалён) не подключается" ;;
	0) bad "клиент $2 (профиль удалён) подключается" ;;
	*) bad "клиент $2: проверка не выполнена" ;;
	esac
}
canary() { # значения из состояния, которых не должно быть в журнале и экспорте; дописываются, не заменяются
	(umask 077 && st '(.server.addresses | .ipv4, .ipv6, .domain), (.inbounds[].reality | .private_key, .public_key, .short_ids[]), .profiles[].id, .selftest.id' | grep -v '^null$' | grep . >>"$box/.canary")
	sort -u -o "$box/.canary" "$box/.canary"
}
clean() { # clean ЧТО ФАЙЛ — в файле нет значений канарейки
	[[ -s $box/.canary ]] || {
		bad "$1: канарейка пуста"
		return
	}
	grep -qF -f "$box/.canary" "$2"
	case $? in
	0) bad "$1: найдены адрес, UUID или ключ" ;;
	1) ok "$1: без адресов, UUID и ключей" ;;
	*) bad "$1: файл не прочитан" ;;
	esac
}
loader() { # loader ВЫВОД [ВЕРСИЯ] — команда установки из README; ВЕРСИЯ — XM_VERSION
	curl -fsSL --proto '=https' --tlsv1.2 -o "$box/install.sh" "https://github.com/$repo/releases/latest/download/install.sh" || {
		rc=90
		return
	}
	XM_VERSION=${2:-} bash "$box/install.sh" >"$box/$1" 2>&1 </dev/null
	rc=$?
}
ask() { # ask ВОПРОС — ответ владельца y/n с терминала
	local a
	while :; do
		printf '%s [y/n] ' "$1" >/dev/tty
		read -r a </dev/tty || return 1
		case $a in [yYдД]) return 0 ;; [nNнН]) return 1 ;; esac
	done
}

# ─── 0. Среда и очистка
cand=$(curl -fsS --proto '=https' --tlsv1.2 -o /dev/null -w '%{redirect_url}' "https://github.com/$repo/releases/latest")
cand=${cand##*/}
[[ $cand =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
	echo "l5: последний выпуск не определён" >&2
	exit 1
}
[[ $cand != "$from" ]] || {
	echo "l5: --from совпадает с кандидатом $cand" >&2
	exit 2
}
os=$(sed -n 's/^PRETTY_NAME=//p' /etc/os-release | tr -d '"')
echo "env  кандидат $cand, прежний $from, ОС $os"
# Напрямую — тем же HTTP, что через клиента: закрытый у хостера порт 80 остановит прогон здесь, а не
# ложными провалами «не подключается» в каждом пункте.
[[ $(curl -s -o /dev/null -w '%{http_code}' -m 15 "$probe") == 204 ]] || {
	echo "l5: тестовый адрес недоступен с сервера напрямую — клиент на сервере ничего не докажет" >&2
	exit 1
}
if present; then
	purger=$xm
	if [[ ! -x $purger ]]; then # xm уже снят (uninstall без --purge): xm кандидата во временном каталоге, сверка как у install.sh
		base="https://github.com/$repo/releases/download/$cand"
		curl -fsSL --proto '=https' --tlsv1.2 -o "$box/xm" "$base/xm-linux-amd64" &&
			curl -fsSL --proto '=https' --tlsv1.2 -o "$box/SHA256SUMS" "$base/SHA256SUMS" || {
			echo "l5: не скачан xm кандидата" >&2
			exit 1
		}
		want=$(awk '$2 == "xm-linux-amd64" || $2 == "*xm-linux-amd64" { print $1 }' "$box/SHA256SUMS")
		[[ $want =~ ^[0-9a-f]{64}$ && $(sha256sum "$box/xm" | cut -d' ' -f1) == "$want" ]] || {
			echo "l5: SHA-256 xm кандидата не совпадает с SHA256SUMS" >&2
			exit 1
		}
		chmod 700 "$box/xm"
		purger=$box/xm
	fi
	echo purge | "$purger" uninstall --purge >"$box/purge0" 2>&1
	r=$?
	if ((r != 0)) || present; then
		echo "l5: прежняя установка не удалена (uninstall --purge: код $r); чистый сервер — условие п. 1" >&2
		tail -n 3 "$box/purge0" | sed 's/^/     | /' >&2
		exit 1
	fi
	echo "env  прежняя установка удалена"
fi

# ─── Пункты docs/testing.md §7
p1() { # одна команда установки из README
	loader install1
	code "установка" 0
	installed || return
	eq "xm version" "$(xm_version)" "xm $cand"
	local want
	want=$(st '[.server.addresses | .domain, .ipv4, .ipv6 | select(. != null and . != "")] | length')
	[[ -n $(st '.server.addresses.ipv6 // empty') ]] || bad "у сервера нет адреса IPv6 в состоянии: чек-лист требует оба"
	eq "ссылки на каждый адрес" "$(grep -c 'vless://' "$box/install1")" "$want"
	is "QR в выводе" grep -q $'\e\\[' "$box/install1"
	eq "status: вердикт" "$("$xm" status --json 2>/dev/null | jq -r '.data.health.verdict')" ok
	id1=$(id_of profile-1)
	reach "$id1" profile-1
	canary
}
p2() { # настоящие клиенты владельца
	local v6
	v6=$(st '.server.addresses.ipv6 // empty')
	if ! : >/dev/tty 2>/dev/null; then
		bad "нет терминала для ответов: пункт 2 — вручную по testing.md §7"
		return
	fi
	{
		echo
		echo "Пункт 2. Ниже ссылки и QR profile-1 — только для ваших устройств; после ответов экран очистится."
		echo "v2rayN — по ссылке IPv4, затем по ссылке IPv6; Hiddify — по первому QR (IPv4) и по второму (IPv6)."
		echo
	} >/dev/tty
	screen=1
	"$xm" show profile-1 >/dev/tty 2>&1
	[[ -n $v6 ]] && "$xm" show profile-1 --address "$v6" >/dev/tty 2>&1
	local q
	for q in "v2rayN по ссылке IPv4" "v2rayN по ссылке IPv6" "Hiddify по QR IPv4" "Hiddify по QR IPv6"; do
		if ask "$q: подключился и открыл страницу?"; then ok "$q (ответ владельца)"; else bad "$q: не подключился (ответ владельца)"; fi
	done
	printf '\033[3J\033[H\033[2J' >/dev/tty
	screen=0
}
p3() { # та же команда повторно
	local before
	before=$(sha256sum /etc/xm/state.json /usr/local/etc/xray/config.json /etc/systemd/system/xray.service | cut -d' ' -f1)
	loader install3
	code "повторная установка" 0
	is "«ничего не изменено»" grep -q 'ничего не изменено' "$box/install3"
	eq "те же ссылки" "$(links install3)" "$(links install1)"
	eq "состояние, конфигурация и юнит не изменились" \
		"$(sha256sum /etc/xm/state.json /usr/local/etc/xray/config.json /etc/systemd/system/xray.service | cut -d' ' -f1)" "$before"
}
p4() { # add, list, show, rm
	x add4 add
	code "add" 0
	name4=$(st '.profiles[-1].name')
	id4=$(id_of "$name4")
	x list4 list
	code "list" 0 list4
	is "list: profile-1 и $name4" bash -c 'grep -q "^profile-1 " "$1" && grep -q "^$2 " "$1"' _ "$box/list4" "$name4"
	is "list без ссылок" bash -c '! grep -q "vless://" "$1"' _ "$box/list4"
	x show4 show "$name4"
	code "show" 0
	is "show: ссылка" grep -q 'vless://' "$box/show4"
	reach "$id4" "$name4"
	x rm4 rm "$name4"
	code "rm" 0 rm4
	is "list: $name4 удалён" bash -c '"$1" list | grep -q "^$2 " && exit 1 || exit 0' _ "$xm" "$name4"
	noreach "$id4" "$name4"
	reach "$id1" profile-1
	echo "$id4" >>"$box/.canary"
}
p5() { # stop, add, start
	x stop5 stop
	code "stop" 0 stop5
	is "stop: служба остановлена" bash -c '! systemctl is-active --quiet xray.service'
	x add5 add
	code "add при остановленной службе" 0
	name5=$(st '.profiles[-1].name')
	id5=$(id_of "$name5")
	is "после add служба осталась остановленной" bash -c '! systemctl is-active --quiet xray.service'
	x start5 start
	code "start" 0 start5
	is "start: служба активна" active
	reach "$id5" "$name5"
	reach "$id1" profile-1
	canary
}
p6() { # update --check, --to, update, --rollback
	x uc6 update --check --json
	code "update --check" 0 uc6
	local cur lo
	cur=$(jq -r '.data.current' "$box/uc6" 2>/dev/null)
	lo=$(jq -r '.data.range.min' "$box/uc6" 2>/dev/null)
	[[ $cur =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $lo =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
		bad "update --check: версии не прочитаны"
		return
	}
	[[ $cur != "$lo" ]] || {
		bad "в проверенном диапазоне одна версия ($cur): прежней нет"
		return
	}
	echo "env  Xray: активная $cur, нижняя граница диапазона $lo"
	x uto6 update --to "$lo" --json
	code "update --to $lo" 0 uto6
	eq "status после --to" "$(xray_version)" "$lo"
	reach "$id1" profile-1
	x up6 update --json
	code "update" 0 up6
	eq "status после update" "$(xray_version)" "$cur"
	reach "$id1" profile-1
	x rb6 update --rollback --json
	code "update --rollback" 0 rb6
	eq "status после --rollback" "$(xray_version)" "$lo"
	reach "$id1" profile-1
}
p7() { # backup, rm, restore
	x bk7 backup --json
	code "backup" 0 bk7
	local bid
	bid=$(jq -r '.data.backups[0].id' "$box/bk7" 2>/dev/null)
	[[ $bid =~ ^[0-9A-Za-z._-]+$ ]] || {
		bad "backup: id снимка не прочитан"
		return
	}
	x rm7 rm "$name5"
	code "rm $name5" 0 rm7
	noreach "$id5" "$name5"
	echo restore | "$xm" restore "$bid" >"$box/restore7" 2>&1
	rc=$?
	code "restore" 0 restore7
	is "list: $name5 вернулся" bash -c '"$1" list | grep -q "^$2 "' _ "$xm" "$name5"
	reach "$id5" "$name5"
}
p8() { # diag, diag --export
	x diag8 diag --json
	code "diag" 0 diag8
	eq "diag: вердикт" "$(jq -r '.data.health' "$box/diag8" 2>/dev/null)" ok
	export_file=/root/l5-diag-$$.json
	x diagx8 diag --export "$export_file"
	code "diag --export" 0 diagx8
	is "экспорт: файл 0600" bash -c '[[ $(stat -c %a "$1") == 600 ]]' _ "$export_file"
	clean "экспорт" "$export_file"
	rm -f "$export_file"
}
p9() { # logs --since во время подключения, logs -f
	local c n='' pid lp
	if c=$(client "$id1" 4); then read -r n pid <<<"$c"; else bad "клиент для подключения не запущен"; fi
	(for _ in $(seq 10); do [[ -n $n ]] && get "$box/c$n.sock" >/dev/null; done) &
	traffic_pid=$!
	x logs9 logs --since 1h
	code "logs --since 1h" 0 logs9
	is "logs --since: строки есть" grep -q . "$box/logs9"
	clean "logs --since" "$box/logs9"
	timeout --preserve-status -s INT 15 "$xm" logs -f >"$box/logsf9" 2>&1 </dev/null &
	lp=$!
	sleep 3
	x restart9 restart # новые записи журнала, пока -f следит
	wait "$lp"
	rc=$?
	code "logs -f до Ctrl-C" 0
	is "logs -f: строки есть" grep -q . "$box/logsf9"
	clean "logs -f" "$box/logsf9"
	kill "$traffic_pid" "${pid:-}" 2>/dev/null
	wait "$traffic_pid" 2>/dev/null
	traffic_pid=''
}
p10() { # uninstall --purge со словом
	local port p left=0
	port=$(st '.server.port')
	echo purge | "$xm" uninstall --purge >"$box/purge10" 2>&1
	rc=$?
	code "uninstall --purge" 0 purge10
	for p in "${manifest[@]}"; do
		[[ -e $p || -L $p ]] && {
			bad "остался $p"
			left=1
		}
	done
	((left)) || ok "путей data-model.md §6 нет"
	is "пользователя xray нет" bash -c '! getent passwd xray'
	is "порт $port свободен" bash -c '! ss -ltnH "sport = :$1" | grep -q .' _ "$port"
}
p11() { # прежний выпуск → update --self
	present && {
		bad "сервер не очищен пунктом 10"
		return
	}
	loader install11 "$from"
	code "установка $from" 0
	installed || return
	eq "xm version до" "$(xm_version)" "xm $from"
	x show11a show profile-1
	code "show до" 0
	x self11 update --self --json
	code "update --self" 0 self11
	eq "xm version после" "$(xm_version)" "xm $cand"
	x show11b show profile-1
	code "show после" 0
	eq "ссылки до и после совпадают" "$(links show11b)" "$(links show11a)"
	reach "$(id_of profile-1)" profile-1
	eq "status: вердикт" "$("$xm" status --json 2>/dev/null | jq -r '.data.health.verdict')" ok
	xray_final=$(xray_version)
}

id1='' name5='' id5='' xray_final=''
for n in 1 2 3 4 5 6 7 8 9 10 11; do
	point=$n
	echo "── пункт $n"
	if ((n <= 10)) && ! installed; then
		skip[$n]="нет установки после пункта 1"
		echo "skip $n. ${skip[$n]}"
		continue
	fi
	if ((n == 7)) && [[ -z $id5 ]]; then
		skip[$n]="нет профиля из пункта 5"
		echo "skip $n. ${skip[$n]}"
		continue
	fi
	"p$n"
done

echo
echo "═══ итог для issue фазы 5 — копировать отсюда ═══"
echo "L5 xm $cand (п. 11 — с $from), $os, Xray ${xray_final:-?}, $(date -u +%F); клиент п. 1, 3–11 — Xray на самом сервере"
fails=0
for n in 1 2 3 4 5 6 7 8 9 10 11; do
	if [[ -n ${skip[$n]:-} ]]; then
		echo "$n — не выполнен: ${skip[$n]}"
		fails=$((fails + 1))
	elif [[ -n ${why[$n]:-} ]]; then
		echo "$n — не прошёл: ${why[$n]}"
		fails=$((fails + 1))
	else
		echo "$n — прошёл"
	fi
done
if ((fails == 0)); then echo "l5: PASS"; else echo "l5: FAIL ($fails)"; fi
((fails == 0))
