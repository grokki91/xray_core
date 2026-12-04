package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/contract"
)

type jobDoc struct {
	Schema contract.Schema `json:"schema"`
	Data   struct {
		ID, Kind, State, Stage string
		Started                int64
		Result                 json.RawMessage
	} `json:"data"`
}

func readJob(t *testing.T, r resp) jobDoc {
	t.Helper()
	var d jobDoc
	if err := json.Unmarshal([]byte(r.body), &d); err != nil || d.Schema.Name != "job" {
		t.Fatalf("документ job: %d %s %v", r.code, r.body, err)
	}
	return d
}

// waitJob опрашивает задание до окончания.
func waitJob(t *testing.T, s *Server, c func(*http.Request), id string) jobDoc {
	t.Helper()
	for range 500 {
		if d := readJob(t, do(s, http.MethodGet, "/api/v1/jobs/"+id, "", c)); d.Data.State != "running" {
			return d
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("операция не закончилась")
	return jobDoc{}
}

// Запуск диагностики — 202 с заданием; вторая, пока идёт первая, — 409 app.busy; итог — документ
// app.Diagnose без изменений; после окончания можно запускать снова.
func TestDiagJob(t *testing.T) {
	f := &fakeApp{gate: make(chan struct{})}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	r := do(s, http.MethodPost, "/api/v1/diag/runs", "", c)
	d := readJob(t, r)
	if r.code != http.StatusAccepted || d.Data.ID == "" || d.Data.Kind != "diag" || d.Data.State != "running" ||
		d.Data.Stage == "" || d.Data.Started != 1700000000 || d.Data.Result != nil {
		t.Fatalf("запуск: %d %s", r.code, r.body)
	}
	wantPolicy(t, "запуск", r)
	wantError(t, "вторая операция", do(s, http.MethodPost, "/api/v1/diag/runs", "", c), 409, "app.busy")
	if g := readJob(t, do(s, http.MethodGet, "/api/v1/jobs/"+d.Data.ID, "", c)); g.Data.State != "running" {
		t.Fatalf("ход: %+v", g)
	}
	close(f.gate)
	done := waitJob(t, s, c, d.Data.ID)
	var want bytes.Buffer
	if err := contract.Encode(&want, report); err != nil {
		t.Fatal(err)
	}
	var got, exp any
	json.Unmarshal(done.Data.Result, &got)
	json.Unmarshal(want.Bytes(), &exp)
	if done.Data.State != "done" || done.Data.Stage != "" || !jsonEqual(got, exp) {
		t.Fatalf("итог: %+v %s", done.Data, done.Data.Result)
	}
	if r := do(s, http.MethodPost, "/api/v1/diag/runs", "", c); r.code != http.StatusAccepted {
		t.Fatalf("повторный запуск: %d %s", r.code, r.body)
	}
}

// Операции в памяти — только последняя: завершённая не хранится после следующего запуска, иначе
// xm ui копит их до выхода.
func TestJobsKeepOnlyLatest(t *testing.T) {
	f := &fakeApp{}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	first := readJob(t, do(s, http.MethodPost, "/api/v1/diag/runs", "", c))
	waitJob(t, s, c, first.Data.ID)
	second := readJob(t, do(s, http.MethodPost, "/api/v1/diag/runs", "", c))
	waitJob(t, s, c, second.Data.ID)
	wantError(t, "прежняя операция", do(s, http.MethodGet, "/api/v1/jobs/"+first.Data.ID, "", c), 404, "api.not_found")
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Провал операции — state failed и документ error по классу, текст через редактор.
func TestDiagJobFailed(t *testing.T) {
	f := &fakeApp{diagErr: errors.Join(app.ErrNotInstalled, errors.New("адрес CANARYaddr"))}
	s, err := New(Config{App: f, Port: port, Version: "1.2.3", Now: func() time.Time { return time.Unix(1700000000, 0) },
		Redact: func(s string) string { return strings.ReplaceAll(s, "CANARYaddr", "[addr]") }, Static: staticPage})
	if err != nil {
		t.Fatal(err)
	}
	c := withCookie(login(t, s))
	d := waitJob(t, s, c, readJob(t, do(s, http.MethodPost, "/api/v1/diag/runs", "", c)).Data.ID)
	res := string(d.Data.Result)
	if d.Data.State != "failed" || !strings.Contains(res, `"app.not_installed"`) || strings.Contains(res, "CANARYaddr") {
		t.Fatalf("провал: %+v %s", d.Data, res)
	}
	for _, sec := range f.issued {
		if strings.Contains(res, sec) {
			t.Fatal("секрет панели в итоге операции")
		}
	}
}

// История и отчёт по id; отказы эндпоинтов диагностики и заданий.
func TestDiagHistoryAndRefusals(t *testing.T) {
	s := newServer(t, &fakeApp{})
	c := withCookie(login(t, s))
	r := do(s, http.MethodGet, "/api/v1/diag/runs", "", c)
	if r.code != http.StatusOK || !strings.Contains(r.body, `"name": "diag-runs"`) || !strings.Contains(r.body, "20260101T000000Z") {
		t.Fatalf("история: %d %s", r.code, r.body)
	}
	r = do(s, http.MethodGet, "/api/v1/diag/runs/20260101T000000Z", "", c)
	if r.code != http.StatusOK || r.body != "{\"saved\": true}\n" || r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("отчёт: %d %s", r.code, r.body)
	}
	wantPolicy(t, "отчёт", r)
	cases := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"нет отчёта", "GET", "/api/v1/diag/runs/nope", "", 400, "cli.bad_arguments"},
		{"вложенный путь отчёта", "GET", "/api/v1/diag/runs/a/b", "", 404, "api.not_found"},
		{"запуск с телом", "POST", "/api/v1/diag/runs", `{"only":"dns"}`, 400, "api.bad_request"},
		{"метод истории", "DELETE", "/api/v1/diag/runs", "", 405, "api.method_not_allowed"},
		{"метод отчёта", "DELETE", "/api/v1/diag/runs/20260101T000000Z", "", 405, "api.method_not_allowed"},
		{"нет операции", "GET", "/api/v1/jobs/9", "", 404, "api.not_found"},
		{"метод операции", "POST", "/api/v1/jobs/1", "", 405, "api.method_not_allowed"},
		{"вложенный путь операции", "GET", "/api/v1/jobs/1/x", "", 404, "api.not_found"},
	}
	for _, tc := range cases {
		wantError(t, tc.name, do(s, tc.method, tc.path, tc.body, c), tc.status, tc.code)
	}
	wantError(t, "запуск без заголовка", do(s, "POST", "/api/v1/diag/runs", "", func(r *http.Request) { c(r); r.Header.Del(RequestHeader) }), 403, "api.no_request_header")
	wantError(t, "без сессии", do(s, "GET", "/api/v1/jobs/1", "", nil), 401, "api.no_session")
}

// Остановка xm ui ждёт идущую операцию (ADR-0049).
func TestServeWaitsForJob(t *testing.T) {
	f := &fakeApp{gate: make(chan struct{})}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	if r := do(s, http.MethodPost, "/api/v1/diag/runs", "", c); r.code != http.StatusAccepted {
		t.Fatal(r.body)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Serve(ctx, l); close(done) }()
	cancel()
	select {
	case <-done:
		t.Fatal("xm ui вышел, не дождавшись операции")
	case <-time.After(100 * time.Millisecond):
	}
	close(f.gate)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("xm ui не вышел после операции")
	}
}
