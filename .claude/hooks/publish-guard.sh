#!/usr/bin/env bash
# PreToolUse (Bash и инструменты GitHub): всё, что публикует данные, — git commit, git push,
# gh pr|issue|release, создание и правка PR, комментарии, запись файлов через GitHub — проходит
# только при зелёном scripts/check.sh; текст вызова (сообщение коммита, тело PR) сканируется на
# чувствительные данные. PR создаётся только черновиком; перевод в ready и слияние — только
# владелец (ADR-0018). Создание и запись в issue через gh api — только фаз из docs/roadmap.md §1
# (ADR-0047, ADR-0048).
# Отказ — код 2, причины в stderr. Без jq публикация не пропускается.
input=$(cat)
grep -qE 'git|gh[[:space:]]|mcp__github__' <<<"$input" || exit 0
command -v jq >/dev/null 2>&1 || {
  echo "publish-guard: нужен jq — без него проверка публикации невозможна" >&2
  exit 2
}
root=${CLAUDE_PROJECT_DIR:-$(cd "${BASH_SOURCE[0]%/*}/../.." && pwd)}
# Исполнитель оркестратора коммитит в своём рабочем дереве: проверяется дерево из `git -C ПУТЬ`
# (относительный — от cwd) или из cwd, если это рабочее дерево того же репозитория (общий
# каталог git совпадает); чужой репозиторий корень не подменяет.
common() { git -C "$1" rev-parse --path-format=absolute --git-common-dir 2>/dev/null; }
dir=$(jq -r '.cwd // empty' <<<"$input")
cmd_raw=$(jq -r '.tool_input.command // empty' <<<"$input")
q_re='git[[:space:]]+-C[[:space:]]+["'"'"']'
if [[ $cmd_raw =~ $q_re && $cmd_raw =~ (commit|push)([[:space:]]|$) ]]; then
  echo "publish-guard: путь в git -C — без кавычек: дерево коммита иначе не определить" >&2
  exit 2
