package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/app"
)

// rotate-keys без слова подтверждения ничего не вызывает; со словом или --yes — вызывает и
// называет новые ссылки.
func TestRotateKeysConfirm(t *testing.T) {
	f := &fakeApp{}
	if code, _, stderr := runInput(f, "нет\n", "rotate-keys"); code != exitUsage || f.rotated != 0 || !strings.Contains(stderr, "ничего не изменено") {
		t.Fatalf("без подтверждения: код %d, вызовов %d, stderr %q", code, f.rotated, stderr)
	}
	if code, stdout, _ := runInput(f, "rotate\n", "rotate-keys"); code != exitOK || f.rotated != 1 || !strings.Contains(stdout, "xm show") {
		t.Fatalf("со словом: код %d, вызовов %d, stdout %q", code, f.rotated, stdout)
	}
	if code, _, _ := runInput(f, "", "rotate-keys", "--yes"); code != exitOK || f.rotated != 2 {
		t.Fatalf("--yes: код %d, вызовов %d", code, f.rotated)
	}
	if code, _, _ := runInput(&fakeApp{}, "", "rotate-keys", "лишний"); code != exitUsage {
		t.Fatalf("лишний аргумент: код %d", code)
	}
	if code, _, _ := runInput(&fakeApp{err: fmt.Errorf("%w", app.ErrNotInstalled)}, "", "rotate-keys", "--yes"); code == exitOK {
		t.Fatal("ошибка app дала код 0")
	}
}
