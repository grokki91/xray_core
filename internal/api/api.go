// Пакет api — локальный HTTP API панели xm ui: разовый токен → сессия, проверка Host, Origin и
// собственного заголовка, перевод ошибок app по классу. Контракт —
// docs/architecture/interfaces.md §3, ADR-0049; защита — docs/security/policy.md §4.
package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/contract"
)

const (
	// RequestHeader — собственный заголовок изменяющих запросов: чужая страница не может его
	// поставить без предварительного запроса CORS, на который API не отвечает.
	RequestHeader = "X-XM-Request"
	// SessionCookie — имя сессионной cookie.
	SessionCookie = "xm_session"
	// IdleTimeout — самозавершение после стольких минут без запросов.
	IdleTimeout = 30 * time.Minute
	// maxBody — предел тела запроса (ADR-0049).
	maxBody = 4 << 10
	// shutdownTimeout — сколько ждать незавершённые ответы при выходе; изменения системы выход
	// ждёт до итога сверх этого срока (inflight).
	shutdownTimeout = 10 * time.Second
	// readTimeout — срок чтения запроса целиком: медленно присылаемое тело не держит соединение.
	readTimeout = 30 * time.Second
	// connIdleTimeout — срок простоя соединения между запросами.
	connIdleTimeout = time.Minute
	// ContentPolicy — политика содержимого каждого ответа: только собственные скрипты, стили,
	// картинки и запросы; без встроенного кода, форм, базового адреса и показа в чужой рамке.
	ContentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; " +
		"connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
)

// App — сценарии, которые вызывает API; настоящий — app.App.
type App interface {
	Status(ctx context.Context) (contract.Status, error)
	// UISecret — новый разовый токен или идентификатор сессии, известный редактору.
	UISecret() (string, error)
	ProfileList(ctx context.Context) (contract.Profiles, error)
	ProfileAdd(ctx context.Context, name string, o app.ShareOptions) (app.ProfileView, error)
	ProfileShow(ctx context.Context, name string, o app.ShareOptions) (app.ProfileView, error)
	ProfileRemove(ctx context.Context, name string) error
	Diagnose(ctx context.Context, o app.DiagOptions) (contract.Envelope, error)
	DiagRuns(ctx context.Context) (contract.DiagRuns, error)
	// DiagRun — сохранённый документ diag-report, повторно отредактированный на выдаче.
	DiagRun(ctx context.Context, id string) ([]byte, error)
	// Update — обновление Xray и его проверка (UpdateOptions.Check), как xm update.
	Update(ctx context.Context, o app.UpdateOptions) (contract.Update, error)
}

// Config — то, что собирает cmd/xm.
type Config struct {
	App     App
	Port    int
	Version string
	Now     func() time.Time
	// Redact убирает данные установки из текстов ошибок.
	Redact func(string) string
	// Idle — срок без запросов; ноль — IdleTimeout.
	Idle time.Duration
	// Static отвечает на пути вне /api/ — встроенные файлы панели (webui) после защиты запроса.
	// Обязателен.
	Static http.Handler
}

// Server — API одного запуска xm ui. Токен и сессии — только в памяти процесса.
type Server struct {
	c        Config
	hosts    map[string]bool
	mu       sync.Mutex
	token    string // пусто — токен уже обменян
	sessions map[string]bool
	activity chan struct{}
	jobs     jobs
	work     inflight
	// сроки сервера; в тестах — короче.
	readTimeout, shutdownTimeout time.Duration
}

// inflight — изменения системы, которые выход xm ui ждёт до итога или отката: синхронные
// транзакции профилей и длительные операции (ADR-0049). После выхода новые не начинаются.
type inflight struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// begin учитывает изменение; false — xm ui уже выходит.
func (w *inflight) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	w.wg.Add(1)
	return true
}

func (w *inflight) end() { w.wg.Done() }

// close запрещает новые изменения и ждёт идущие.
func (w *inflight) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	w.wg.Wait()
}

// New создаёт API и разовый токен.
func New(c Config) (*Server, error) {
	if c.Static == nil {
		return nil, errors.New("api: нет обработчика файлов панели")
	}
	if c.Idle == 0 {
		c.Idle = IdleTimeout
	}
	tok, err := c.App.UISecret()
	if err != nil {
		return nil, err
	}
	port := strconv.Itoa(c.Port)
	return &Server{
		c:        c,
		hosts:    map[string]bool{"127.0.0.1:" + port: true, "localhost:" + port: true},
		token:    tok,
		sessions: map[string]bool{},
		activity: make(chan struct{}, 1),
		jobs:     jobs{},

		readTimeout:     readTimeout,
		shutdownTimeout: shutdownTimeout,
	}, nil
}

// Token — разовый токен для ссылки xm ui (фрагмент URL, ADR-0007).
func (s *Server) Token() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token
}

