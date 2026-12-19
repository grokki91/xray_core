package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/grokki91/xray_core/internal/app"
)

// runField печатает строки полевого замера (ADR-0056). Они несут адрес сервера и SNI цели —
// только stdout, без --json: документ ушёл бы в файлы и программы, а строки нужны человеку.
func runField(e Env, _ *flag.FlagSet, _ []string, _ bool) int {
	cmds, err := e.App.Field(e.Ctx)
	if err != nil {
		return fail(e, false, err)
	}
	title := map[string]string{app.ShellPowerShell: "Windows (PowerShell)", app.ShellPOSIX: "Linux и macOS (терминал)"}
	var b strings.Builder
	b.WriteString("Полевой замер из сети клиента. Запустите строку на устройстве в проверяемой сети\n" +
		"(Wi-Fi дома, мобильный интернет) с выключенным VPN. Замер занимает до минуты.\n" +
		"Строки содержат адрес сервера: не публикуйте их. Итог — одна строка XM-FIELD\n" +
		"из чисел без адресов и имён; её можно записать и переслать.\n")
	for _, c := range cmds {
		fmt.Fprintf(&b, "\n%s, %s:\n%s\n", title[c.Shell], c.Family, c.Line)
	}
	b.WriteString("\nЧитать итог: via — через сервер, direct — напрямую к цели; bytes — получено байт, exit — код curl\n" +
		"(0 — успех, 28 — истёк срок). via остановился раньше direct — наблюдение, не доказательство\n" +
		"фильтрации: это может быть сеть, хостинг или отпечаток TLS самого curl.\n")
	fmt.Fprint(e.Stdout, b.String())
	return exitOK
}
