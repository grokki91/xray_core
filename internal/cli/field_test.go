package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/app"
)

// Строки замера несут адрес сервера (S2): только stdout, stderr пуст, --json не принимается.
func TestField(t *testing.T) {
	f := &fakeApp{field: []app.FieldCommand{
		{Family: "ipv4", Shell: app.ShellPowerShell, Line: "PS-LINE 203.0.113.10"},
		{Family: "ipv4", Shell: app.ShellPOSIX, Line: "SH-LINE 203.0.113.10"},
	}}
	code, stdout, stderr := runWith(f, "field")
	if code != exitOK || stderr != "" {
		t.Fatalf("код %d, stderr %q", code, stderr)
	}
	for _, w := range []string{"Windows (PowerShell), ipv4:\nPS-LINE 203.0.113.10\n", "Linux и macOS (терминал), ipv4:\nSH-LINE 203.0.113.10\n", "XM-FIELD", "не публикуйте"} {
		if !strings.Contains(stdout, w) {
			t.Errorf("в выводе нет %q:\n%s", w, stdout)
		}
	}
	if code, stdout, _ := runWith(f, "field", "--json"); code != exitUsage || strings.Contains(stdout, "203.0.113.10") {
		t.Fatalf("--json: код %d, stdout %q", code, stdout)
	}
	if code, _, _ := runWith(&fakeApp{err: fmt.Errorf("%w", app.ErrNotInstalled)}, "field"); code != exitPreflight {
		t.Fatalf("без установки: код %d", code)
	}
}
