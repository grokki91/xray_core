# Конфигурация клиента приёмки L5 (docs/testing.md §7) из /etc/xm/state.json: SOCKS на петле →
# VLESS к серверу. Исходящий — тот же, что строит самопроверка xm (internal/config RenderClient,
# пресет reality-xhttp); расхождение ловит internal/config/l5client_test.go.
# Аргументы: --arg id UUID_ПРОФИЛЯ --arg host АДРЕС_СЕРВЕРА --argjson socks ПОРТ_НА_127.0.0.1.
# Ошибки — без значений из состояния: их текст попадает на экран.
if (.inbounds | length) != 1 or .inbounds[0].preset != "reality-xhttp" then
  error("l5: клиент умеет только один входящий с пресетом reality-xhttp")
else . end
| .inbounds[0] as $in
| {
    log: {loglevel: "none"},
    inbounds: [{listen: "127.0.0.1", port: $socks, protocol: "socks", settings: {udp: false}}],
    outbounds: [{
      tag: "proxy",
      protocol: "vless",
      settings: {vnext: [{address: $host, port: .server.port, users: [{id: $id, encryption: "none", flow: ""}]}]},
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
