#!/usr/bin/env bash
# Тесты сканера scripts/guard.sh и хуков .claude/hooks/*.sh. Запуск: bash tests/test-guards.sh
# Образцы «секретов» собираются из частей во время теста: в файле их нет, сканер репозитория
# на этот файл не срабатывает. Хуки проверяются на временной копии репозитория.
set -u
cd "${BASH_SOURCE[0]%/*}/.." || exit 1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export TMPDIR=$work
fails=0
ok() { printf '  ✓ %s\n' "$1"; }
no() {
  printf '  ✗ FAIL %s\n' "$1"
  fails=$((fails + 1))
}
# expect КОД ИМЯ КОМАНДА… — команда должна завершиться с этим кодом
expect() {
  local want=$1 name=$2 got
  shift 2
  "$@" >"$work/out" 2>&1
  got=$?
  if [[ $got == "$want" ]]; then ok "$name"; else no "$name: код $got, ожидался $want — $(head -n 3 "$work/out" | tr '\n' ' ')"; fi
}

# ─── Образцы
pub4="93.184"".216.34"
pub6="2a01:4f8"":c17::1"
uuid="3f2b8c1a-9d4e""-4f6a-8b7c-1a2b3c4d5e6f"
key=$(printf 'k%.0s' {1..20})$(printf 'Z%.0s' {1..23})
dummy_key=$(printf 'A%.0s' {1..43})
token="gh""p_$(printf 'a1%.0s' {1..18})"
link="vless:""//user-secret@example.com:443"
pem="-----BEGIN OPENSSH PRIVATE"" KEY-----"

text() { printf '%s\n' "$1" >"$work/t.txt"; }
scan_fail() {
  text "$2"
  expect 1 "guard ловит: $1" bash scripts/guard.sh --text "$work/t.txt"
}
scan_pass() {
  text "$2"
  expect 0 "guard пропускает: $1" bash scripts/guard.sh --text "$work/t.txt"
}

echo "guard --text"
scan_fail "публичный IPv4" "server $pub4 port 443"
scan_fail "глобальный IPv6" "listen [$pub6]:443"
scan_fail "настоящий UUID" "id: $uuid"
scan_fail "блок приватного ключа" "$pem"
scan_fail "ключ REALITY" "\"privateKey\": \"$key\""
scan_fail "ключ в ссылке" "pbk=$key&fp=chrome"
scan_fail "токен GitHub" "export TOKEN=$token"
scan_fail "ссылка с учётными данными" "$link"
scan_pass "документационные и частные IPv4, резолвер" "203.0.113.7 192.0.2.1 10.0.0.1 127.0.0.1 1.1.1.1 0.0.0.0"
scan_pass "документационный IPv6" "2001:db8::10"
scan_pass "фиктивный UUID" "00000000-0000-4000-8000-000000000001"
scan_pass "заглушка ключа" "\"private_key\": \"$dummy_key\""
scan_pass "ссылка с фиктивным UUID" "vless:""//00000000-0000-4000-8000-000000000001@example.com:443?type=xhttp"
scan_pass "версии и хэши" "Xray v26.11.9, Go 1.27, sing-box 1.14.4, коммит 8cdf7bf"

text "id: $uuid at $pub4"
out=$(bash scripts/guard.sh --text "$work/t.txt" 2>&1)
if grep -qF -e "$uuid" -e "$pub4" <<<"$out"; then no "guard не печатает значение целиком"; else ok "guard не печатает значение целиком"; fi

# ─── Временная копия репозитория: сканер по ветке и хуки
copy=$work/repo
mkdir -p "$copy/.claude" "$copy/docs"
cp -r scripts "$copy/"
cp -r .claude/hooks "$copy/.claude/"
git -C "$copy" init -q
git -C "$copy" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m init
export CLAUDE_PROJECT_DIR=$copy

