#!/usr/bin/env bash
# Тесты загрузчика install.sh без сети и без root. Запуск: bash tests/test-install.sh
# Подменяются только внешние команды через PATH: curl отдаёт файлы из локального каталога релиза,
# id и uname сообщают root и x86_64, install записывает вызов в журнал. Ключ выпусков создаётся в
# тесте и подставляется в копию install.sh вместо закреплённого. В install.sh нет отдельного
# тестового пути: он вызывает те же команды, что на сервере.
set -u
cd "${BASH_SOURCE[0]%/*}/.." || exit 1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fails=0
ok() { printf '  ✓ %s\n' "$1"; }
no() {
  printf '  ✗ FAIL %s\n' "$1"
  fails=$((fails + 1))
}

bin=$work/bin rel=$work/release
mkdir -p "$bin" "$rel"
# curl … -o ФАЙЛ АДРЕС: копирует из $FAKE_RELEASE файл с именем последней части адреса, адрес — в журнал.
cat >"$bin/curl" <<'EOF'
#!/usr/bin/env bash
out='' url='' fmt=''
while (($#)); do
  case $1 in -o) out=$2; shift 2 ;; -w) fmt=$2; shift 2 ;; -*) shift ;; *) url=$1; shift ;; esac
done
echo "curl $url" >>"$FAKE_LOG"
if [[ -n $fmt ]]; then # перенаправление releases/latest
  printf '%s' "https://github.com/grokki91/xray_core/releases/tag/${FAKE_LATEST:-v9.8.7}"
  exit 0
fi
cp -- "$FAKE_RELEASE/${url##*/}" "$out" 2>/dev/null || exit 22
EOF
cat >"$bin/install" <<'EOF'
#!/usr/bin/env bash
echo "install $*" >>"$FAKE_LOG"
EOF
# shellcheck disable=SC2016 # переменные раскрывает подставной скрипт, а не тест
printf '#!/usr/bin/env bash\necho "${FAKE_UID:-0}"\n' >"$bin/id"
# shellcheck disable=SC2016 # то же
printf '#!/usr/bin/env bash\necho "${FAKE_ARCH:-x86_64}"\n' >"$bin/uname"
chmod +x "$bin"/*

# Ключ выпусков теста и копия install.sh с ним; sign — подписать текущий SHA256SUMS.
openssl genpkey -algorithm ed25519 -out "$work/key" 2>/dev/null
openssl genpkey -algorithm ed25519 -out "$work/other" 2>/dev/null
# keyed СТРОКА ВЫВОД — копия install.sh, где строка ключа заменена на СТРОКУ.
keyed() { KEYLINE=$1 awk '/^  local release_key=/ { print ENVIRON["KEYLINE"]; next } { print }' install.sh >"$2"; }
pem=$(openssl pkey -in "$work/key" -pubout)
keyline="  local release_key=\$'${pem//$'\n'/\\n}\\n'"
keyed "$keyline" "$work/install.sh"
grep -qxF "$keyline" "$work/install.sh" || { echo "ключ не подставлен в копию install.sh"; exit 1; }
sign() { openssl pkeyutl -sign -inkey "${1:-$work/key}" -rawin -in "$rel/SHA256SUMS" -out "$rel/SHA256SUMS.sig"; }

printf 'фиктивный бинарник xm\n' >"$rel/xm-linux-amd64"
(cd "$rel" && sha256sum xm-linux-amd64 >SHA256SUMS)
good=$(cat "$rel/SHA256SUMS")
sign

# run ИМЯ — запускает install.sh; код — в $code, журнал — в $work/log
run() {
  : >"$work/log"
  local script=${SCRIPT:-$work/install.sh}
  env PATH="$bin:$PATH" FAKE_LOG="$work/log" FAKE_RELEASE="$rel" "$@" bash "$script" --sni example.com >"$work/out" 2>&1
  code=$?
}
installed() { grep -q '^install -m 0755 .*/xm-linux-amd64 /usr/local/bin/xm$' "$work/log"; }

# ─── Целый бинарник: сверен и установлен (затем запуск /usr/local/bin/xm, которого здесь нет)
run
if installed; then ok "целый бинарник устанавливается"; else no "целый бинарник не установлен: $(tr '\n' ' ' <"$work/log")"; fi
if grep -q '^curl https://github.com/grokki91/xray_core/releases/download/v9.8.7/xm-linux-amd64$' "$work/log"; then ok "по умолчанию — тег последнего релиза из перенаправления"; else no "адрес последнего релиза: $(tr '\n' ' ' <"$work/log")"; fi
run FAKE_LATEST='v1;rm'
if ((code != 0)) && ! grep -q download "$work/log"; then ok "негодный тег из перенаправления — отказ без загрузки"; else no "негодный тег: код $code"; fi

