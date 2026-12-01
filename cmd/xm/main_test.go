package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/redact"
	"github.com/grokki91/xray_core/internal/redact/redacttest"
	"github.com/grokki91/xray_core/internal/update"
)

// Токен из окружения попадает в редактор: в выводе вместо него метка (ADR-0031, канарейка).
func TestGitHubTokenRedacted(t *testing.T) {
	c := redacttest.New(t)
	env := func(token string) func(string) string {
		return func(name string) string {
			if name == update.TokenEnv {
				return token
			}
			return ""
		}
	}

	reg := redact.New()
	if got := githubToken(env(c.GitHubToken), reg); got != c.GitHubToken {
		t.Fatalf("токен не передан источнику")
	}
	out := reg.Text("загрузка api.github.com: Authorization: Bearer " + c.GitHubToken)
	redacttest.AssertClean(t, c, map[string]string{"вывод": out})
	if !strings.Contains(out, "<token:1>") {
		t.Errorf("нет метки токена: %q", out)
	}

	// Значение не по формату не регистрируется: иначе «a» стало бы меткой во всём выводе.
	reg = redact.New()
	githubToken(env("a"), reg)
	if got := reg.Text("a b a"); got != "a b a" {
		t.Errorf("неверный токен зарегистрирован: %q", got)
	}
}

// Бинарник, собранный как в release.yml (тег с «v» в -X main.version), сообщает ту же версию,
// что релиз по тегу: иначе xm update --self старой версии отклоняет новый бинарник
// (приёмка L5 кандидата v0.0.5, 2026-12-01).
func TestReleaseBuildReportsReleaseVersion(t *testing.T) {
	const tag = "v1.2.3"
	bin := filepath.Join(t.TempDir(), "xm")
	build := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+tag, "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "version", "--json").Output()
	if err != nil {
		t.Fatalf("xm version --json: %v", err)
	}
	var doc struct {
		Data struct {
			XM string `json:"xm"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("разбор: %v\n%s", err, out)
	}
	if want := (update.Release{Tag: tag}).Version(); doc.Data.XM != want {
		t.Fatalf("версия %q, релиз %q", doc.Data.XM, want)
	}
}