echo "guard --branch"
expect 0 "чистое дерево" bash -c "cd '$copy' && bash scripts/guard.sh --branch"
printf 'addr = %s\n' "$pub4" >"$copy/notes.txt"
expect 1 "адрес в новом файле" bash -c "cd '$copy' && bash scripts/guard.sh --branch"
rm "$copy/notes.txt"
: >"$copy/.env"
expect 1 "файл .env" bash -c "cd '$copy' && bash scripts/guard.sh --branch"
rm "$copy/.env"
: >"$copy/.env.example"
expect 0 "файл .env.example" bash -c "cd '$copy' && bash scripts/guard.sh --branch"
rm "$copy/.env.example"

hook() { # hook ИМЯ JSON — вход хука со stdin
  local h=$1
  shift
  bash "$copy/.claude/hooks/$h.sh" <<<"$1"
}
bash_in() { jq -n --arg c "$1" '{session_id: "s1", tool_name: "Bash", tool_input: {command: $c}}'; }
write_in() { jq -n --arg f "$1" --arg c "$2" '{session_id: "s1", tool_name: "Write", tool_input: {file_path: $f, content: $c}}'; }
edit_in() { jq -n --arg f "$1" --arg c "$2" '{session_id: "s1", tool_name: "Edit", tool_input: {file_path: $f, old_string: "x", new_string: $c}}'; }
mcp_in() { jq -n --arg t "$1" --arg b "$2" '{session_id: "s1", tool_name: $t, tool_input: {owner: "o", repo: "r", title: "t", body: $b, draft: true}}'; }
pr_in() { jq -n --arg t "$1" --argjson d "$2" '{session_id: "s1", tool_name: $t, tool_input: {owner: "o", repo: "r", pullNumber: 1, draft: $d}}'; }