# ─── Подменённый бинарник: отказ до установки
printf 'подменённый бинарник\n' >"$rel/xm-linux-amd64"
run
if ((code != 0)) && ! installed && grep -q 'не совпадает' "$work/out"; then
  ok "подменённый бинарник отвергается до установки"
else
  no "подменённый бинарник: код $code, журнал $(tr '\n' ' ' <"$work/log")"
fi
printf 'фиктивный бинарник xm\n' >"$rel/xm-linux-amd64"

# ─── Нет суммы для бинарника
printf '%s  другой-файл\n' "${good%% *}" >"$rel/SHA256SUMS"
sign
run
if ((code != 0)) && ! installed; then ok "нет суммы — отказ"; else no "нет суммы: код $code"; fi
printf '%s\n' "$good" >"$rel/SHA256SUMS"
sign

# ─── Подпись SHA256SUMS (ADR-0055): отказ до установки
printf '%s\n%s  xm-linux-amd64\n' "$good" "${good%% *}" >"$rel/SHA256SUMS"
run
if ((code != 0)) && ! installed && grep -q 'не подтверждена' "$work/out"; then ok "SHA256SUMS изменён после подписи — отказ"; else no "изменённый SHA256SUMS: код $code"; fi
printf '%s\n' "$good" >"$rel/SHA256SUMS"
sign "$work/other"
run
if ((code != 0)) && ! installed && grep -q 'не подтверждена' "$work/out"; then ok "чужая подпись — отказ"; else no "чужая подпись: код $code"; fi
rm "$rel/SHA256SUMS.sig"
run
if ((code != 0)) && ! installed && grep -q 'нет подписи' "$work/out"; then ok "нет подписи — отказ"; else no "нет подписи: код $code"; fi
sign
keyed "  local release_key=''" "$work/nokey.sh"
SCRIPT=$work/nokey.sh run
if ((code != 0)) && ! grep -q curl "$work/log" && grep -q 'не закреплён' "$work/out"; then ok "ключ не закреплён — отказ без загрузки"; else no "ключ не закреплён: код $code"; fi

# ─── Фиксированная версия
run XM_VERSION=v0.0.1
if grep -q '^curl https://github.com/grokki91/xray_core/releases/download/v0.0.1/SHA256SUMS$' "$work/log" && installed; then ok "XM_VERSION — фиксированный релиз"; else no "фиксированная версия: $(tr '\n' ' ' <"$work/log")"; fi
run XM_VERSION='v1;x'
if ((code == 2)) && ! grep -q curl "$work/log"; then ok "неверная XM_VERSION — отказ без загрузки"; else no "неверная XM_VERSION: код $code"; fi

# ─── Предусловия: отказ до загрузки
run FAKE_UID=1000
if ((code == 3)) && ! grep -q curl "$work/log"; then ok "не root — отказ"; else no "не root: код $code"; fi
run FAKE_ARCH=aarch64
if ((code == 3)) && ! grep -q curl "$work/log"; then ok "не x86_64 — отказ"; else no "не x86_64: код $code"; fi
mv "$bin/curl" "$work/curl.off"
nocurl=$work/nocurl
mkdir -p "$nocurl"
for t in bash env sha256sum awk mktemp rm openssl; do ln -s "$(command -v "$t")" "$nocurl/$t"; done
: >"$work/log"
env PATH="$bin:$nocurl" FAKE_LOG="$work/log" bash "$work/install.sh" >"$work/out" 2>&1
code=$?
if ((code == 3)) && grep -q 'нет curl' "$work/out"; then ok "нет curl — отказ с названием пакета"; else no "нет curl: код $code"; fi
mv "$work/curl.off" "$bin/curl"
rm "$nocurl/openssl"
: >"$work/log"
env PATH="$bin:$nocurl" FAKE_LOG="$work/log" FAKE_RELEASE="$rel" bash "$work/install.sh" >"$work/out" 2>&1
code=$?
if ((code == 3)) && grep -q 'нет openssl' "$work/out" && ! grep -q curl "$work/log"; then ok "нет openssl — отказ с названием пакета"; else no "нет openssl: код $code"; fi

((fails == 0)) || exit 1
