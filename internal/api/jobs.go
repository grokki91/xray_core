package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"

	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/contract"
)

// Состояния длительной операции (схема job).
const (
	jobRunning = "running"
	jobDone    = "done"
	jobFailed  = "failed"
)

// jobs — длительные операции одного запуска xm ui: только в памяти, одна за раз (ADR-0049).
// Хранится только последняя — завершённые не копятся до выхода xm ui.
type jobs struct {
	mu   sync.Mutex
	next int
	busy bool
	last *contract.Job
}

// start запускает run отдельно от запроса: закрытие вкладки и Ctrl-C операцию не прерывают —
// её срок задаёт сам сценарий. Идёт другая — app.ErrBusy.
func (s *Server) start(kind, stage string, run func(context.Context) (contract.Envelope, error)) (contract.Job, error) {
	j := &s.jobs
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.busy {
		return contract.Job{}, app.ErrBusy
	}
	if !s.work.begin() {
		return contract.Job{}, app.ErrBusy
	}
	j.busy = true
	j.next++
	job := &contract.Job{ID: strconv.Itoa(j.next), Kind: kind, State: jobRunning, Stage: stage, Started: s.c.Now().Unix()}
	j.last = job
	go func() {
		defer s.work.end()
		env, err := run(context.Background())
		state := jobDone
		if err != nil {
			state, env = jobFailed, s.errorDoc(err)
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		job.State, job.Stage, job.Result, j.busy = state, "", &env, false
	}()
	return *job, nil
}

// snapshot — копия последнего задания под замком, если id совпадает: итог пишет горутина
// операции.
func (s *Server) snapshot(id string) (contract.Job, bool) {
	s.jobs.mu.Lock()
	defer s.jobs.mu.Unlock()
	job := s.jobs.last
	if job == nil || job.ID != id {
		return contract.Job{}, false
	}
	return *job, true
}

func (s *Server) job(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
		return
	}
	job, ok := s.snapshot(id)
	if !ok {
		s.refuse(w, http.StatusNotFound, "api.not_found", "нет такой операции")
		return
	}
	s.write(w, http.StatusOK, contract.New(s.c.Version, s.c.Now(), job))
}

// diagRuns — история (GET) и запуск диагностики длительной операцией (POST, без тела): ответ
// 202 — задание; итог — документ app.Diagnose без изменений.
func (s *Server) diagRuns(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		runs, err := s.c.App.DiagRuns(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		s.write(w, http.StatusOK, contract.New(s.c.Version, s.c.Now(), runs))
	case http.MethodPost:
		if r.ContentLength != 0 {
			s.refuse(w, http.StatusBadRequest, "api.bad_request", "запуск диагностики — без тела запроса")
			return
		}
		job, err := s.start("diag", "local", func(ctx context.Context) (contract.Envelope, error) {
			return s.c.App.Diagnose(ctx, app.DiagOptions{})
		})
		if err != nil {
			s.fail(w, err)
			return
		}
		s.write(w, http.StatusAccepted, contract.New(s.c.Version, s.c.Now(), job))
	default:
		s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
	}
}

// diagRun — сохранённый отчёт: тот же документ, что выдал запуск, повторно пропущенный через
// редактор на выдаче (app.DiagRun).
func (s *Server) diagRun(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
		return
	}
	b, err := s.c.App.DiagRun(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(b)
}