echo "publish-guard"
expect 0 "посторонняя команда" hook publish-guard "$(bash_in 'ls -la')"
expect 0 "git status не проверяется" hook publish-guard "$(bash_in 'git status')"
expect 0 "чистый git commit" hook publish-guard "$(bash_in 'git commit -m "docs: update"')"
expect 2 "git commit с адресом в сообщении" hook publish-guard "$(bash_in "git commit -m 'fix for $pub4'")"
printf '%s\n' "$uuid" >"$copy/leak.txt"
expect 2 "git push при находке в дереве" hook publish-guard "$(bash_in 'git push -u origin main')"
rm -f "$copy/leak.txt"
# Рабочее дерево того же репозитория (исполнитель оркестратора) проверяется само; чужой
# репозиторий из cwd корень не подменяет.
cwd_in() { jq -n --arg c "$1" --arg d "$2" '{session_id: "s1", tool_name: "Bash", cwd: $d, tool_input: {command: $c}}'; }
wt=$work/wt
git -C "$copy" worktree add -q --detach "$wt"
cp -r "$copy/scripts" "$wt/"
mkdir -p "$wt/.claude" && cp -r "$copy/.claude/hooks" "$wt/.claude/"
expect 0 "чистое рабочее дерево" hook publish-guard "$(cwd_in 'git commit -m m' "$wt")"
expect 2 "cd ПУТЬ && git commit" hook publish-guard "$(cwd_in "cd $wt && git commit -m m" "$copy")"
expect 2 "pushd ПУТЬ; git push" hook publish-guard "$(cwd_in "pushd $wt; git push -u origin x" "$copy")"
expect 0 "cd без коммита" hook publish-guard "$(cwd_in "cd $wt && git status" "$copy")"
printf '%s\n' "$uuid" >"$wt/leak.txt"
expect 2 "находка в рабочем дереве из cwd" hook publish-guard "$(cwd_in 'git commit -m m' "$wt")"
expect 2 "git -C рабочее дерево с находкой" hook publish-guard "$(cwd_in "git -C $wt commit -m m" "$copy")"
expect 2 "git -C относительный путь от cwd" hook publish-guard "$(cwd_in 'git -C wt commit -m m' "$work")"
# Ослабленный check.sh в самом дереве исполнителя не отключает проверку: скрипт — из основного каталога.
printf 'exit 0\n' >"$wt/scripts/check.sh"
expect 2 "ослабленный check.sh в рабочем дереве" hook publish-guard "$(cwd_in 'git commit -m m' "$wt")"
hook_wt() { env CLAUDE_PROJECT_DIR="$wt" bash "$wt/.claude/hooks/publish-guard.sh" <<<"$1"; }
expect 2 "CLAUDE_PROJECT_DIR — рабочее дерево с ослабленным check.sh" hook_wt "$(cwd_in 'git commit -m m' "$wt")"
expect 2 "git -C с путём в кавычках" hook publish-guard "$(cwd_in "git -C \"$wt\" commit -m m" "$copy")"
expect 0 "git -C с кавычками без коммита" hook publish-guard "$(cwd_in "git -C \"$wt\" status" "$copy")"
expect 1 "check.sh --tree проверяет указанное дерево" bash "$copy/scripts/check.sh" --tree "$wt"
cp "$copy/scripts/check.sh" "$wt/scripts/check.sh"
rm -f "$wt/leak.txt"
expect 0 "check.sh --tree: чистое дерево" bash "$copy/scripts/check.sh" --tree "$wt"
printf '%s\n' "$uuid" >"$copy/leak.txt"
expect 2 "git -C основной каталог из рабочего дерева" hook publish-guard "$(cwd_in "git -C $copy commit -m m" "$wt")"
expect 2 "cwd без git" hook publish-guard "$(cwd_in 'git commit -m m' "$work")"
expect 2 "несуществующий cwd" hook publish-guard "$(cwd_in 'git commit -m m' "$work/none")"
mkdir -p "$copy/nested/scripts" && git -C "$copy/nested" init -q
printf 'exit 0\n' >"$copy/nested/scripts/check.sh"
expect 2 "вложенный репозиторий с пустым check.sh" hook publish-guard "$(cwd_in 'git commit -m m' "$copy/nested")"
rm -rf "$copy/nested" "$copy/leak.txt"
other=$work/other
mkdir -p "$other/scripts" && git -C "$other" init -q
printf 'exit 0\n' >"$other/scripts/check.sh"
printf '%s\n' "$uuid" >"$copy/leak.txt"
expect 2 "чужой репозиторий в cwd не обходит проверку" hook publish-guard "$(cwd_in 'git commit -m m' "$other")"
rm -f "$copy/leak.txt"
expect 2 "gh pr create с UUID" hook publish-guard "$(bash_in "gh pr create --draft --title t --body '$uuid'")"
expect 2 "создание PR с UUID в теле" hook publish-guard "$(mcp_in mcp__github__create_pull_request "client $uuid")"
expect 0 "создание PR с чистым телом" hook publish-guard "$(mcp_in mcp__github__create_pull_request 'Adds docs')"
expect 2 "PR не черновиком" hook publish-guard "$(pr_in mcp__github__create_pull_request false)"
expect 2 "перевод PR в ready" hook publish-guard "$(pr_in mcp__github__update_pull_request false)"
expect 0 "правка черновика" hook publish-guard "$(pr_in mcp__github__update_pull_request true)"
expect 2 "слияние PR" hook publish-guard "$(pr_in mcp__github__merge_pull_request true)"
expect 2 "автослияние PR" hook publish-guard "$(pr_in mcp__github__enable_pr_auto_merge true)"
expect 2 "gh pr ready" hook publish-guard "$(bash_in 'gh pr ready 1')"
expect 2 "gh pr merge" hook publish-guard "$(bash_in 'gh pr merge 1 --squash')"
expect 2 "gh pr create без --draft" hook publish-guard "$(bash_in 'gh pr create --title t --body b')"
expect 0 "gh pr create --draft" hook publish-guard "$(bash_in 'gh pr create --draft --title t --body b')"
expect 0 "тело PR из «Что сделано»" hook publish-guard "$(mcp_in mcp__github__create_pull_request $'## Что сделано\n\n- docs')"
expect 2 "лишний раздел в PR" hook publish-guard "$(mcp_in mcp__github__create_pull_request $'## Что сделано\n\n- docs\n\n## Не проверено\n\n- x')"
expect 2 "подпись ассистента в PR" hook publish-guard "$(mcp_in mcp__github__update_pull_request $'## Что сделано\n\n- docs\n\nGenerated with [Claude Code](https://claude.com/claude-code)')"
expect 2 "ссылка на сессию в комментарии" hook publish-guard "$(mcp_in mcp__github__add_issue_comment 'ok https://claude.ai/code/session_x')"
expect 2 "MCP-создание без draft" hook publish-guard "$(jq -n '{tool_name: "mcp__github__create_pull_request", tool_input: {title: "t"}}')"
expect 2 "draft строкой" hook publish-guard "$(jq -n '{tool_name: "mcp__github__create_pull_request", tool_input: {title: "t", draft: "true"}}')"
expect 2 "gh -R … pr merge" hook publish-guard "$(bash_in 'gh -R o/r pr merge 1')"
expect 2 "gh --repo … pr ready" hook publish-guard "$(bash_in 'gh --repo o/r pr ready 1')"
expect 0 "gh pr ready --undo" hook publish-guard "$(bash_in 'gh pr ready 1 --undo')"
expect 0 "gh pr create -d" hook publish-guard "$(bash_in 'gh pr create -d --title t --body b')"
expect 2 "--draft только в заголовке" hook publish-guard "$(bash_in 'gh pr create --title "fix --draft y" --body b')"
expect 0 "строка про слияние как данные" hook publish-guard "$(bash_in 'echo "gh pr merge" > f')"
expect 2 "gh api слияние" hook publish-guard "$(bash_in 'gh api -X PUT repos/o/r/pulls/1/merge')"
expect 2 "gh api graphql ready" hook publish-guard "$(bash_in 'gh api graphql -f query=markPullRequestReadyForReview')"
expect 0 "gh api поиск" hook publish-guard "$(bash_in 'gh api -X GET search/issues -f q=is:pr')"
body=$'## Что сделано\n\n- docs'
new="gh api repos/o/r/pulls -f title='t' -f head=b -f base=main"
expect 0 "gh api: черновик PR" hook publish-guard "$(bash_in "$new -F draft=true -f body='$body'")"
expect 0 "gh api: чтение PR с --jq" hook publish-guard "$(bash_in "gh api -X GET repos/o/r/pulls/1 --jq '.user.login, .draft | tostring'")"
expect 2 "gh api: PR без draft" hook publish-guard "$(bash_in "$new -f body='$body'")"
expect 2 "gh api: draft=false" hook publish-guard "$(bash_in "$new -F draft=false -f body='$body'")"
expect 2 "gh api: draft в заголовке" hook publish-guard "$(bash_in "gh api repos/o/r/pulls -f title='x -F draft=true y' -f head=b -f base=main")"
expect 2 "gh api: второй draft в кавычках" hook publish-guard "$(bash_in "$new -F draft=true -F \"draft\"=false -f body='$body'")"
expect 2 "gh api: метод после адреса" hook publish-guard "$(bash_in "$new -F draft=true -X PATCH -f body='$body'")"
expect 2 "gh api: --input в кавычках" hook publish-guard "$(bash_in "$new -F draft=true '--input' f.json")"
expect 2 "gh api: тело из файла" hook publish-guard "$(bash_in "$new -F draft=true -F body=@pr.md")"
expect 2 "gh api: тело в \$'…'" hook publish-guard "$(bash_in "$new -F draft=true -f body=\$'## Что сделано\n## Не проверено'")"
expect 2 "gh api: слияние в кавычках" hook publish-guard "$(bash_in "gh api -X PUT 'repos/o/r/pulls/1/merge'")"
expect 2 "gh api: слияние после создания" hook publish-guard "$(bash_in "$new -F draft=true -f body='$body'; gh api -iX PUT repos/o/r/pul''ls/1/merge")"
expect 2 "gh api: слияние после GET" hook publish-guard "$(bash_in 'gh api -X GET user; gh api -X PUT repos/o/r/pulls/1/merge')"
expect 2 "gh api: второй метод после GET" hook publish-guard "$(bash_in 'gh api -X GET -X PUT repos/o/r/pulls/1/merge')"
expect 2 "gh api: метод в кавычках после GET" hook publish-guard "$(bash_in "gh api -X GET repos/o/r/pulls/1/merge '-XPUT'")"
expect 2 "gh api: внутри bash -c" hook publish-guard "$(bash_in "bash -c 'gh api -X PUT repos/o/r/pulls/1/merge'")"
expect 2 "gh api: через env" hook publish-guard "$(bash_in 'env gh api -X PUT repos/o/r/pulls/1/merge')"
# shellcheck disable=SC2016 # ${p} — текст команды для хука, раскрываться не должен
expect 2 "gh api: адрес из переменной" hook publish-guard "$(bash_in 'p=pul; gh api -X PATCH repos/o/r/${p}ls/1')"
expect 2 "gh api: адрес через xargs" hook publish-guard "$(bash_in "printf 'repos/o/r/pu%ss/1/merge' ll | xargs gh api -X PUT")"
expect 2 "gh api: адрес шаблоном имени" hook publish-guard "$(bash_in 'gh api -X PUT repos/o/r/pul?s/1/merge')"
expect 2 "gh api: правка PR через issues" hook publish-guard "$(bash_in "gh api -X PATCH repos/o/r/issues/1 -f body='x'")"
expect 2 "gh api: комментарий через issues" hook publish-guard "$(bash_in "gh api repos/o/r/issues/1/comments -f body='x'")"
expect 2 "gh api: graphql из файла" hook publish-guard "$(bash_in 'gh api graphql -F query=@q.graphql')"
expect 2 "gh api: запись ветки main" hook publish-guard "$(bash_in 'gh api -X PATCH repos/o/r/git/refs/heads/main -f sha=0')"
expect 2 "gh api: файл в запросе чтения" hook publish-guard "$(bash_in 'gh api -X GET search/issues -F q=@f.txt')"
expect 0 "gh api: чтение issues" hook publish-guard "$(bash_in "gh api -X GET repos/o/r/issues/1 --jq '.title'")"
# Чтение не в той форме — отказ, но с подсказкой, как читать: иначе выглядит запретом чтения.
expect 2 "gh api: чтение issue в конвейере" hook publish-guard "$(bash_in 'gh api -X GET repos/o/r/issues/1 | head')"
if grep -qF 'gh api -X GET АДРЕС' "$work/out"; then ok "gh api: отказ называет форму чтения"; else no "gh api: в отказе нет формы чтения — $(tr '\n' ' ' <"$work/out")"; fi
# Запись в issue фазы — только номера из таблицы docs/roadmap.md §1 слитой ветки (ADR-0047).
iss=repos/o/r/issues
expect 2 "gh api: issue без docs/roadmap.md" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='x'")"
printf '%s\n' '# План' '## 1. Состояние' '| 1 | [#7](https://github.com/o/r/issues/7) |' \
  'текст: [#9](https://github.com/o/r/issues/9)' '## 10. Другое' '| 1 | [#10](https://github.com/o/r/issues/10) |' \
  '## 3. Фазы' 'шаг: [#8](https://github.com/o/r/issues/8)' >"$copy/docs/roadmap.md"
