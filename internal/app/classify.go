package app

import "errors"

// Class — класс ошибки сценария (ADR-0049): cli переводит его в код выхода, api — в статус HTTP.
type Class string

const (
	ClassUsage     Class = "usage"     // неверный ввод: код 2, HTTP 400
	ClassPreflight Class = "preflight" // предусловия не выполнены: код 3, HTTP 409
	ClassFail      Class = "fail"      // сбой, система не изменена или возвращена: код 1, HTTP 500
	ClassRollback  Class = "rollback"  // откат не удался: код 5, HTTP 500
	ClassBusy      Class = "busy"      // блокировку держит другая команда: код 3, HTTP 409
)

// Classified — машинный вид ошибки сценария: класс, стабильный код контракта и подсказка
// владельцу. Текст ошибки сюда не входит: его редактирует интерфейс.
type Classified struct {
	Class      Class
	Code, Hint string
}

// Classify переводит ошибку app в класс, код и подсказку — одна функция для cli и api.
func Classify(err error) Classified {
	var pe *PreflightError
	switch {
	case errors.Is(err, ErrBusy):
		return Classified{ClassBusy, "app.busy", "дождитесь окончания другой команды xm и повторите"}
	case errors.Is(err, ErrInput):
		return Classified{ClassUsage, "cli.bad_arguments", "справка по команде: xm <команда> -h"}
	case errors.As(err, &pe):
		return Classified{ClassPreflight, pe.Issues[0].Code, "исправьте названное и повторите команду"}
	case errors.Is(err, ErrInstalled):
		return Classified{ClassPreflight, "app.already_installed", "состояние установки: xm status"}
	case errors.Is(err, ErrNotInstalled):
		return Classified{ClassPreflight, "app.not_installed", "установка: xm install"}
	case errors.Is(err, ErrIncompatible):
		return Classified{ClassFail, "profile.incompatible",
			"клиенты и причины — xm status; ссылка без проверки клиента — та же команда без --client"}
	case errors.Is(err, ErrRollbackFailed):
		return Classified{ClassRollback, "app.rollback_failed",
			"xm больше ничего не меняет, пока откат не выполнен: повторите любую команду службы, откат повторится при запуске; " +
				"не помогло — снимок для ручного возврата лежит в /var/lib/xm/backups"}
	case errors.Is(err, ErrRolledBack):
		return Classified{ClassFail, "app.rolled_back", "изменение не применено, прежнее состояние возвращено; причина указана выше"}
	default:
		return Classified{ClassFail, "app.failed", "причина указана выше"}
	}
}
