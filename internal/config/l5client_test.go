package config

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// Клиент приёмки L5 (tests/acceptance/client.jq) повторяет исходящий самопроверки на bash и jq:
// меняется пресет — этот тест падает, а не приёмка на VPS (docs/testing.md §7).
func TestL5ClientMatchesSelftestOutbound(t *testing.T) {
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal("нет jq: он нужен scripts/check.sh и приёмке L5")
	}
	st := clientState()
	r, err := New(nil).RenderClient(st, idPhone, "/run/xm/selftest.sock")
	if err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(t.TempDir(), "state.json")
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx(t), jq, "-f", "../../tests/acceptance/client.jq",
		"--arg", "id", idPhone, "--arg", "host", st.Server.Addresses.IPv4, "--argjson", "socks", "1080",
		stateFile).Output()
	if err != nil {
		t.Fatalf("jq: %v", err)
	}
	var want, got struct {
		Outbounds []any `json:"outbounds"`
		Inbounds  []struct {
			Listen   string `json:"listen"`
			Protocol string `json:"protocol"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(r.Data, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("вывод jq не JSON: %v", err)
	}
	if !reflect.DeepEqual(got.Outbounds, want.Outbounds) {
		t.Fatalf("исходящий клиента L5 расходится с самопроверкой:\nL5:   %v\nxm:   %v", got.Outbounds, want.Outbounds)
	}
	if len(got.Inbounds) != 1 || got.Inbounds[0].Listen != "127.0.0.1" || got.Inbounds[0].Protocol != "socks" {
		t.Fatalf("входящий клиента L5 — только SOCKS на 127.0.0.1: %+v", got.Inbounds)
	}

	st.Inbounds[0].Preset = "other"
	raw, _ = json.Marshal(st)
	if err := os.WriteFile(stateFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := exec.CommandContext(ctx(t), jq, "-f", "../../tests/acceptance/client.jq",
		"--arg", "id", idPhone, "--arg", "host", "203.0.113.10", "--argjson", "socks", "1080", stateFile).Run(); err == nil {
		t.Fatal("чужой пресет должен давать ошибку jq, а не конфигурацию")
	}
}