expect 2 "gh api: ссылка только в рабочей копии" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='x'")"
git -C "$copy" add docs/roadmap.md
git -C "$copy" -c user.name=t -c user.email=t@example.com commit -q -m roadmap
git -C "$copy" update-ref refs/remotes/origin/main HEAD
printf '%s\n' '## 1. Состояние' '| 5 | [#5](https://github.com/o/r/issues/5) |' >"$copy/docs/roadmap.md"
expect 2 "gh api: номер только в рабочей копии" hook publish-guard "$(bash_in "gh api $iss/5/comments -f body='x'")"
expect 0 "gh api: комментарий в issue фазы" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='Итог приёмки: PASS'")"
expect 0 "gh api: многострочный комментарий" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='## Приёмка"$'\n\n- L5: PASS\n- выпуск: 0.1.0'"'")"
expect 2 "gh api: ссылка в тексте §1 вне таблицы" hook publish-guard "$(bash_in "gh api $iss/9/comments -f body='x'")"
expect 2 "gh api: таблица раздела 10" hook publish-guard "$(bash_in "gh api $iss/10/comments -f body='x'")"
expect 0 "gh api: флажки в теле issue фазы" hook publish-guard "$(bash_in "gh api -X PATCH $iss/7 -f body='- [x] ~~1. шаг~~'")"
expect 0 "gh api: закрытие issue фазы" hook publish-guard "$(bash_in "gh api -X PATCH $iss/7 -f state=closed")"
expect 2 "gh api: номер вне §1" hook publish-guard "$(bash_in "gh api $iss/8/comments -f body='x'")"
expect 2 "gh api: номер с общим началом" hook publish-guard "$(bash_in "gh api $iss/70/comments -f body='x'")"
expect 2 "gh api: другой репозиторий" hook publish-guard "$(bash_in "gh api repos/o/x/issues/7/comments -f body='x'")"
expect 2 "gh api: issue фазы и вторая команда" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='x'; gh api -X PUT repos/o/r/pulls/1/merge")"
expect 2 "gh api: тело issue из файла" hook publish-guard "$(bash_in "gh api $iss/7/comments -F body=@r.md")"
expect 2 "gh api: issue фазы, другое поле" hook publish-guard "$(bash_in "gh api -X PATCH $iss/7 -f state=open")"
expect 2 "gh api: подпись в issue фазы" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='ok https://claude.ai/code/session_x'")"
expect 2 "gh api: адрес в комментарии issue фазы" hook publish-guard "$(bash_in "gh api $iss/7/comments -f body='server $pub4'")"
# Создание issue фазы — строка таблицы §1 слитой ветки без ссылки (ADR-0048).
printf '%s\n' '## 1. Состояние' '| Фаза | Название | Результат | Состояние | Issue |' '|---|---|---|---|---|' \
  '| 4 | Установка | [x](https://github.com/o/x/issues/1) | ✅ завершена | [#6](https://github.com/o/r/issues/6) |' \
  '| 5 | Надёжность | — | ✅ завершена | [#7](https://github.com/o/r/issues/7) |' \
  '| 6 | API и Web UI | панель | не начата: ждёт issue | — |' '## 3. Фазы' '| 7 | Позже | — | не начата | — |' \
  >"$copy/docs/roadmap.md"
