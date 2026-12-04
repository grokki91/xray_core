package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/contract"
)

// Запуск обновления — 202 с заданием update; итог — документ update; app.Update вызван без
// параметров CLI (--to, --rollback, --self) и без ожидания блокировки.
func TestUpdateJob(t *testing.T) {
	f := &fakeApp{}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	r := do(s, http.MethodPost, "/api/v1/update", "", c)
	d := readJob(t, r)
	if r.code != http.StatusAccepted || d.Data.Kind != "update" || d.Data.Stage == "" {
		t.Fatalf("запуск: %d %s", r.code, r.body)
	}
	done := waitJob(t, s, c, d.Data.ID)
	var res struct {
		Schema contract.Schema `json:"schema"`
		Data   contract.Update `json:"data"`
	}
	if err := json.Unmarshal(done.Data.Result, &res); err != nil || done.Data.State != "done" ||
		res.Schema != (contract.Update{}).Schema() || res.Data != upd {
		t.Fatalf("итог: %+v %s %v", done.Data, done.Data.Result, err)
	}
	if len(f.updOpts) != 1 || f.updOpts[0] != (app.UpdateOptions{}) || !f.updNoWait[0] {
		t.Fatalf("вызов app.Update: %+v, NoWait %v", f.updOpts, f.updNoWait)
	}
}

// Провал контроля — откат в app; итог операции — error app.rolled_back. Блокировку держит
// другая команда — итог error app.busy, без ожидания (ADR-0050).
func TestUpdateJobFailed(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: %w", app.ErrRolledBack, errors.New("порт не поднялся")), "app.rolled_back"},
		{app.ErrBusy, "app.busy"},
	} {
		s := newServer(t, &fakeApp{updErr: tc.err})
		c := withCookie(login(t, s))
		d := waitJob(t, s, c, readJob(t, do(s, http.MethodPost, "/api/v1/update", "", c)).Data.ID)
		var res struct {
			Schema contract.Schema `json:"schema"`
			Error  contract.Error  `json:"error"`
		}
		if err := json.Unmarshal(d.Data.Result, &res); err != nil || d.Data.State != "failed" || res.Schema.Name != "error" || res.Error.Code != tc.code {
			t.Fatalf("%s: %+v %s %v", tc.code, d.Data, d.Data.Result, err)
		}
	}
}

// Проверка — синхронно, как xm update --check: 200 и документ update; без ожидания блокировки:
// занята — 409 app.busy.
func TestUpdateCheck(t *testing.T) {
	f := &fakeApp{}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	r := do(s, http.MethodPost, "/api/v1/update/check", "", c)
	var doc struct {
		Schema contract.Schema `json:"schema"`
		Data   contract.Update `json:"data"`
	}
	if err := json.Unmarshal([]byte(r.body), &doc); err != nil || r.code != http.StatusOK || doc.Schema.Name != "update" ||
		doc.Data.Target != upd.Target || doc.Data.Updated {
		t.Fatalf("проверка: %d %s %v", r.code, r.body, err)
	}
	wantPolicy(t, "проверка", r)
	if len(f.updOpts) != 1 || f.updOpts[0] != (app.UpdateOptions{Check: true}) || !f.updNoWait[0] {
		t.Fatalf("вызов app.Update: %+v, NoWait %v", f.updOpts, f.updNoWait)
	}
	busy := newServer(t, &fakeApp{updErr: app.ErrBusy})
	wantError(t, "проверка под чужой блокировкой", do(busy, http.MethodPost, "/api/v1/update/check", "", withCookie(login(t, busy))), 409, "app.busy")
}

// Отказы: тело, метод, вложенный путь, без заголовка; обновление, пока идёт диагностика, — 409.
func TestUpdateRefusals(t *testing.T) {
	f := &fakeApp{gate: make(chan struct{})}
	s := newServer(t, f)
	c := withCookie(login(t, s))
	cases := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"обновление с телом", "POST", "/api/v1/update", `{"to":"26.11.9"}`, 400, "api.bad_request"},
		{"проверка с телом", "POST", "/api/v1/update/check", `{}`, 400, "api.bad_request"},
		{"метод обновления", "GET", "/api/v1/update", "", 405, "api.method_not_allowed"},
		{"метод проверки", "GET", "/api/v1/update/check", "", 405, "api.method_not_allowed"},
		{"вложенный путь", "POST", "/api/v1/update/self", "", 404, "api.not_found"},
	}
	for _, tc := range cases {
		wantError(t, tc.name, do(s, tc.method, tc.path, tc.body, c), tc.status, tc.code)
	}
	wantError(t, "без заголовка", do(s, "POST", "/api/v1/update", "", func(r *http.Request) { c(r); r.Header.Del(RequestHeader) }), 403, "api.no_request_header")
	if len(f.updOpts) != 0 {
		t.Fatalf("app.Update вызван при отказе: %+v", f.updOpts)
	}
	d := readJob(t, do(s, http.MethodPost, "/api/v1/diag/runs", "", c))
	wantError(t, "обновление во время диагностики", do(s, http.MethodPost, "/api/v1/update", "", c), 409, "app.busy")
	close(f.gate)
	if done := waitJob(t, s, c, d.Data.ID); !strings.Contains(string(done.Data.Result), "diag-report") {
		t.Fatalf("диагностика: %s", done.Data.Result)
	}
}
