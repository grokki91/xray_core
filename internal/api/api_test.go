package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/contract"
)

const port = 8088

// staticPage — подставка webui: отвечает страницей на любой путь вне /api/.
var staticPage = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte("<!DOCTYPE html>page"))
})

// fakeApp выдаёт узнаваемые секреты: по ним канарейка ищет утечки.
type fakeApp struct {
	n      int
	err    error
	issued []string
	// профили: имена по порядку; busy — блокировку держит команда CLI.
	names  []string
	busy   bool
	waited bool // изменение профиля вызвано без app.NoWait
	opts   app.ShareOptions
	// диагностика: gate держит прогон до закрытия; diagErr — его ошибка.
	gate    chan struct{}
	diagErr error
	// обновление: параметры вызовов, был ли у них app.NoWait, ошибка.
	updOpts   []app.UpdateOptions
	updNoWait []bool
	updErr    error
	// изменение профиля: entered получает его контекст, hold держит до закрытия.
	entered chan context.Context
	hold    chan struct{}
}

// upd — итог, который вернул бы app.Update.
var upd = contract.Update{Component: contract.ComponentXray, Current: "26.10.21", Target: "26.11.9", Latest: "26.12.1",
	Range: contract.Range{Min: "26.10.21", Max: "26.11.9"}, InRange: true, Updated: true, Checked: "2026-01-01T00:00:00Z"}

func (f *fakeApp) Update(ctx context.Context, o app.UpdateOptions) (contract.Update, error) {
	f.updOpts, f.updNoWait = append(f.updOpts, o), append(f.updNoWait, app.IsNoWait(ctx))
	if f.gate != nil {
		<-f.gate
	}
	if f.updErr != nil {
		return contract.Update{}, f.updErr
	}
	res := upd
	res.Updated = !o.Check
	return res, nil
}

// report — документ, который вернул бы app.Diagnose.
var report = contract.New("1.2.3", time.Unix(1700000000, 0), contract.DiagReport{ID: "20260101T000000Z", Health: "ok",
	Observations: []contract.DiagObservation{}, Findings: []contract.DiagFinding{}, Summary: contract.DiagSummary{OK: 1}})

func (f *fakeApp) Diagnose(ctx context.Context, o app.DiagOptions) (contract.Envelope, error) {
	if f.gate != nil {
		<-f.gate
	}
	if f.diagErr != nil {
		return contract.Envelope{}, f.diagErr
	}
	return report, nil
}

func (f *fakeApp) DiagRuns(context.Context) (contract.DiagRuns, error) {
	return contract.DiagRuns{Runs: []contract.DiagRun{{ID: "20260101T000000Z", Health: "ok"}}}, nil
}

func (f *fakeApp) DiagRun(_ context.Context, id string) ([]byte, error) {
	if id != "20260101T000000Z" {
		return nil, fmt.Errorf("%w: отчёта нет", app.ErrInput)
	}
	return []byte("{\"saved\": true}\n"), nil
}

func (f *fakeApp) ProfileList(context.Context) (contract.Profiles, error) {
	out := contract.Profiles{Profiles: []contract.ProfileItem{}}
	for _, n := range f.names {
		out.Profiles = append(out.Profiles, contract.ProfileItem{Name: n, Enabled: true})
	}
	return out, nil
}

// mutate — общее для изменений: без NoWait запоминает ожидание; busy — ErrBusy.
func (f *fakeApp) mutate(ctx context.Context) error {
	if !app.IsNoWait(ctx) {
		f.waited = true
	}
	if f.entered != nil {
		f.entered <- ctx
		<-f.hold
	}
	if f.busy {
		return app.ErrBusy
	}
	return nil
}

// view — профиль как у app: SVG только по запросу.
func (f *fakeApp) view(name string, o app.ShareOptions) app.ProfileView {
	svg := ""
	if o.SVG {
		svg = "<svg/>"
	}
	return app.ProfileView{QR: "ANSIqr", Profile: contract.Profile{
		ProfileItem: contract.ProfileItem{Name: name, Enabled: true},
		Links:       []contract.ProfileLink{{Address: "vpn.example.com", URI: "vless://00000000-0000-4000-8000-000000000001@vpn.example.com:443#" + name}},
		QRAddress:   "vpn.example.com", QRSVG: svg, Unfit: []contract.UnfitClient{},
	}}
}