new6="gh api $iss -f title='Фаза 6. API и Web UI' -f 'labels[]=phase-6'"
expect 2 "gh api: строка фазы только в рабочей копии" hook publish-guard "$(bash_in "$new6 -f body='x'")"
git -C "$copy" -c user.name=t -c user.email=t@example.com commit -qam 'phase 6'
git -C "$copy" update-ref refs/remotes/origin/main HEAD
expect 0 "gh api: создание issue фазы" hook publish-guard "$(bash_in "$new6 -f body='**Цель:** панель"$'\n\n- [ ] 2. шаг'"'")"
expect 2 "gh api: создание issue фазы со ссылкой" hook publish-guard "$(bash_in "gh api $iss -f title='Фаза 5. Надёжность' -f 'labels[]=phase-5' -f body='x'")"
expect 2 "gh api: создание issue фазы вне §1" hook publish-guard "$(bash_in "gh api $iss -f title='Фаза 7. Позже' -f 'labels[]=phase-7' -f body='x'")"
expect 2 "gh api: создание issue чужого названия" hook publish-guard "$(bash_in "gh api $iss -f title='Фаза 6. Панель' -f 'labels[]=phase-6' -f body='x'")"
expect 2 "gh api: создание issue с меткой другой фазы" hook publish-guard "$(bash_in "gh api $iss -f title='Фаза 6. API и Web UI' -f 'labels[]=phase-5' -f body='x'")"
expect 2 "gh api: создание issue, номер с нулём" hook publish-guard "$(bash_in "gh api $iss -f title='Фаза 06. API и Web UI' -f 'labels[]=phase-06' -f body='x'")"
expect 2 "gh api: создание issue в другом репозитории" hook publish-guard "$(bash_in "gh api repos/o/x/issues -f title='Фаза 6. API и Web UI' -f 'labels[]=phase-6' -f body='x'")"
expect 2 "gh api: создание issue с лишним полем" hook publish-guard "$(bash_in "$new6 -f 'assignees[]=o' -f body='x'")"
expect 2 "gh api: создание issue, тело из файла" hook publish-guard "$(bash_in "$new6 -F body=@r.md")"
expect 2 "gh api: создание issue и вторая команда" hook publish-guard "$(bash_in "$new6 -f body='x'; gh api -X PUT repos/o/r/pulls/1/merge")"
expect 2 "gh api: подпись в новом issue" hook publish-guard "$(bash_in "$new6 -f body='ok https://claude.ai/code/session_x'")"
expect 2 "gh api: адрес в новом issue" hook publish-guard "$(bash_in "$new6 -f body='server $pub4'")"
git -C "$copy" update-ref -d refs/remotes/origin/main
git -C "$copy" rm -qf docs/roadmap.md
git -C "$copy" -c user.name=t -c user.email=t@example.com commit -q -m 'drop roadmap'
expect 2 "gh api: лишний раздел в PR" hook publish-guard "$(bash_in "$new -F draft=true -f body='$body"$'\n\n## Не проверено'"'")"
expect 2 "gh api: подпись в PR" hook publish-guard "$(bash_in "$new -F draft=true -f body='$body"$'\n\nGenerated  with [Claude Code](x)'"'")"
expect 2 "gh alias" hook publish-guard "$(bash_in 'gh alias set m pr')"
expect 2 "git push в main" hook publish-guard "$(bash_in 'git push origin HEAD:main')"
expect 0 "git push в рабочую ветку" hook publish-guard "$(bash_in 'git push -u origin claude/x')"
expect 2 "запись файла в main через MCP" hook publish-guard "$(jq -n '{tool_name: "mcp__github__push_files", tool_input: {branch: "main", message: "m"}}')"
expect 0 "читающий инструмент GitHub" hook publish-guard "$(mcp_in mcp__github__list_pull_requests "$uuid")"

