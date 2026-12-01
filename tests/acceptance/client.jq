# Конфигурация клиента приёмки L5 (docs/testing.md §7) из /etc/xm/state.json: HTTP-прокси на
# сокете Unix 0600 → VLESS к серверу, как у самопроверки (ADR-0032): ни порта, ни слушателя для
# чужих процессов. Исходящий — тот же, что строит xm (internal/config RenderClient, пресет
# reality-xhttp); расхождение ловит internal/config/l5client_test.go.
# Аргументы: --rawfile id ФАЙЛ_С_UUID --arg fam 4|6 --arg sock ПУТЬ_СОКЕТА. UUID — из файла, адрес —
# из состояния: секреты не попадают в аргументы процесса (docs/security/secrets.md §2).
# Ошибки — без значений из состояния: их текст попадает на экран.
if (.inbounds | length) != 1 or .inbounds[0].preset != "reality-xhttp" then
  error("l5: клиент умеет только один входящий с пресетом reality-xhttp")
else . end
| .inbounds[0] as $in
| (.server.addresses["ipv" + $fam] // "") as $host
| if $host == "" then error("l5: у сервера нет адреса семейства IPv" + $fam) else . end
| {
    log: {loglevel: "none"},
    inbounds: [{tag: "in-l5", listen: ($sock + ",0600"), protocol: "http", settings: {}}],
    outbounds: [{
      tag: "proxy",
      protocol: "vless",
      settings: {vnext: [{address: $host, port: .server.port, users: [{id: ($id | rtrimstr("\n")), encryption: "none", flow: ""}]}]},
      streamSettings: {
        network: "xhttp",
        security: "reality",
        realitySettings: {
          serverName: $in.reality.server_names[0],
          fingerprint: "chrome",
          publicKey: $in.reality.public_key,
          shortId: $in.reality.short_ids[0]
        },
        xhttpSettings: {path: ($in.params.path // "/"), mode: "auto"}
      }
    }]
  }