func (f *fakeApp) ProfileAdd(ctx context.Context, name string, o app.ShareOptions) (app.ProfileView, error) {
	if err := f.mutate(ctx); err != nil {
		return app.ProfileView{}, err
	}
	if name == "" || strings.ContainsAny(name, "/<. ") {
		return app.ProfileView{}, fmt.Errorf("%w: имя профиля", app.ErrInput)
	}
	f.names = append(f.names, name)
	return f.view(name, o), nil
}

func (f *fakeApp) ProfileShow(_ context.Context, name string, o app.ShareOptions) (app.ProfileView, error) {
	f.opts = o
	for _, n := range f.names {
		if n == name {
			return f.view(name, o), nil
		}
	}
	return app.ProfileView{}, fmt.Errorf("%w: профиля нет", app.ErrInput)
}

func (f *fakeApp) ProfileRemove(ctx context.Context, name string) error {
	if err := f.mutate(ctx); err != nil {
		return err
	}
	for i, n := range f.names {
		if n == name {
			f.names = append(f.names[:i], f.names[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("%w: профиля нет", app.ErrInput)
}

func (f *fakeApp) Status(context.Context) (contract.Status, error) {
	return contract.Status{Installed: true, Port: 443}, f.err
}

func (f *fakeApp) UISecret() (string, error) {
	f.n++
	s := fmt.Sprintf("CANARYsecret%031d", f.n)
	f.issued = append(f.issued, s)
	return s, nil
}

func newServer(t *testing.T, f *fakeApp) *Server {
	t.Helper()
	s, err := New(Config{App: f, Port: port, Version: "1.2.3",
		Now:    func() time.Time { return time.Unix(1700000000, 0) },
		Redact: func(s string) string { return s }, Static: staticPage})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type resp struct {
	code   int
	body   string
	header http.Header
}

func do(s *Server, method, path, body string, set func(r *http.Request)) resp {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = fmt.Sprintf("127.0.0.1:%d", port)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		r.Header.Set(RequestHeader, "1")
	}
	if set != nil {
		set(r)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return resp{w.Code, w.Body.String(), w.Header()}
}

func login(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	r := do(s, http.MethodPost, "/api/v1/session", `{"token":"`+s.Token()+`"}`, nil)
	if r.code != http.StatusNoContent {
		t.Fatalf("вход: %d %s", r.code, r.body)
	}
	c := (&http.Response{Header: r.header}).Cookies()
	if len(c) != 1 || !c[0].HttpOnly || c[0].SameSite != http.SameSiteStrictMode || c[0].Name != SessionCookie {
		t.Fatalf("cookie: %+v", c)
	}
	return c[0]
}

func withCookie(c *http.Cookie) func(*http.Request) { return func(r *http.Request) { r.AddCookie(c) } }

func wantError(t *testing.T, name string, r resp, status int, code string) {
	t.Helper()
	if r.code != status || !strings.Contains(r.body, `"code": "`+code+`"`) && !strings.Contains(r.body, `"code":"`+code+`"`) {
		t.Errorf("%s: %d %s, ждали %d %s", name, r.code, r.body, status, code)
	}
	wantPolicy(t, name, r)
}

func wantPolicy(t *testing.T, name string, r resp) {
	t.Helper()
	if r.header.Get("Cache-Control") != "no-store" || r.header.Get("Content-Security-Policy") != ContentPolicy {
		t.Errorf("%s: Cache-Control %q, политика %q", name, r.header.Get("Cache-Control"), r.header.Get("Content-Security-Policy"))
	}
}

// Политика содержимого — только собственные ресурсы, без встроенного кода и чужих рамок.
func TestContentPolicy(t *testing.T) {
	for _, d := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "connect-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(ContentPolicy, d) {
			t.Errorf("нет %q в %q", d, ContentPolicy)
		}
	}
	if strings.Contains(ContentPolicy, "unsafe") || strings.Contains(ContentPolicy, "*") || strings.Contains(ContentPolicy, ":") {
		t.Errorf("политика шире собственных ресурсов: %q", ContentPolicy)
	}
}

// Без обработчика файлов панели API не создаётся: иначе путь вне /api/ рвал бы соединение.
func TestNewRequiresStatic(t *testing.T) {
	if _, err := New(Config{App: &fakeApp{}, Port: port}); err == nil {
		t.Fatal("API без Static создан")
	}
}

// Страница панели — без сессии (вход идёт с неё), но после проверки Host, Origin и заголовка;
// каждый ответ — API и файлов, успех и отказ — несёт политику содержимого и no-store.
func TestStaticBehindGuards(t *testing.T) {
	s := newServer(t, &fakeApp{})
	r := do(s, http.MethodGet, "/", "", nil)
	if r.code != http.StatusOK || r.body != "<!DOCTYPE html>page" {
		t.Fatalf("страница: %d %s", r.code, r.body)
	}
	wantPolicy(t, "страница", r)
	wantError(t, "страница, чужой Host", do(s, "GET", "/", "", func(r *http.Request) { r.Host = "evil.example:8088" }), 403, "api.bad_host")
	wantError(t, "страница, чужой Origin", do(s, "GET", "/app.js", "", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }), 403, "api.bad_origin")
	wantError(t, "страница, POST без заголовка", do(s, "POST", "/", "", func(r *http.Request) { r.Header.Del(RequestHeader) }), 403, "api.no_request_header")
	wantError(t, "/api без сессии", do(s, "GET", "/api/nope", "", nil), 401, "api.no_session")
	c := login(t, s)
	wantPolicy(t, "status", do(s, "GET", "/api/v1/status", "", withCookie(c)))
	wantPolicy(t, "session", do(s, "POST", "/api/v1/session", `{"token":"x"}`, nil))
}

func TestStatusAfterLogin(t *testing.T) {
	s := newServer(t, &fakeApp{})
	c := login(t, s)
	r := do(s, http.MethodGet, "/api/v1/status", "", withCookie(c))
	if r.code != http.StatusOK || !strings.Contains(r.body, `"name": "status"`) || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("status: %d %v %s", r.code, r.header, r.body)
	}
}

// Перечень отказов — docs/testing.md §4.
func TestRefusals(t *testing.T) {
	s := newServer(t, &fakeApp{})
	token := s.Token()
	c := login(t, s)
	cases := []struct {
		name, method, path, body string
		set                      func(*http.Request)
		status                   int
		code                     string
	}{
		{"чужой Host", "GET", "/api/v1/status", "", func(r *http.Request) { r.AddCookie(c); r.Host = "example.com:8088" }, 403, "api.bad_host"},
		{"Host без порта", "GET", "/api/v1/status", "", func(r *http.Request) { r.AddCookie(c); r.Host = "127.0.0.1" }, 403, "api.bad_host"},
		{"чужой Origin", "GET", "/api/v1/status", "", func(r *http.Request) { r.AddCookie(c); r.Header.Set("Origin", "http://example.com") }, 403, "api.bad_origin"},
		{"Origin https", "GET", "/api/v1/status", "", func(r *http.Request) { r.AddCookie(c); r.Header.Set("Origin", "https://127.0.0.1:8088") }, 403, "api.bad_origin"},
		{"без сессии", "GET", "/api/v1/status", "", nil, 401, "api.no_session"},
		{"чужая сессия", "GET", "/api/v1/status", "", withCookie(&http.Cookie{Name: SessionCookie, Value: "x"}), 401, "api.no_session"},
		{"повторный токен", "POST", "/api/v1/session", `{"token":"` + token + `"}`, nil, 401, "api.bad_token"},
		{"неверный токен", "POST", "/api/v1/session", `{"token":"x"}`, nil, 401, "api.bad_token"},
		{"без заголовка", "POST", "/api/v1/session", `{"token":"x"}`, func(r *http.Request) { r.Header.Del(RequestHeader) }, 403, "api.no_request_header"},
		{"неизвестное поле", "POST", "/api/v1/session", `{"token":"x","a":1}`, nil, 400, "api.bad_request"},
		{"больше 4 КиБ", "POST", "/api/v1/session", `{"token":"` + strings.Repeat("a", 5000) + `"}`, nil, 400, "api.bad_request"},
		{"не JSON", "POST", "/api/v1/session", `token=x`, func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, 400, "api.bad_request"},
		{"нет адреса", "GET", "/api/v1/nope", "", withCookie(c), 404, "api.not_found"},
		{"метод", "DELETE", "/api/v1/status", "", withCookie(c), 405, "api.method_not_allowed"},
	}
	for _, tc := range cases {
		wantError(t, tc.name, do(s, tc.method, tc.path, tc.body, tc.set), tc.status, tc.code)
	}
}

// Ошибка app — документ error со статусом по классу (ADR-0049).
func TestAppErrorByClass(t *testing.T) {
	for err, status := range map[error]int{
		app.ErrNotInstalled:   http.StatusConflict,
		app.ErrInput:          http.StatusBadRequest,
		app.ErrRollbackFailed: http.StatusInternalServerError,
		errors.New("сбой"):    http.StatusInternalServerError,
	} {
		f := &fakeApp{}
		s := newServer(t, f)
		c := login(t, s)
		f.err = err
		wantError(t, err.Error(), do(s, "GET", "/api/v1/status", "", withCookie(c)), status, app.Classify(err).Code)
	}
}

// Канарейка: токен и сессия не попадают в тела ответов — ни в успехе, ни в отказах.
func TestCanaryNotInBodies(t *testing.T) {
	f := &fakeApp{err: nil}
	s := newServer(t, f)
	tok := s.Token()
	var bodies []string
	r := do(s, "POST", "/api/v1/session", `{"token":"`+tok+`","x":1}`, nil)
	bodies = append(bodies, r.body)
	c := login(t, s)
	for _, rr := range []resp{
		do(s, "POST", "/api/v1/session", `{"token":"`+tok+`"}`, nil),
		do(s, "GET", "/api/v1/status", "", withCookie(c)),
		do(s, "GET", "/api/v1/status", "", func(r *http.Request) { r.AddCookie(c); r.Host = "evil:1" }),
		do(s, "GET", "/api/v1/nope", "", withCookie(c)),
	} {
		bodies = append(bodies, rr.body+fmt.Sprint(rr.header))
	}
	for _, b := range bodies {
		for _, secret := range f.issued {
			if strings.Contains(b, secret) {
				t.Errorf("секрет в ответе: %s", b)
			}
		}
	}
}

// Serve завершается сам после срока без запросов, и порт закрывается.
func TestServeIdleExit(t *testing.T) {
	s, err := New(Config{App: &fakeApp{}, Port: port, Version: "1", Now: time.Now, Redact: func(s string) string { return s }, Static: staticPage, Idle: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(context.Background(), l) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("нет самозавершения")
	}
	if c, err := net.Dial("tcp4", l.Addr().String()); err == nil {
		c.Close()
		t.Fatal("порт открыт после выхода")
	}
}

// Отклонённые запросы срок без запросов не продлевают: чужой процесс не держит панель открытой.
func TestRefusedRequestsDoNotExtendIdle(t *testing.T) {
	s, err := New(Config{App: &fakeApp{}, Port: port, Version: "1", Now: time.Now, Redact: func(s string) string { return s }, Static: staticPage, Idle: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Serve(context.Background(), l); close(done) }()
	stop := time.After(5 * time.Second)
	for {
		select {
		case <-done:
			return
		case <-stop:
			t.Fatal("отклонённые запросы продлевают срок")
		case <-time.After(20 * time.Millisecond):
			do(s, http.MethodGet, "/api/v1/status", "", nil) // без сессии
		}
	}
}

// Профили через API: создание, список, показ с QR в SVG и параметрами client и address, удаление;
// изменения не ждут блокировку (app.NoWait).
func TestProfiles(t *testing.T) {
	f := &fakeApp{}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	r := do(s, http.MethodPost, "/api/v1/profiles", `{"name":"phone"}`, c)
	var doc struct {
		Schema contract.Schema `json:"schema"`
		Data   struct {
			Name  string `json:"name"`
			QRSVG string `json:"qr_svg"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(r.body), &doc); err != nil || r.code != http.StatusCreated ||
		doc.Schema.Name != "profile" || doc.Data.Name != "phone" || doc.Data.QRSVG != "<svg/>" || strings.Contains(r.body, "ANSIqr") {
		t.Fatalf("создание: %d %s %v", r.code, r.body, err)
	}
	wantPolicy(t, "создание", r)
	if r := do(s, http.MethodGet, "/api/v1/profiles", "", c); r.code != http.StatusOK || !strings.Contains(r.body, `"name": "phone"`) {
		t.Fatalf("список: %d %s", r.code, r.body)
	}
	r = do(s, http.MethodGet, "/api/v1/profiles/phone?client=v2rayn&address=vpn.example.com", "", c)
	if r.code != http.StatusOK || f.opts != (app.ShareOptions{Client: "v2rayn", Address: "vpn.example.com", SVG: true}) || !strings.Contains(r.body, "qr_svg") {
		t.Fatalf("показ: %d %+v %s", r.code, f.opts, r.body)
	}
	if r := do(s, http.MethodDelete, "/api/v1/profiles/phone", "", c); r.code != http.StatusNoContent || len(f.names) != 0 {
		t.Fatalf("удаление: %d %s", r.code, r.body)
	}
	if f.waited {
		t.Fatal("изменение профиля ждёт блокировку: нет app.NoWait")
	}
}

// Вредный и неверный ввод профилей — 400 до изменения; чужой метод — 405; блокировку держит
// команда CLI — 409 app.busy; без сессии — 401 (docs/testing.md §4).
func TestProfilesRefusals(t *testing.T) {
	f := &fakeApp{names: []string{"phone"}}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	cases := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"неизвестное поле", http.MethodPost, "/api/v1/profiles", `{"name":"a","uuid":"x"}`, 400, "api.bad_request"},
		{"тело больше 4 КиБ", http.MethodPost, "/api/v1/profiles", `{"name":"` + strings.Repeat("a", 5000) + `"}`, 400, "api.bad_request"},
		{"имя с путём", http.MethodPost, "/api/v1/profiles", `{"name":"../etc"}`, 400, "cli.bad_arguments"},
		{"имя с разметкой", http.MethodPost, "/api/v1/profiles", `{"name":"<script>"}`, 400, "cli.bad_arguments"},
		{"нет профиля", http.MethodGet, "/api/v1/profiles/nope", "", 400, "cli.bad_arguments"},
		{"вложенный путь", http.MethodDelete, "/api/v1/profiles/a/b", "", 404, "api.not_found"},
		{"вложенный путь показа", http.MethodGet, "/api/v1/profiles/phone/x", "", 404, "api.not_found"},
		{"чужой параметр", http.MethodGet, "/api/v1/profiles/phone?format=json", "", 400, "api.bad_request"},
		{"повтор параметра", http.MethodGet, "/api/v1/profiles/phone?client=a&client=b", "", 400, "api.bad_request"},
		{"метод списка", http.MethodPut, "/api/v1/profiles", "", 405, "api.method_not_allowed"},
		{"метод профиля", http.MethodPost, "/api/v1/profiles/phone", "", 405, "api.method_not_allowed"},
	}
	for _, tc := range cases {
		wantError(t, tc.name, do(s, tc.method, tc.path, tc.body, c), tc.status, tc.code)
	}
	if len(f.names) != 1 {
		t.Fatalf("отказ изменил профили: %v", f.names)
	}
	f.busy = true
	wantError(t, "создание под блокировкой", do(s, http.MethodPost, "/api/v1/profiles", `{"name":"b"}`, c), 409, "app.busy")
	wantError(t, "удаление под блокировкой", do(s, http.MethodDelete, "/api/v1/profiles/phone", "", c), 409, "app.busy")
	wantError(t, "без сессии", do(s, http.MethodGet, "/api/v1/profiles", "", nil), 401, "api.no_session")
	wantError(t, "создание без заголовка", do(s, http.MethodPost, "/api/v1/profiles", `{"name":"c"}`,
		func(r *http.Request) { c(r); r.Header.Del(RequestHeader) }), 403, "api.no_request_header")
}

// serve запускает s на петле; cancel — Ctrl-C, done закрывается по выходе Serve.
func serve(t *testing.T, s *Server) (addr string, cancel func(), done chan struct{}) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { s.Serve(ctx, l); close(done) }()
	return l.Addr().String(), cancel, done
}

// addProfile — настоящий HTTP-запрос создания профиля через соединение с addr.
func addProfile(ctx context.Context, addr string, c *http.Cookie) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/api/v1/profiles", strings.NewReader(`{"name":"phone"}`))
	if err != nil {
		return
	}
	r.Host = fmt.Sprintf("127.0.0.1:%d", port)
	r.Header.Set(RequestHeader, "1")
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(c)
	if res, err := http.DefaultClient.Do(r); err == nil {
		res.Body.Close()
	}
}

func entered(t *testing.T, f *fakeApp) context.Context {
	t.Helper()
	select {
	case ctx := <-f.entered:
		return ctx
	case <-time.After(5 * time.Second):
		t.Fatal("изменение профиля не началось")
		return nil
	}
}

// Ctrl-C во время создания профиля ждёт итога транзакции, даже дольше срока остановки сервера
// (ADR-0049); после выхода новые изменения не начинаются.
func TestServeWaitsForProfileChange(t *testing.T) {
	f := &fakeApp{entered: make(chan context.Context, 1), hold: make(chan struct{})}
	s := newServer(t, f)
	s.shutdownTimeout = 20 * time.Millisecond
	c := login(t, s)
	addr, cancel, done := serve(t, s)
	go addProfile(context.Background(), addr, c)
	entered(t, f)
	cancel()
	select {
	case <-done:
		t.Fatal("xm ui вышел посреди транзакции профиля")
	case <-time.After(300 * time.Millisecond):
	}
	close(f.hold)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("xm ui не вышел после транзакции")
	}
	f.entered = nil
	wantError(t, "создание после выхода", do(s, http.MethodPost, "/api/v1/profiles", `{"name":"late"}`, withCookie(c)), 409, "app.busy")
	wantError(t, "диагностика после выхода", do(s, http.MethodPost, "/api/v1/diag/runs", "", withCookie(c)), 409, "app.busy")
	wantError(t, "обновление после выхода", do(s, http.MethodPost, "/api/v1/update", "", withCookie(c)), 409, "app.busy")
	if len(f.names) != 1 {
		t.Fatalf("профили: %v", f.names)
	}
}

// Обрыв соединения (закрыта вкладка, упал туннель) транзакцию профиля не отменяет.
func TestProfileChangeSurvivesDisconnect(t *testing.T) {
	f := &fakeApp{entered: make(chan context.Context, 1), hold: make(chan struct{})}
	s := newServer(t, f)
	c := login(t, s)
	addr, cancel, done := serve(t, s)
	rctx, drop := context.WithCancel(context.Background())
	go addProfile(rctx, addr, c)
	ctx := entered(t, f)
	drop()
	select {
	case <-ctx.Done():
		t.Error("обрыв соединения отменил транзакцию профиля")
	case <-time.After(500 * time.Millisecond):
	}
	close(f.hold)
	cancel()
	<-done
}

// Тело, присылаемое медленно, не держит соединение дольше срока чтения запроса.
func TestSlowBodyCut(t *testing.T) {
	s := newServer(t, &fakeApp{})
	s.readTimeout, s.shutdownTimeout = 100*time.Millisecond, 20*time.Millisecond
	addr, cancel, done := serve(t, s)
	defer func() { cancel(); <-done }()
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/v1/session HTTP/1.1\r\nHost: 127.0.0.1:%d\r\n%s: 1\r\n"+
		"Content-Type: application/json\r\nContent-Length: 100\r\n\r\n{", port, RequestHeader)
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = io.ReadAll(conn)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("соединение с медленным телом не закрыто")
	}
}

// Отказ слушателя тоже ждёт идущую транзакцию профиля.
func TestServeListenerFailureWaits(t *testing.T) {
	f := &fakeApp{entered: make(chan context.Context, 1), hold: make(chan struct{})}
	s := newServer(t, f)
	c := login(t, s)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { s.Serve(context.Background(), l); close(done) }()
	go addProfile(context.Background(), l.Addr().String(), c)
	entered(t, f)
	l.Close()
	select {
	case <-done:
		t.Fatal("xm ui вышел посреди транзакции профиля при отказе слушателя")
	case <-time.After(300 * time.Millisecond):
	}
	close(f.hold)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("xm ui не вышел после транзакции")
	}
}