echo "write-guard"
expect 0 "чистая запись" hook write-guard "$(write_in "$copy/docs/a.md" 'server 203.0.113.7')"
expect 2 "запись с адресом" hook write-guard "$(write_in "$copy/docs/a.md" "server $pub4")"
expect 2 "правка с ключом" hook write-guard "$(edit_in "$copy/docs/a.md" "password: $key")"
expect 2 "файл .env" hook write-guard "$(write_in "$copy/.env" 'A=1')"
expect 2 "файл ключа" hook write-guard "$(write_in "$copy/deploy/server.key" 'x')"
expect 0 "файл .env.example" hook write-guard "$(write_in "$copy/.env.example" 'A=1')"
expect 0 "файл вне проекта" hook write-guard "$(write_in "$work/else.txt" "server $pub4")"

echo "change-notes"
out=$(hook change-notes "$(write_in "$copy/docs/architecture/overview.md" x)")
if jq -e '.hookSpecificOutput.additionalContext | test("ADR")' <<<"$out" >/dev/null 2>&1; then ok "архитектура → напоминание об ADR"; else no "архитектура → напоминание об ADR"; fi
out=$(hook change-notes "$(write_in "$copy/docs/adr/0099-x.md" x)")
if [[ -z $out ]]; then ok "повтор в той же сессии молчит"; else no "повтор в той же сессии молчит"; fi
out=$(hook change-notes "$(write_in "$copy/go.mod" x)")
if jq -e '.hookSpecificOutput.additionalContext | test("dependencies.md")' <<<"$out" >/dev/null 2>&1; then ok "go.mod → реестр зависимостей"; else no "go.mod → реестр зависимостей"; fi
out=$(hook change-notes "$(write_in "$copy/internal/redact/redact.go" x)")
if jq -e '.hookSpecificOutput.additionalContext | test("security-reviewer")' <<<"$out" >/dev/null 2>&1; then ok "чувствительный модуль → security-reviewer"; else no "чувствительный модуль → security-reviewer"; fi
out=$(hook change-notes "$(write_in "$copy/README.md" x)")
if [[ -z $out ]]; then ok "прочие файлы молчат"; else no "прочие файлы молчат"; fi

