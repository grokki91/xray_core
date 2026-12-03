// Пакет webui — встроенный интерфейс панели xm ui: статические HTML, CSS и JavaScript из static/
// без фреймворка и шага сборки (docs/architecture/interfaces.md §4, ADR-0049). Логики нет:
// защиту запросов и заголовки ответа ставит api, который передаёт сюда пути вне /api/.
package webui

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed static
var static embed.FS

// types — тип содержимого по расширению; файл другого типа в static/ ловит тест.
var types = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
}

type file struct {
	body  []byte
	ctype string
}

type handler map[string]file

// Handler раздаёт файлы static/: «/» — index.html, остальные — по точному имени от корня.
// Таблица путей строится заранее: путь запроса только ищется в ней и в файловую систему не идёт.
func Handler() (http.Handler, error) {
	h := handler{}
	err := fs.WalkDir(static, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(static, p)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(p, "static")
		if name == "/index.html" {
			name = "/"
		}
		h[name] = file{b, types[path.Ext(p)]}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("файлы панели: %w", err)
	}
	return h, nil
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f, ok := h[r.URL.Path]
	if !ok {
		http.Error(w, "нет такого файла", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "метод не поддерживается", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", f.ctype)
	w.Write(f.body)
}
