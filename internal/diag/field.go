package diag

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"

	"github.com/grokki91/xray_core/internal/store"
)

// Полевой замер из сети клиента (ADR-0056): xm печатает строки curl, владелец запускает их на
// своём устройстве и получает строку XM-FIELD из одних счётчиков.

// Оболочки строк замера.
const (
	ShellPowerShell = "powershell" // Windows: curl.exe из поставки ОС
	ShellPOSIX      = "sh"         // Linux и macOS: bash или zsh
)

// ErrFieldState — в состоянии нет данных для замера или они не годятся для строки оболочки.
var ErrFieldState = errors.New("diag: состояние не годится для полевого замера")

// FieldCommand — строка замера для одного адреса сервера и одной оболочки. Содержит адрес и SNI
// цели (S2): только на экран по команде владельца, не в журнал и отчёт.
type FieldCommand struct {
	Family string // ipv4 | ipv6
	Shell  string
	Line   string
}

// Шаблоны -w: только счётчики, без адресов, имён и текста ошибки.
const (
	fieldCounters = "tcp=%{time_connect} tls=%{time_appconnect} bytes=%{size_download} time=%{time_total} exit=%{exitcode}"
	fieldVia      = "via " + fieldCounters
	fieldDirect   = "direct " + fieldCounters
	// fieldCurl — одна серия: без параллельных соединений, переадресации только https и не
	// больше трёх (цель переадресует на своё же имя — ADR-0040).
	fieldCurl = "-L --max-redirs 3 --proto-redir =https --connect-timeout 10 --max-time 30"
)

// fieldHost — имя DNS из букв, цифр, дефисов и точек: ничего, что оболочка истолкует.
var fieldHost = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// FieldCommands — строки замера на каждый IP-адрес сервера (IPv4, затем IPv6) для PowerShell и
// для POSIX-оболочки. Домен сервера не используется: замер идёт по адресу.
func FieldCommands(st store.State) ([]FieldCommand, error) {
	if len(st.Inbounds) == 0 || len(st.Inbounds[0].Reality.ServerNames) == 0 {
		return nil, fmt.Errorf("%w: нет SNI цели REALITY", ErrFieldState)
	}
	sni := st.Inbounds[0].Reality.ServerNames[0]
	if len(sni) > 253 || !fieldHost.MatchString(sni) {
		return nil, fmt.Errorf("%w: SNI цели не имя DNS", ErrFieldState)
	}
	if st.Server.Port < 1 || st.Server.Port > 65535 {
		return nil, fmt.Errorf("%w: порт вне 1–65535", ErrFieldState)
	}
	var out []FieldCommand
	for _, a := range []struct{ family, value string }{{"ipv4", st.Server.Addresses.IPv4}, {"ipv6", st.Server.Addresses.IPv6}} {
		if a.value == "" {
			continue
		}
		ip, err := netip.ParseAddr(a.value)
		if err != nil || ip.Zone() != "" || ip.Is4() != (a.family == "ipv4") || ip.Is4In6() {
			return nil, fmt.Errorf("%w: адрес %s не годится", ErrFieldState, a.family)
		}
		host := ip.String()
		if ip.Is6() {
			host = "[" + host + "]"
		}
		connect := fmt.Sprintf("--connect-to '%s:443:%s:%s'", sni, host, strconv.Itoa(st.Server.Port))
		url := "'https://" + sni + "/'"
		for _, sh := range []struct{ name, curl, null, wrap string }{
			{ShellPowerShell, "curl.exe", "NUL", "Write-Output"},
			{ShellPOSIX, "curl", "/dev/null", "echo"},
		} {
			base := sh.curl + " -s -o " + sh.null + " " + fieldCurl + " "
			via := "$(" + base + connect + " -w '" + fieldVia + "' " + url + ")"
			direct := "$(" + base + "-w '" + fieldDirect + "' " + url + ")"
			out = append(out, FieldCommand{Family: a.family, Shell: sh.name,
				Line: sh.wrap + ` "XM-FIELD 1 ` + a.family + " " + via + " " + direct + `"`})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: у сервера нет IP-адреса", ErrFieldState)
	}
	return out, nil
}
