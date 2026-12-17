package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/platform"
)

const (
	tag      = "v26.11.9"
	zipURL   = downloadURL + tag + "/Xray-linux-64.zip"
	assetURL = "https://" + hostAssets + "/github-production-release-asset/fake-zip"
)

// archive — фиктивный архив: содержимое не предмет проверки, только суммы.
var archive = []byte("PK\x03\x04 фиктивный архив релиза")

func sum(data []byte) string {
	a := sha256.Sum256(data)
	return hex.EncodeToString(a[:])
}

func releaseJSON(tag string, pre bool) []byte {
	return fmt.Appendf(nil, `{"tag_name":%q,"prerelease":%v,"draft":false,"assets":[
		{"name":"Xray-linux-64.zip"}]}`, tag, pre)
}

// pin закрепляет сумму данных за версией tag: настоящий список — суммы настоящих архивов.
func pin(g *GitHub, data []byte) { g.pins = map[string]string{"26.11.9": sum(data)} }

// env — поддельная машина с каталогом /var/lib и релизом, который отвечает как GitHub:
// архив — перенаправлением на узел раздачи файлов.
func env(t *testing.T) (*platform.Fake, *GitHub) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(root+"/var/lib", 0o755); err != nil {
		t.Fatal(err)
	}
	f := platform.NewFake(root, time.Time{})
	f.Serve(latestURL, releaseJSON(tag, false))
	f.Redirect(zipURL, assetURL)
	f.Serve(assetURL, archive)
	g := NewGitHub(f, "")
	pin(g, archive)
	return f, g
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

func latest(t *testing.T, g *GitHub) Release {
	t.Helper()
	r, err := g.Latest(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

const cached = cacheDir + "/" + tag + "-Xray-linux-64.zip"

func TestFetchVerifiesAndCaches(t *testing.T) {
	f, g := env(t)
	r := latest(t, g)
	if r.Tag != tag || r.Version() != "26.11.9" {
		t.Fatalf("релиз %+v", r)
	}
	a, err := g.Fetch(ctx(t), r, ArchAMD64)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Data, archive) {
		t.Fatalf("архив %q", a.Data)
	}
	fi, err := os.Stat(f.Path(cached))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("кэш: %v, %v", fi, err)
	}
	for _, dir := range []string{dataDir, cacheDir} {
		if fi, err := os.Stat(f.Path(dir)); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, %v", dir, fi, err)
		}
	}

	// Повтор берёт архив из кэша: узел раздачи больше не отвечает.
	f.Serve(assetURL, nil)
	f.Redirect(assetURL, "https://"+hostAssets+"/gone")
	if a, err := g.Fetch(ctx(t), r, ArchAMD64); err != nil || !bytes.Equal(a.Data, archive) {
		t.Fatalf("из кэша: %q, %v", a.Data, err)
	}

	// Испорченный кэш не используется: без загрузки — ошибка, с загрузкой — свежий архив.
	if err := os.WriteFile(f.Path(cached), []byte("испорчен"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Fetch(ctx(t), r, ArchAMD64); err == nil {
		t.Fatal("испорченный кэш принят")
	}
	f.Serve(assetURL, archive)
	if a, err := g.Fetch(ctx(t), r, ArchAMD64); err != nil || !bytes.Equal(a.Data, archive) {
		t.Fatalf("после испорченного кэша: %q, %v", a.Data, err)
	}
	if got, _ := os.ReadFile(f.Path(cached)); !bytes.Equal(got, archive) {
		t.Errorf("кэш не заменён: %q", got)
	}

	// Файл кэша, который не читается (больше предела), тоже заменяется свежим архивом.
	if err := os.WriteFile(f.Path(cached), make([]byte, platform.MaxFileSize+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if a, err := g.Fetch(ctx(t), r, ArchAMD64); err != nil || !bytes.Equal(a.Data, archive) {
		t.Fatalf("после нечитаемого кэша: %v", err)
	}
}

// Испорченный вход отвергается до того, как архив попадает в кэш.
func TestFetchRejects(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *platform.Fake, g *GitHub)
		want  error
	}{
		{"испорченный архив", func(f *platform.Fake, _ *GitHub) { f.Serve(assetURL, append([]byte("x"), archive...)) }, ErrIntegrity},
		{"версия не закреплена", func(_ *platform.Fake, g *GitHub) { g.pins = map[string]string{"26.10.31": sum(archive)} }, ErrNotPinned},
		{"перенаправление на чужой узел", func(f *platform.Fake, _ *GitHub) { f.Redirect(zipURL, "https://evil.test/x.zip") }, platform.ErrURL},
		{"архив больше предела", func(f *platform.Fake, g *GitHub) {
			big := make([]byte, maxArchive+1)
			pin(g, big)
			f.Serve(assetURL, big)
		}, platform.ErrTooLarge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, g := env(t)
			c.setup(f, g)
			_, err := g.Fetch(ctx(t), latest(t, g), ArchAMD64)
			if !errors.Is(err, c.want) {
				t.Fatalf("ошибка %v, нужна %v", err, c.want)
			}
			if _, err := os.Stat(f.Path(cached)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("отвергнутый архив в кэше: %v", err)
			}
		})
	}
}