// Serve отвечает на запросы с l, пока не отменён ctx или не истёк срок без запросов.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	srv := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       s.readTimeout,
		IdleTimeout:       connIdleTimeout,
		ErrorLog:          log.New(io.Discard, "", 0), // в тексте ошибок сервера бывают заголовки
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l) }()
	idle := time.NewTimer(s.c.Idle)
	defer idle.Stop()
	for {
		select {
		case <-s.activity:
			if !idle.Stop() {
				<-idle.C
			}
			idle.Reset(s.c.Idle)
			continue
		case <-ctx.Done():
		case <-idle.C:
		case err := <-done:
			// Слушатель отказал — идущие изменения всё равно доходят до итога.
			s.work.close()
			return err
		}
		break
	}
	sctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	defer cancel()
	err := srv.Shutdown(sctx)
	<-done
	// Идущие изменения доходят до итога под своим сроком (ADR-0049).
	s.work.close()
	return err
}

// ServeHTTP — защита каждого запроса, затем маршрут. Файлы панели — без сессии: вход идёт со
// страницы; Host и Origin проверяются и у них.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", ContentPolicy)
	if !s.hosts[r.Host] {
		s.refuse(w, http.StatusForbidden, "api.bad_host", "запрос не к адресу панели")
		return
	}
	if o := r.Header.Get("Origin"); o != "" && !s.hosts[trimScheme(o)] {
		s.refuse(w, http.StatusForbidden, "api.bad_origin", "запрос со страницы другого источника")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(RequestHeader) != "1" {
		s.refuse(w, http.StatusForbidden, "api.no_request_header", "изменяющий запрос без заголовка "+RequestHeader)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		s.c.Static.ServeHTTP(w, r)
		return
	}
	switch r.URL.Path {
	case "/api/v1/session":
		if r.Method != http.MethodPost {
			s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
			return
		}
		if s.session(w, r) {
			s.touch()
		}
		return
	}
	if !s.hasSession(r) {
		s.refuse(w, http.StatusUnauthorized, "api.no_session", "нет сессии: откройте ссылку xm ui заново")
		return
	}
	s.touch()
	switch r.URL.Path {
	case "/api/v1/status":
		if r.Method != http.MethodGet {
			s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
			return
		}
		st, err := s.c.App.Status(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		s.write(w, http.StatusOK, contract.New(s.c.Version, s.c.Now(), st))
	case "/api/v1/profiles":
		s.profiles(w, r)
	case "/api/v1/diag/runs":
		s.diagRuns(w, r)
	case "/api/v1/update":
		s.update(w, r)
	case "/api/v1/update/check":
		s.updateCheck(w, r)
	default:
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v1/diag/runs/"); ok && !strings.Contains(id, "/") {
			s.diagRun(w, r, id)
			return
		}
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v1/jobs/"); ok && !strings.Contains(id, "/") {
			s.job(w, r, id)
			return
		}
		// Вложенный путь — не имя профиля, а несуществующий адрес API.
		if name, ok := strings.CutPrefix(r.URL.Path, "/api/v1/profiles/"); ok && !strings.Contains(name, "/") {
			s.profile(w, r, name)
			return
		}
		s.refuse(w, http.StatusNotFound, "api.not_found", "нет такого адреса API")
	}
}

type addRequest struct {
	Name string `json:"name"`
}

// profiles — список (GET) и создание (POST). Создание не ждёт блокировку состояния: её держит
// команда CLI — 409 app.busy (ADR-0049). Имя проверяет app, как у xm add.
func (s *Server) profiles(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		ps, err := s.c.App.ProfileList(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		s.write(w, http.StatusOK, contract.New(s.c.Version, s.c.Now(), ps))
	case http.MethodPost:
		var req addRequest
		if err := decode(r, &req); err != nil {
			s.refuse(w, http.StatusBadRequest, "api.bad_request", err.Error())
			return
		}
		if !s.work.begin() {
			s.fail(w, app.ErrBusy)
			return
		}
		defer s.work.end()
		v, err := s.c.App.ProfileAdd(change(r), req.Name, app.ShareOptions{SVG: true})
		if err != nil {
			s.fail(w, err)
			return
		}
		s.writeProfile(w, http.StatusCreated, v)
	default:
		s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
	}
}

// profile — ссылки и QR профиля (GET; client и address — аналоги --client и --address) и
// удаление (DELETE, без ожидания блокировки).
func (s *Server) profile(w http.ResponseWriter, r *http.Request, name string) {
	switch r.Method {
	case http.MethodGet:
		o, err := shareOptions(r)
		if err != nil {
			s.refuse(w, http.StatusBadRequest, "api.bad_request", err.Error())
			return
		}
		v, err := s.c.App.ProfileShow(r.Context(), name, o)
		if err != nil {
			s.fail(w, err)
			return
		}
		s.writeProfile(w, http.StatusOK, v)
	case http.MethodDelete:
		if !s.work.begin() {
			s.fail(w, app.ErrBusy)
			return
		}
		defer s.work.end()
		if err := s.c.App.ProfileRemove(change(r), name); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
	}
}

