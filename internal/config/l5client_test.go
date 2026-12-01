package config

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/grokki91/xray_core/internal/store"
)

// l5Client — вывод tests/acceptance/client.jq на состоянии st; UUID — через файл, как в скрипте.
func l5Client(t *testing.T, st store.State, fam string) ([]byte, error) {
	t.Helper()
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal("нет jq: он нужен scripts/check.sh и приёмке L5")
	}
	dir := t.TempDir()
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "id"), []byte(idPhone+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return exec.CommandContext(ctx(t), jq, "-f", "../../tests/acceptance/client.jq",
		"--rawfile", "id", filepath.Join(dir, "id"), "--arg", "fam", fam, "--arg", "sock", "/run/l5/c.sock",
		filepath.Join(dir, "state.json")).Output()
}

// Клиент приёмки L5 (tests/acceptance/client.jq) повторяет исходящий самопроверки на jq: меняется
// пресет — падает этот тест, а не приёмка на VPS (docs/testing.md §7).
func TestL5ClientMatchesSelftestOutbound(t *testing.T) {
	st := clientState()
	for fam, addr := range map[string]string{"4": st.Server.Addresses.IPv4, "6": st.Server.Addresses.IPv6} {
		want := st
		want.Server.Addresses = store.Addresses{IPv4: addr} // RenderClient берёт первый адрес
		r, err := New(nil).RenderClient(want, idPhone, "/run/xm/selftest.sock")
		if err != nil {
			t.Fatal(err)
		}
		out, err := l5Client(t, st, fam)
		if err != nil {
			t.Fatalf("IPv%s: jq: %v", fam, err)
		}
		var xm, l5 struct {
			Outbounds []any `json:"outbounds"`
			Inbounds  []struct {
				Listen   string `json:"listen"`
				Protocol string `json:"protocol"`
			} `json:"inbounds"`
		}
		if err := json.Unmarshal(r.Data, &xm); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &l5); err != nil {
			t.Fatalf("вывод jq не JSON: %v", err)
		}
		if !reflect.DeepEqual(l5.Outbounds, xm.Outbounds) {
			t.Fatalf("IPv%s: исходящий клиента L5 расходится с самопроверкой:\nL5: %v\nxm: %v", fam, l5.Outbounds, xm.Outbounds)
		}
		// Входящий — как у самопроверки: HTTP на сокете 0600, без порта (ADR-0032).
		if len(l5.Inbounds) != 1 || l5.Inbounds[0].Listen != "/run/l5/c.sock,0600" || l5.Inbounds[0].Protocol != "http" {
			t.Fatalf("входящий клиента L5 — только HTTP на сокете 0600: %+v", l5.Inbounds)
		}
	}
}

func TestL5ClientRejects(t *testing.T) {
	other := clientState()
	other.Inbounds[0].Preset = "other"
	noV6 := clientState()
	noV6.Server.Addresses.IPv6 = ""
	for name, c := range map[string]struct {
		st  store.State
		fam string
	}{"чужой пресет": {other, "4"}, "нет адреса семейства": {noV6, "6"}} {
		if _, err := l5Client(t, c.st, c.fam); err == nil {
			t.Fatalf("%s: нужна ошибка jq, а не конфигурация", name)
		}
	}
}
