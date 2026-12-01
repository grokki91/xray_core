#!/usr/bin/env bash
# Тесты скрипта приёмки L5 (tests/acceptance/l5.sh) без VPS: скрипт удаляет установку xm, поэтому
# без явного согласия и верных аргументов он отказывает кодом 2 до любого действия — сети, apt,
# временных файлов. Действия подменены заглушками, которые оставляют след. Сеть и root не нужны.
# Запуск: bash tests/test-l5.sh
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

mkdir "$work/bin"
for t in curl apt-get mktemp systemctl; do
	printf '#!/usr/bin/env bash\necho %s >>"%s/called"\nexit 1\n' "$t" "$work" >"$work/bin/$t"
	chmod 755 "$work/bin/$t"
done

refuses() { # refuses ЧТО ОЖИДАЕМЫЙ_ТЕКСТ АРГУМЕНТЫ… — код 2, текст в stderr, ни одного действия
	local what=$1 want=$2 rc
	shift 2
	rm -f "$work/called"
	PATH="$work/bin:$PATH" bash tests/acceptance/l5.sh "$@" >"$work/out" 2>&1
	rc=$?
	if [[ $rc == 2 ]] && grep -qF -- "$want" "$work/out" && [[ ! -e $work/called ]]; then
		ok "$what"
	else
		no "$what: код $rc, вызвано: $({ tr '\n' ' ' <"$work/called"; } 2>/dev/null), вывод: $(head -n 2 "$work/out")"
	fi
}

refuses "без аргументов — отказ" "usage"
refuses "без согласия на удаление — отказ" "--purge-current" --from v0.0.4
refuses "версия не по форме — отказ" "usage" --from 0.0.4 --purge-current
refuses "--from без значения — отказ" "usage" --purge-current --from
refuses "неизвестный флаг — отказ" "usage" --from v0.0.4 --purge-current --yes

if ((fails == 0)); then echo "test-l5: PASS"; else echo "test-l5: FAIL ($fails)"; fi
((fails == 0))