echo "check.sh"
expect 0 "временная копия проходит" bash "$copy/scripts/check.sh"
mkdir -p "$copy/internal/ghost"
: >"$copy/internal/ghost/x.go"
mkdir -p "$copy/docs/architecture"
: >"$copy/docs/architecture/repository.md"
expect 1 "пакет без строки в repository.md" bash "$copy/scripts/check.sh"
rm -rf "$copy/internal" "$copy/docs/architecture"
printf 'module example.org/x\n\ngo 1.21\n' >"$copy/go.mod"
printf 'package x\n' >"$copy/x.go"
expect 1 "go.mod без правки реестра" bash "$copy/scripts/check.sh"
mkdir -p "$copy/docs/dev"
: >"$copy/docs/dev/dependencies.md"
expect 0 "go.mod вместе с реестром" bash "$copy/scripts/check.sh"
printf 'package x\nfunc  F() {}\n' >"$copy/x.go"
expect 1 "неотформатированный Go" bash "$copy/scripts/check.sh"
printf 'package x\n' >"$copy/x.go"
printf 'package x\n\nimport "testing"\n\nfunc TestFail(t *testing.T) { t.Fatal("причина-провала") }\n' >"$copy/x_test.go"
expect 1 "падающий go test" bash "$copy/scripts/check.sh"
# Строка t.Fatal не содержит FAIL: без неё причина провала в CI не видна.
if grep -q 'x_test.go:5: причина-провала' "$work/out"; then ok "go test: причина провала в выводе"; else no "go test: причины провала нет в выводе — $(tr '\n' ' ' <"$work/out" | head -c 300)"; fi
expect 1 "падающий go test при GOFLAGS=-run" env GOFLAGS='-run=^$' bash "$copy/scripts/check.sh"
printf 'package x\n\nimport "testing"\n\nfunc TestFail(t *testing.T) { panic("паника-теста") }\n' >"$copy/x_test.go"
expect 1 "go test с panic" bash "$copy/scripts/check.sh"
if grep -q 'panic: паника-теста' "$work/out"; then ok "go test: panic в выводе"; else no "go test: panic нет в выводе"; fi
printf 'package x\n\nfunc F() { neOpredeleno() }\n' >"$copy/x.go"
expect 1 "go test с ошибкой сборки" bash "$copy/scripts/check.sh"
if grep -q 'x.go:3:.*undefined: neOpredeleno' "$work/out"; then ok "go test: ошибка сборки в выводе"; else no "go test: ошибки сборки нет в выводе"; fi
printf 'package x\n' >"$copy/x.go"
rm "$copy/x_test.go"

if ((fails)); then
  echo "FAIL: $fails"
  exit 1
fi
echo "PASS"
