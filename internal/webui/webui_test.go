package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"testing"
)

func get(t *testing.T, method, p string) *httptest.ResponseRecorder {
	t.Helper()
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, p, nil))
	return w
}

// «/» — index.html; файлы — по точному имени с типом по расширению; прочее — 404.
func TestServesEmbeddedFiles(t *testing.T) {
	for p, ctype := range map[string]string{
		"/":        "text/html; charset=utf-8",
		"/app.js":  "text/javascript; charset=utf-8",
		"/app.css": "text/css; charset=utf-8",
	} {
		w := get(t, http.MethodGet, p)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != ctype || w.Body.Len() == 0 {
			t.Errorf("%s: %d %q", p, w.Code, w.Header().Get("Content-Type"))
		}
	}
	for _, p := range []string{"/index.html", "/nope.js", "/static/app.js", "/../webui.go", "/api/v1/status"} {
		if w := get(t, http.MethodGet, p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	if w := get(t, http.MethodPost, "/"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
}

// Каждый встроенный файл имеет тип; внешних адресов, встроенного кода и вставки разметки нет
// (docs/architecture/interfaces.md §4): политика содержимого их всё равно не пустит, тест
// ловит это до браузера.
func TestStaticFilesSelfContained(t *testing.T) {
	forbidden := []*regexp.Regexp{
		regexp.MustCompile(`://`),                             // внешний адрес
		regexp.MustCompile(`(?i)(src|href|action)\s*=\s*"//`), // адрес без схемы
		regexp.MustCompile(`(?i)url\(\s*['"]?//`),             // CSS на чужой узел
		regexp.MustCompile(`(?i)@import`),                     // CSS извне
		regexp.MustCompile(`(?i)<script(\s[^>]*)?>[^<\s]`),    // встроенный скрипт
		regexp.MustCompile(`(?i)<style`),                      // встроенный стиль
		regexp.MustCompile(`(?i)\sstyle\s*=`),                 // стиль в атрибуте
		regexp.MustCompile(`(?i)\son[a-z]+\s*=`),              // обработчик в атрибуте
		regexp.MustCompile(`innerHTML|outerHTML|insertAdjacentHTML|document\.write|eval\(|new Function`), // разметка из данных
	}
	n := 0
	err := fs.WalkDir(static, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		if types[path.Ext(p)] == "" {
			t.Errorf("%s: тип файла не задан", p)
		}
		b, err := fs.ReadFile(static, p)
		if err != nil {
			return err
		}
		for _, re := range forbidden {
			if loc := re.FindIndex(b); loc != nil {
				t.Errorf("%s: %q", p, b[loc[0]:loc[1]])
			}
		}
		return nil
	})
	if err != nil || n == 0 {
		t.Fatalf("файлы: %d, %v", n, err)
	}
}

// Ресурсы, на которые ссылается страница, раздаются; ссылки — только от корня.
func TestPageResourcesExist(t *testing.T) {
	page := get(t, http.MethodGet, "/").Body.String()
	refs := regexp.MustCompile(`(?:src|href)="([^"]*)"`).FindAllStringSubmatch(page, -1)
	if len(refs) == 0 {
		t.Fatal("страница без ресурсов")
	}
	for _, m := range refs {
		if !strings.HasPrefix(m[1], "/") {
			t.Errorf("ссылка не от корня: %q", m[1])
			continue
		}
		if w := get(t, http.MethodGet, m[1]); w.Code != http.StatusOK {
			t.Errorf("%s: %d", m[1], w.Code)
		}
	}
}

// Каждый элемент, который ищет app.js, есть в странице: опечатка в id или забытая разметка
// экрана иначе видна только в браузере — исключением на null.
func TestScriptElementsExist(t *testing.T) {
	page := get(t, http.MethodGet, "/").Body.String()
	script := get(t, http.MethodGet, "/app.js").Body.String()
	ids := regexp.MustCompile(`getElementById\("([^"]+)"\)`).FindAllStringSubmatch(script, -1)
	if len(ids) == 0 {
		t.Fatal("app.js не ищет элементов")
	}
	for _, m := range ids {
		if !strings.Contains(page, `id="`+m[1]+`"`) {
			t.Errorf("в index.html нет id=%q", m[1])
		}
	}
}
