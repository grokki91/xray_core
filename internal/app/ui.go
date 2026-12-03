package app

import (
	"context"
	"time"

	"github.com/grokki91/xray_core/internal/server"
)

// CodeUIRunning — второй xm ui на машине (ADR-0049): код выхода 3.
const CodeUIRunning = "preflight.ui_running"

// uiLockWait — сколько xm ui ждёт блокировку ui.lock: занята — значит, панель уже запущена.
const uiLockWait = 200 * time.Millisecond

// UIStart — предусловия xm ui (ADR-0049): root, установка и единственный экземпляр. Возвращает
// снятие блокировки ui.lock; держать её — всё время процесса.
func (a *App) UIStart(ctx context.Context) (release func(), err error) {
	if err := a.needRoot(); err != nil {
		return nil, err
	}
	if _, ok, err := a.installed(); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNotInstalled
	}
	lctx, cancel := context.WithTimeout(ctx, uiLockWait)
	defer cancel()
	release, err = a.s.Store.LockUI(lctx)
	if err != nil {
		if ctx.Err() == nil && lctx.Err() != nil {
			return nil, &PreflightError{[]server.Issue{{Code: CodeUIRunning,
				Message: "xm ui уже запущен на этой машине: откройте его ссылку или завершите его"}}}
		}
		return nil, err
	}
	return release, nil
}

// UISecret создаёт разовый токен или идентификатор сессии панели и сразу регистрирует его в
// редакторе: в журнал, ошибки и документы он не попадает.
func (a *App) UISecret() (string, error) {
	s, err := a.s.Security.NewUIToken()
	if err != nil {
		return "", err
	}
	a.s.Redactor.Register("token", s)
	return s, nil
}

// CodeUIPortBusy — порт панели занят (ADR-0049): код выхода 3.
const CodeUIPortBusy = "preflight.ui_port_busy"

// UIPortBusy — ошибка слушателя xm ui как предусловие: порт занят или недоступен.
func UIPortBusy(err error) error {
	return &PreflightError{[]server.Issue{{Code: CodeUIPortBusy,
		Message: "порт панели недоступен (" + err.Error() + "): выберите другой флагом --port"}}}
}
