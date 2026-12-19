package diag

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/store"
)

// fieldState — фиктивная установка: адреса из документационных диапазонов (secrets.md §4).
func fieldState(port int) store.State {
	return store.State{
		Server: store.Server{Port: port, Addresses: store.Addresses{
			IPv4: "203.0.113.10", IPv6: "2001:db8::10", Domain: "vpn.example.com",
		}},
		Inbounds: []store.Inbound{{Reality: store.Reality{
			Target: "target.example.org:443", ServerNames: []string{"target.example.org"},
		}}},
	}
}

func TestFieldCommands(t *testing.T) {
	cmds, err := FieldCommands(fieldState(8443))
	if err != nil {
		t.Fatal(err)
	}
	type key struct{ family, shell string }
	got := map[key]string{}
	for _, c := range cmds {
		got[key{c.Family, c.Shell}] = c.Line
	}
	want := map[key]string{
		{"ipv4", ShellPOSIX}: `echo "XM-FIELD 1 ipv4 ` +
			`$(curl -s -o /dev/null -L --max-redirs 3 --proto-redir =https --connect-timeout 10 --max-time 30 ` +
			`--connect-to 'target.example.org:443:203.0.113.10:8443' -w '` + fieldVia + `' 'https://target.example.org/') ` +
			`$(curl -s -o /dev/null -L --max-redirs 3 --proto-redir =https --connect-timeout 10 --max-time 30 ` +
			`-w '` + fieldDirect + `' 'https://target.example.org/')"`,
		{"ipv6", ShellPowerShell}: `Write-Output "XM-FIELD 1 ipv6 ` +
			`$(curl.exe -s -o NUL -L --max-redirs 3 --proto-redir =https --connect-timeout 10 --max-time 30 ` +
			`--connect-to 'target.example.org:443:[2001:db8::10]:8443' -w '` + fieldVia + `' 'https://target.example.org/') ` +
			`$(curl.exe -s -o NUL -L --max-redirs 3 --proto-redir =https --connect-timeout 10 --max-time 30 ` +
			`-w '` + fieldDirect + `' 'https://target.example.org/')"`,
	}
	if len(cmds) != 4 {
		t.Fatalf("строк %d, нужно 4 (две ОС × два адреса): %v", len(cmds), cmds)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%v:\n got %s\nwant %s", k, got[k], w)
		}
	}
	// Строка XM-FIELD — только счётчики: в шаблоне -w нет переменных с адресом, именем или
	// текстом ошибки (remote_ip, url, errormsg…), а curl молчит об ошибках (-s без -S).
	allowed := regexp.MustCompile(`%\{(time_connect|time_appconnect|size_download|time_total|exitcode)\}`)
	for _, w := range []string{fieldVia, fieldDirect} {
		if rest := allowed.ReplaceAllString(w, ""); strings.Contains(rest, "%") {
			t.Errorf("в шаблоне -w лишняя переменная: %q", w)
		}
	}
	for _, c := range cmds {
		if strings.Contains(c.Line, " -S") || strings.Contains(c.Line, "vpn.example.com") {
			t.Errorf("строка выводит ошибку curl или домен сервера: %s", c.Line)
		}
	}
}

func TestFieldCommandsOnlyKnownAddresses(t *testing.T) {
	st := fieldState(443)
	st.Server.Addresses.IPv6 = ""
	cmds, err := FieldCommands(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 2 || cmds[0].Family != "ipv4" || cmds[1].Family != "ipv4" {
		t.Fatalf("без IPv6 нужны только строки IPv4: %v", cmds)
	}
	if !strings.Contains(cmds[0].Line, "'target.example.org:443:203.0.113.10:443'") {
		t.Errorf("порт 443: %s", cmds[0].Line)
	}
}

// Значения из состояния встраиваются в строку оболочки: всё, что не адрес, имя или порт,
// отвергается до печати (policy.md: ввод проверяется до использования).
func TestFieldCommandsRejectsBadState(t *testing.T) {
	cases := map[string]func(*store.State){
		"нет IP":          func(s *store.State) { s.Server.Addresses.IPv4, s.Server.Addresses.IPv6 = "", "" },
		"IPv4 не адрес":   func(s *store.State) { s.Server.Addresses.IPv4 = "203.0.113.10'; rm -rf ~; '" },
		"IPv6 в поле v4":  func(s *store.State) { s.Server.Addresses.IPv4 = "2001:db8::1" },
		"IPv6 с зоной":    func(s *store.State) { s.Server.Addresses.IPv6 = "fe80::1%eth0" },
		"SNI с кавычкой":  func(s *store.State) { s.Inbounds[0].Reality.ServerNames[0] = "a.example'.org" },
		"SNI с $":         func(s *store.State) { s.Inbounds[0].Reality.ServerNames[0] = "$(id).example.org" },
		"нет SNI":         func(s *store.State) { s.Inbounds[0].Reality.ServerNames = nil },
		"нет входящего":   func(s *store.State) { s.Inbounds = nil },
		"порт вне границ": func(s *store.State) { s.Server.Port = 70000 },
	}
	for name, edit := range cases {
		st := fieldState(443)
		edit(&st)
		if _, err := FieldCommands(st); !errors.Is(err, ErrFieldState) {
			t.Errorf("%s: нужна ErrFieldState, получено %v", name, err)
		}
	}
}