// change — контекст изменения профиля: блокировку не ждёт (ADR-0049), обрыв соединения его не
// отменяет — транзакция доходит до итога, срок задаёт сценарий app.
func change(r *http.Request) context.Context { return app.NoWait(context.WithoutCancel(r.Context())) }

// shareOptions — параметры строки запроса: только client и address, каждый не больше раза.
func shareOptions(r *http.Request) (app.ShareOptions, error) {
	q := r.URL.Query()
	o := app.ShareOptions{SVG: true}
	for k, v := range q {
		if len(v) != 1 {
			return o, errors.New("параметр запроса повторён")
		}
		switch k {
		case "client":
			o.Client = v[0]
		case "address":
			o.Address = v[0]
		default:
			return o, errors.New("неизвестный параметр запроса: допустимы client и address")
		}
	}
	return o, nil
}

// writeProfile — документ profile с QR в SVG (ADR-0049); QR терминала в ответ не входит.
func (s *Server) writeProfile(w http.ResponseWriter, status int, v app.ProfileView) {
	s.write(w, status, contract.New(s.c.Version, s.c.Now(), v.Profile))
}

// touch продлевает срок без запросов. Его продлевают только запросы с сессией и успешный вход:
// отклонённые запросы чужих процессов не держат панель открытой.
func (s *Server) touch() {
	select {
	case s.activity <- struct{}{}:
	default:
	}
}

// trimScheme — «хост:порт» из Origin вида http://хост:порт; иная схема не совпадёт с hosts.
func trimScheme(origin string) string {
	const p = "http://"
	if len(origin) > len(p) && origin[:len(p)] == p {
		return origin[len(p):]
	}
	return ""
}

type sessionRequest struct {
	Token string `json:"token"`
}

// session меняет разовый токен на сессионную cookie; второй обмен того же токена — отказ.
func (s *Server) session(w http.ResponseWriter, r *http.Request) bool {
	var req sessionRequest
	if err := decode(r, &req); err != nil {
		s.refuse(w, http.StatusBadRequest, "api.bad_request", err.Error())
		return false
	}
	s.mu.Lock()
	ok := s.token != "" && subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.token)) == 1
	if ok {
		s.token = ""
	}
	s.mu.Unlock()
	if !ok {
		s.refuse(w, http.StatusUnauthorized, "api.bad_token", "токен неверен или уже использован: перезапустите xm ui")
		return false
	}
	id, err := s.c.App.UISecret()
	if err != nil {
		s.fail(w, err)
		return false
	}
	s.mu.Lock()
	s.sessions[id] = true
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (s *Server) hasSession(r *http.Request) bool {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[c.Value]
}

// decode читает тело JSON до maxBody; неизвестные поля и лишние данные — ошибка.
func decode(r *http.Request, v any) error {
	if ct := r.Header.Get("Content-Type"); ct != "application/json" {
		return errors.New("тело запроса — только application/json")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return errors.New("тело запроса не прочитано")
	}
	if len(body) > maxBody {
		return errors.New("тело запроса больше 4 КиБ")
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errors.New("тело запроса не по схеме")
	}
	if d.More() {
		return errors.New("лишние данные после тела запроса")
	}
	return nil
}

// statusOf — статус HTTP класса ошибки app (ADR-0049).
var statusOf = map[app.Class]int{
	app.ClassUsage:     http.StatusBadRequest,
	app.ClassPreflight: http.StatusConflict,
	app.ClassFail:      http.StatusInternalServerError,
	app.ClassRollback:  http.StatusInternalServerError,
	app.ClassBusy:      http.StatusConflict,
}

// fail отвечает документом error по классу ошибки сценария; текст — через редактор.
func (s *Server) fail(w http.ResponseWriter, err error) {
	s.write(w, statusOf[app.Classify(err).Class], s.errorDoc(err))
}

// errorDoc — документ error ошибки сценария: код и подсказка по классу, текст — через редактор.
func (s *Server) errorDoc(err error) contract.Envelope {
	c := app.Classify(err)
	return contract.NewError(s.c.Version, s.c.Now(), contract.Error{Code: c.Code, Message: s.c.Redact(err.Error()), Hint: c.Hint})
}

// refuse — отказ самого API: текст постоянный, ввода в нём нет.
func (s *Server) refuse(w http.ResponseWriter, status int, code, msg string) {
	s.write(w, status, contract.NewError(s.c.Version, s.c.Now(), contract.Error{
		Code: code, Message: msg, Hint: "панель: ссылка из вывода sudo xm ui",
	}))
}

func (s *Server) write(w http.ResponseWriter, status int, env contract.Envelope) {
	var b bytes.Buffer
	if err := contract.Encode(&b, env); err != nil {
		status = http.StatusInternalServerError
		b.Reset()
		b.WriteString(`{"error":{"code":"api.encode","message":"ответ не сформирован","hint":""}}` + "\n")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(b.Bytes())
}