fi
c_re='git[[:space:]]+-C[[:space:]]+([^[:space:]]+)[[:space:]]+(commit|push)([[:space:]]|$)'
if [[ $cmd_raw =~ $c_re ]]; then
  [[ ${BASH_REMATCH[1]} == /* || -z $dir ]] && dir=${BASH_REMATCH[1]} || dir=$dir/${BASH_REMATCH[1]}
fi
# Скрипты проверки — из основного рабочего дерева: CLAUDE_PROJECT_DIR исполнителя указывает на его
# собственное дерево, где check.sh можно подменить.
main=$(git -C "$root" worktree list --porcelain 2>/dev/null | sed -n '1s/^worktree //p')
[[ -n $main && -f $main/scripts/check.sh ]] || {
  echo "publish-guard: не найдено основное рабочее дерево со scripts/check.sh" >&2
  exit 2
}
root_common=$(common "$root")
if [[ -n $dir && -n $root_common ]] && top=$(git -C "$dir" rev-parse --show-toplevel 2>/dev/null) &&
  [[ $(common "$top") == "$root_common" ]]; then
  root=$top
fi
tool=$(jq -r '.tool_name // empty' <<<"$input")
owner_only() {
  echo "publish-guard: $1 — только владелец; агент создаёт PR черновиком (ADR-0018)" >&2
  exit 2
}
draft_is() { jq -e --argjson v "$1" '.tool_input.draft == $v' <<<"$input" >/dev/null; }
# gh api и PR. Команда целиком совпадает с одной из четырёх форм, иначе отказ (ADR-0018, ADR-0047,
# ADR-0048):
# - создание черновика — строго такая строка; заголовок и тело — литералы в одинарных кавычках
#   (внутри нет `'`, поэтому из них не выйти), draft=true стоит на своём месте;
# - чтение — один вызов `gh api -X GET …` без управляющих символов оболочки вне кавычек и без
#   второго метода или --input;
# - запись в issue фазы — комментарий, тело или закрытие строго такой строкой; номер — из ссылки
#   в строке таблицы docs/roadmap.md §1 слитой ветки origin/main, не рабочей копии: путь
#   /issues/N общий у issue и PR, иначе комментарий или правка PR прошли бы мимо ADR-0018;
# - создание issue фазы — строго такой строкой: заголовок «Фаза N. Название» и метка phase-N
#   совпадают со строкой таблицы §1 слитой ветки, где вместо ссылки на issue стоит «—».
api_pr_create() {
  local re="^gh api repos/[A-Za-z0-9._-]+/[A-Za-z0-9._-]+/pulls -f title='[^']*' -f head=[A-Za-z0-9._/-]+ -f base=[A-Za-z0-9._/-]+ -F draft=true -f body='([^']*)'$"
  [[ $1 =~ $re ]] || return 1
  local body=${BASH_REMATCH[1]}
  grep -qiE 'Generated[[:space:]]+(with|by)[[:space:]]+\[?Claude|claude\.ai/code' <<<"$body" && return 1
  ! grep -E '^#' <<<"$body" | grep -qvxF '## Что сделано'
}
api_pr_get() {
  local bare ctl=$'[;&|<>()`$\\\\"\n]' meth='(^|[^[:alnum:]_-])-[[:alpha:]]*X|--method|--input'
  bare=$(sed -E "s/'[^']*'//g" <<<"$1")
  [[ $bare == "gh api -X GET "* && ! $bare =~ $ctl ]] || return 1
  # Второй метод ищется и в кавычках: '-XPUT' в кавычках — тот же аргумент для gh.
  ! [[ ${1#gh api -X GET } =~ $meth || $1 =~ =@ ]]
}
api_issue_write() {
  local o='[A-Za-z0-9._-]+' body url
  local re_c="^gh api repos/($o)/($o)/issues/([0-9]+)/comments -f body='([^']*)'$"
  local re_b="^gh api -X PATCH repos/($o)/($o)/issues/([0-9]+) -f body='([^']*)'$"
  local re_s="^gh api -X PATCH repos/($o)/($o)/issues/([0-9]+) -f state=closed$"
  [[ $1 =~ $re_c || $1 =~ $re_b || $1 =~ $re_s ]] || return 1
  body=${BASH_REMATCH[4]}
  url="(https://github.com/${BASH_REMATCH[1]}/${BASH_REMATCH[2]}/issues/${BASH_REMATCH[3]})"
  grep -qiE 'Generated[[:space:]]+(with|by)[[:space:]]+\[?Claude|claude\.ai/code' <<<"$body" && return 1
  git -C "$main" show origin/main:docs/roadmap.md 2>/dev/null |
    awk '/^## /{s=/^## 1\./} s && /^\|/' | grep -qF -- "$url"
}
api_issue_create() {
  local o='[A-Za-z0-9._-]+' d='[1-9][0-9]*'
  local re="^gh api repos/($o)/($o)/issues -f title='Фаза ($d)\. ([^']+)' -f 'labels\[\]=phase-($d)' -f body='([^']*)'$"
  [[ $1 =~ $re && ${BASH_REMATCH[3]} == "${BASH_REMATCH[5]}" ]] || return 1
  local repo="https://github.com/${BASH_REMATCH[1]}/${BASH_REMATCH[2]}/issues/"
  local n=${BASH_REMATCH[3]} name=${BASH_REMATCH[4]} body=${BASH_REMATCH[6]}
  grep -qiE 'Generated[[:space:]]+(with|by)[[:space:]]+\[?Claude|claude\.ai/code' <<<"$body" && return 1
  # Репозиторий — тот, на issue которого уже ссылается колонка «Issue»; строка фазы — с «—» в ней.
  # Ячейки сравниваются как строки: «6» и «06» — разные номера.
  git -C "$main" show origin/main:docs/roadmap.md 2>/dev/null | awk '/^## /{s=/^## 1\./} s && /^\|/' |
    N=$n NAME=$name REPO=$repo awk -F'|' '{ for (i = 2; i < NF; i++) gsub(/^ +| +$/, "", $i) }
      index($(NF - 1), ENVIRON["REPO"]) { r = 1 }
      $2 "" == ENVIRON["N"] && $3 "" == ENVIRON["NAME"] && $(NF - 1) == "—" { f = 1 } END { exit !(f && r) }'
}
api_pr=
case $tool in
  mcp__github__merge_pull_request | mcp__github__enable_pr_auto_merge) owner_only "слияние PR" ;;
  mcp__github__create_pull_request) draft_is true || owner_only "PR не черновиком" ;;
  mcp__github__update_pull_request) draft_is false && owner_only "перевод PR в ready" ;;
esac
# Тело PR и комментарии — только «## Что сделано» тезисами, без подписи ассистента (ADR-0018).
case $tool in
  mcp__github__create_pull_request | mcp__github__update_pull_request | mcp__github__add_issue_comment | \
    mcp__github__add_reply_to_pull_request_comment | mcp__github__add_comment_to_pending_review)
    body=$(jq -r '.tool_input.body // empty' <<<"$input")
    if grep -qiE 'Generated (with|by) \[?Claude|claude\.ai/code' <<<"$body" ||
      grep -E '^#' <<<"$body" | grep -qvxF '## Что сделано'; then
      echo "publish-guard: в PR только «## Что сделано» тезисами, без подписи и ссылки на сессию (ADR-0018)" >&2
      exit 2
    fi
    ;;
  mcp__github__push_files | mcp__github__create_or_update_file | mcp__github__delete_file)
    jq -e '.tool_input.branch == "main"' <<<"$input" >/dev/null && owner_only "запись в main"
    ;;
  Bash)
    # Строки в кавычках — данные (заголовок, тело, текст для echo), а не аргументы gh и git.
    cmd=$(jq -r '.tool_input.command // empty' <<<"$input" | sed -E "s/'[^']*'//g; s/\"[^\"]*\"//g")
    gh='(^|[;&|(][[:space:]]*)gh([[:space:]]+-[^[:space:]]+([[:space:]]+[^-[:space:]][^[:space:]]*)?)*[[:space:]]+'
    [[ $cmd =~ ${gh}pr[[:space:]]+merge([[:space:]]|$) ]] && owner_only "слияние PR"
    [[ $cmd =~ ${gh}pr[[:space:]]+ready([[:space:]]|$) && ! $cmd =~ [[:space:]]--undo([[:space:]]|$) ]] &&
      owner_only "перевод PR в ready"
    [[ $cmd =~ ${gh}pr[[:space:]]+create([[:space:]]|$) && ! $cmd =~ [[:space:]](--draft|-d)([[:space:]]|$) ]] &&
      owner_only "PR не черновиком"
    # Любое упоминание gh рядом с pulls/PullRequest — в начале, после env, в bash -c, по пути —
    # проверяется по белому списку; кавычки и склейка имени (pul''ls) не прячут адрес.
    gh_any='(^|[^[:alnum:]_.-])gh([^[:alnum:]_.-]|$)'
    # Подстановка ($, `, \) вне кавычек собирает адрес на лету — такой вызов gh тоже по списку.
    hidden=$(sed -E "s/'[^']*'//g" <<<"$cmd_raw")
    # Шаблоны имён (? * [ {) и xargs тоже собирают адрес; issues — правка и комментарии PR,
    # graphql — мутации, merges и git/refs — запись в ветки.
    subst='[$`\\?*[{]|xargs'
    words='pulls|PullRequest|issues|graphql|merges|git/refs|contents/'
    if [[ ($cmd_raw =~ $gh_any || $cmd =~ $gh_any) &&
      ($cmd_raw =~ $words || $cmd =~ $words || $hidden =~ $subst) ]]; then
      if api_pr_create "$cmd_raw" || api_issue_write "$cmd_raw" || api_issue_create "$cmd_raw"; then
        api_pr=1
      elif ! api_pr_get "$cmd_raw"; then
        # Отказ называет обе разрешённые формы: чтение не в той форме иначе выглядит запретом.
        printf '%s\n' "publish-guard: gh api к PR и issue — только в одной из форм (ADR-0018, ADR-0047, ADR-0048):" \
          "- чтение — отдельный вызов «gh api -X GET АДРЕС [--jq '…']»: без ; | && > и подстановок вне кавычек;" \
          "- запись — черновик PR или создание и запись в issue фазы из docs/roadmap.md §1 строкой по форме из" \
          "  publish-guard.sh, без --jq и перенаправлений; остальное — только владелец." >&2
        exit 2
      fi
    fi
    [[ $cmd =~ ${gh}alias[[:space:]] ]] && owner_only "gh alias"
    # Переход в команде меняет дерево коммита незаметно для хука: дерево задаётся `git -C ПУТЬ`.
    cd_re='(^|[;&|(][[:space:]]*)(cd|pushd)([[:space:]]|$)'
    git_re='git([[:space:]]+-C[[:space:]]+[^[:space:]]+)?[[:space:]]+(commit|push)([[:space:]]|$)'
    if [[ $cmd =~ $cd_re && $cmd =~ $git_re ]]; then
      echo "publish-guard: cd вместе с git commit|push не проверяется — используй git -C ПУТЬ" >&2
      exit 2
    fi
    [[ $cmd =~ git([[:space:]]+-C[[:space:]]+[^[:space:]]+)?[[:space:]]+push[[:space:]].*([[:space:]]|:)main([[:space:]]|$) ]] &&
      owner_only "push в main"
    ;;
esac
case $tool in
  Bash)
    text=$(jq -r '.tool_input.command // empty' <<<"$input")
    re='(^|[^[:alnum:]_.-])(git([[:space:]]+-C[[:space:]]+[^[:space:]]+)?[[:space:]]+(commit|push)|gh[[:space:]]+(pr|issue|release)[[:space:]]+(create|edit|comment))([[:space:]]|$)'
    [[ $text =~ $re || -n $api_pr ]] || exit 0
    ;;
  mcp__github__create_* | mcp__github__update_* | mcp__github__push_files | mcp__github__add_* | \
    mcp__github__issue_write | mcp__github__sub_issue_write | mcp__github__pull_request_review_write)
    text=$(jq -r '[.tool_input | .. | strings] | join("\n")' <<<"$input")
    ;;
  *) exit 0 ;;
esac
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
# Локальные пути /tmp/… и /root/… несут идентификатор сессии, а не данные установки.
printf '%s\n' "$text" | sed -E "s#/(tmp|root)/[^[:space:]'\"]*##g" >"$tmp"
out=$(bash "$main/scripts/check.sh" --tree "$root" "$tmp" 2>&1) && exit 0
printf '%s\n' "Публикация остановлена: scripts/check.sh не прошёл — исправь и повтори." "$out" >&2
exit 2