// Архив размера Xray-linux-64.zip v26.11.9 (docs/compatibility.md §2) скачивается и читается из
// кэша: предел с запасом выше реального размера.
func TestFetchRealSizeArchive(t *testing.T) {
	const v26_11_9 = 16754078
	f, g := env(t)
	big := make([]byte, v26_11_9)
	copy(big, archive)
	pin(g, big)
	f.Serve(assetURL, big)
	r := latest(t, g)
	for _, step := range []string{"загрузка", "кэш"} {
		if a, err := g.Fetch(ctx(t), r, ArchAMD64); err != nil || len(a.Data) != v26_11_9 {
			t.Fatalf("%s: %d байт, %v", step, len(a.Data), err)
		}
		f.Serve(assetURL, nil) // второй проход — только из кэша
	}
	if maxArchive < 3*v26_11_9 {
		t.Errorf("предел %d байт: запас меньше трёхкратного к реальному размеру", maxArchive)
	}
}

func TestFetchRejectsInput(t *testing.T) {
	_, g := env(t)
	r := latest(t, g)
	if _, err := g.Fetch(ctx(t), r, "arm64"); err == nil {
		t.Error("неподдерживаемая архитектура принята")
	}
	bad := r
	bad.Tag = "v26.11.9/../../evil"
	if _, err := g.Fetch(ctx(t), bad, ArchAMD64); err == nil {
		t.Error("тег с путём принят")
	}
}

func TestLatestRejects(t *testing.T) {
	cases := map[string][]byte{
		"предварительный": releaseJSON(tag, true),
		"черновик":        []byte(`{"tag_name":"v26.11.9","draft":true}`),
		"тег не vX.Y.Z":   releaseJSON("v26.11.9-rc1", false),
		"тег с путём":     releaseJSON("../v1.2.3", false),
		"не JSON":         []byte("<html>"),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			f, g := env(t)
			f.Serve(latestURL, body)
			if r, err := g.Latest(ctx(t)); err == nil {
				t.Errorf("принят релиз %+v", r)
			}
		})
	}
}

// Токен API (ADR-0031) уходит только в запрос к API, не в загрузку файлов релиза.
func TestTokenOnlyForAPI(t *testing.T) {
	f, _ := env(t)
	// Длинный, с точками и дефисом — как токен установки приложения GitHub в формате JWT.
	g := NewGitHub(f, "xm_fake_github_token_1."+strings.Repeat("a", 500)+".b-c")
	pin(g, archive)
	r := latest(t, g)
	if _, err := g.Fetch(ctx(t), r, ArchAMD64); err != nil {
		t.Fatal(err)
	}
	var gets int
	for _, c := range f.Calls() {
		if c.Op != "get" {
			continue
		}
		gets++
		if want := c.Path == latestURL; c.Auth != want {
			t.Errorf("%s: токен %v, нужен %v", c.Path, c.Auth, want)
		}
	}
	if gets != 2 {
		t.Errorf("загрузок %d, нужно 2: API, архив", gets)
	}
}

// Токен не по правилу отвергается до сети, и его значения нет в ошибке.
func TestTokenRejected(t *testing.T) {
	long, short := strings.Repeat("a", 4097), strings.Repeat("a", 39)
	for _, token := range []string{"xm_fake_github token_00000000000000000001", "xm_fake_github_token_000000000000\r\nX-Evil: 1",
		"xm_fake_github_token/000000000000000000001", "тoken_fake_github_token_00000000000000001", short, long} {
		f, _ := env(t)
		_, err := NewGitHub(f, token).Latest(ctx(t))
		if err == nil {
			t.Errorf("%q принят", token)
			continue
		}
		if strings.Contains(err.Error(), token) {
			t.Errorf("значение токена в ошибке: %v", err)
		}
		if len(f.Calls()) != 0 {
			t.Errorf("%q: обращение к сети до проверки: %+v", token, f.Calls())
		}
	}
}
