package api

import (
	"context"
	"net/http"

	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/contract"
)

// update — обновление Xray длительной операцией (POST, без тела): ответ 202 — задание; итог —
// документ update или error, провал контроля — откат в app и error app.rolled_back. Версия —
// рекомендованная, как у xm update без флагов; --to, --rollback и --self — только из CLI.
// Блокировку другой команды операция не ждёт: занята — итог error app.busy (ADR-0050).
func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	if !s.noBodyPost(w, r) {
		return
	}
	job, err := s.start("update", "update", func(ctx context.Context) (contract.Envelope, error) {
		res, err := s.c.App.Update(app.NoWait(ctx), app.UpdateOptions{})
		if err != nil {
			return contract.Envelope{}, err
		}
		return contract.New(s.c.Version, s.c.Now(), res), nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.write(w, http.StatusAccepted, contract.New(s.c.Version, s.c.Now(), job))
}

// updateCheck — проверка обновления с сетью (POST, без тела), синхронно, как xm update --check:
// запрос в сеть — изменяющий, с собственным заголовком (ADR-0049); блокировку не
// ждёт: занята — 409 (ADR-0050).
func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	if !s.noBodyPost(w, r) {
		return
	}
	res, err := s.c.App.Update(app.NoWait(r.Context()), app.UpdateOptions{Check: true})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.write(w, http.StatusOK, contract.New(s.c.Version, s.c.Now(), res))
}

// noBodyPost пропускает только POST без тела; иначе отвечает отказом.
func (s *Server) noBodyPost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		s.refuse(w, http.StatusMethodNotAllowed, "api.method_not_allowed", "метод не поддерживается")
		return false
	}
	if r.ContentLength != 0 {
		s.refuse(w, http.StatusBadRequest, "api.bad_request", "запрос — без тела")
		return false
	}
	return true
}
