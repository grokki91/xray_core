// Пакет app — сценарии использования. Единственный слой, который знает порядок шагов:
// изменение системы — транзакция со снимком и откатом (ADR-0005, ADR-0023). О терминале и HTTP
// не знает; к platform не обращается — только через менеджеры.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/grokki91/xray_core/internal/backup"
	"github.com/grokki91/xray_core/internal/config"
	"github.com/grokki91/xray_core/internal/core"
	"github.com/grokki91/xray_core/internal/diag"
	"github.com/grokki91/xray_core/internal/logging"
	"github.com/grokki91/xray_core/internal/network"
	"github.com/grokki91/xray_core/internal/profile"
	"github.com/grokki91/xray_core/internal/security"
	"github.com/grokki91/xray_core/internal/server"
	"github.com/grokki91/xray_core/internal/store"
	"github.com/grokki91/xray_core/internal/update"
)

var (
	// ErrRolledBack — изменение не применено: на каком-то шаге случился сбой, система возвращена
	// к исходному состоянию и проверена. Код выхода 1.
	ErrRolledBack = errors.New("изменение не применено, прежнее состояние возвращено")
	// ErrRollbackFailed — откат не удался или его результат не прошёл контроль. Код выхода 5:
	// xm больше ничего не меняет, пока владелец не разберётся.
	ErrRollbackFailed = errors.New("откат не удался")
)

const (
	defaultControlTimeout = 30 * time.Second
	rollbackTimeout       = 2 * time.Minute
)

// Services — менеджеры, из которых собирается транзакция; создаёт их cmd/xm.
type Services struct {
	Store   *store.Store
	Backup  *backup.Manager
	Config  *config.Manager
	Core    *core.Manager
	Server  *server.Manager
	Logging *logging.Manager
	Profile *profile.Manager
	// Network — сетевые факты и правило UFW (ADR-0041).
	Network *network.Manager
	// Security — базовая защита в начале каждой транзакции и ключи установки.
	Security *security.Manager
	// Self — релизы и бинарник самого xm (`xm update --self`, ADR-0045).
	Self Self
	// Releases — источник релизов Xray для установки.
	Releases Releases
	// Checks — итог последней проверки обновления: пишет Update, читает Status.
	Checks *update.Checks
	// Redactor — реестр редактора: значения состояния регистрируются сразу, как app их узнал.
	Redactor Redactor
	XM       string           // версия xm — в манифест снимка
	Now      func() time.Time // часы платформы
	// Host — платформа для измерений набора control, которым нужны процесс и сеть
	// (самопроверка, ADR-0032): app сам platform не импортирует.
	Host diag.Host
	// ControlTimeout — срок контроля после перезапуска; ноль — 30 секунд.
	ControlTimeout time.Duration
}

// App — прикладной слой.
type App struct{ s Services }

// New создаёт слой поверх менеджеров.
func New(s Services) *App {
	if s.ControlTimeout == 0 {
		s.ControlTimeout = defaultControlTimeout
	}
	return &App{s}
}

// Change — одно изменение системы.
type Change struct {
	Reason string           // причина снимка: [a-z0-9-]
	State  store.State      // новое состояние; поле Applied заполняет транзакция
	Unit   *server.UnitSpec // nil — юнит не меняется
	Core   core.Version     // пусто — ядро не меняется; иначе версия уже выложена (core.Stage)
	// Edit — изменение поверх текущего состояния, вычисляется под блокировкой: чтение и запись
	// не разделены, параллельная команда не потеряет чужое изменение. Задан Edit — State не
	// используется, а установка должна быть (иначе ErrNotInstalled).
	Edit func(store.State) (store.State, error)
	// Restore — восстановление из снимка: новое состояние целиком, вычисляется под блокировкой.
	// Текущее состояние может быть повреждено — ради этого и восстанавливают: ошибка его чтения
	// не отказ (prev — nil), снимок транзакции снимает его как есть. Состояния нет совсем —
	// ErrNotInstalled. Задан Restore — State, Edit и Create не задаются.
	Restore func(prev *store.State) (store.State, error)
	// Create — установка: состояния быть не должно, иначе ErrInstalled. Проверка идёт под
	// блокировкой: две одновременные установки не перезапишут друг друга.
	Create bool
	// UFWPort — порт, для которого транзакция добавляет правило UFW (ADR-0041); 0 — не
	// добавляет. Правило входит в журнал, и откат его снимает.
	UFWPort int
	// XMReplaced — бинарник xm уже заменён (`self-apply`, ADR-0045): откат возвращает прежний.
	XMReplaced bool
}

// Apply выполняет изменение транзакцией: блокировка → базовая защита → (откат незавершённой) →
// отрисовка → снимок → журнал → проверка `xray run -test` → ядро, юнит, конфигурация, состояние →
// перезапуск → контроль → фиксация. Сбой после журнала — откат; результат отката проверяется.
// Службу, которую владелец остановил, транзакция не запускает: изменение вступит в силу после
// `xm start` (ADR-0025). Срок у ctx обязателен (его требует platform).
func (a *App) Apply(ctx context.Context, ch Change) error {
	unlock, err := a.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return a.apply(ctx, ch)
}

// ErrBusy — блокировку состояния держит другая команда, а вызов просил не ждать (NoWait).
var ErrBusy = errors.New("другая команда xm уже меняет систему")

type noWaitKey struct{}

// NoWait помечает ctx: сценарий не ждёт блокировку состояния, занята — ErrBusy (API панели,
// ADR-0049). Без пометки блокировка ждётся до срока ctx, как у команд CLI.
func NoWait(ctx context.Context) context.Context { return context.WithValue(ctx, noWaitKey{}, true) }

// IsNoWait — помечен ли ctx через NoWait.
func IsNoWait(ctx context.Context) bool { return ctx.Value(noWaitKey{}) != nil }

// busyWait — сколько вызов с NoWait пробует взять свободную блокировку: flock берётся сразу,
// ожидание здесь — только шаг опроса platform, а не очередь за другой командой.
const busyWait = 100 * time.Millisecond

// lock берёт блокировку состояния: с NoWait — без ожидания другой команды.
func (a *App) lock(ctx context.Context) (func(), error) {
	if !IsNoWait(ctx) {
		unlock, err := a.s.Store.Lock(ctx)
		if err != nil {
			return nil, fmt.Errorf("блокировка: %w", err)
		}
		return unlock, nil
	}
	lctx, cancel := context.WithTimeout(ctx, busyWait)
	defer cancel()
	unlock, err := a.s.Store.Lock(lctx)
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("блокировка: %w", err)
	}
	return unlock, nil
}

// apply — Apply под блокировкой, которую уже взял вызывающий (сценарий, которому решение до
// транзакции нужно под той же блокировкой, — update).
func (a *App) apply(ctx context.Context, ch Change) (err error) {
	// Каталоги и права по манифесту нужны снимку и журналу; чужие права не исправляются молча,
	// поэтому сбой здесь — отказ до всякого изменения (docs/security/policy.md §2).
	if err := a.s.Security.EnsureBaseline(ctx); err != nil {
		return err
	}
	if _, err := a.recover(ctx); err != nil {
		return err
	}

	// До первого изменения: всё, что можно проверить без записи.
	prev, hadState, err := a.loadPrev()
	if err != nil && ch.Restore == nil {
		return err
	}
	if ch.Restore != nil {
		if ch.Edit != nil || ch.Create || ch.State.SchemaVersion != 0 {
			return errors.New("восстановление задаёт ещё State, Edit или Create")
		}
		var p *store.State
		switch {
		case err == nil && !hadState:
			return ErrNotInstalled
		case err == nil:
			p = &prev
		default:
			// Порт прежнего состояния неизвестен: откат вернёт файлы, а службу оставит
			// остановленной (PortBefore 0, ADR-0023).
			a.s.Logging.Logger().Warn("текущее состояние не читается, восстановление поверх него", "причина", err.Error())
		}
		hadState = p != nil
		if ch.State, err = ch.Restore(p); err != nil {
			return err
		}
	}
	if ch.Create && hadState {
		return ErrInstalled
	}
	if ch.Edit != nil {
		if ch.State.SchemaVersion != 0 {
			return errors.New("изменение задаёт и State, и Edit")
		}
		if !hadState {
			return ErrNotInstalled
		}
		if ch.State, err = ch.Edit(prev); err != nil {
			return err
		}
	}
	// Служебный клиент самопроверки (ADR-0032): пустой id заполняет любая транзакция, в том
	// числе установка и первая после миграции.
	if ch.State.Selftest.ID == "" {
		if ch.State.Selftest.ID, err = a.s.Security.NewClientID(); err != nil {
			return err
		}
	}
	// Свой shortId самопроверки (ADR-0054): пустой — после установки или миграции 4 → 5.
	if ch.State.Selftest.ShortID == "" {
		if ch.State.Selftest.ShortID, err = a.s.Security.NewShortID(); err != nil {
			return err
		}
		// Совпадение с профилем — сбой источника случайности, как повтор UUID.
		for _, p := range ch.State.Profiles {
			if p.ShortID == ch.State.Selftest.ShortID {
				return errors.New("shortId самопроверки совпал с shortId профиля")
			}
		}
	}
	// Версия xm, применившая транзакцию (ADR-0045): правила отрисовки — её.
	ch.State.XM.Version = a.s.XM
	a.register(ch.State)
	coreBefore, err := a.s.Core.Current(ctx)
	if err != nil {
		return err
	}
	version := coreBefore
	if ch.Core != "" {
		version = ch.Core
	}
	if version == "" {
		return errors.New("нет версии Xray: сначала установить ядро")
	}
	st := ch.State
	rendered, err := a.s.Config.Render(st, json.RawMessage(a.s.Logging.XraySection()))
	if err != nil {
		return err
	}
	st.Applied = store.Applied{ConfigSHA256: rendered.SHA256, At: a.s.Now().UTC()}

	unitBefore, err := a.s.Server.Unit()
	if err != nil {
		return err
	}
	status, err := a.s.Server.Service().Status(ctx)
	if err != nil {
		return err
	}
	tx := store.Tx{CoreBefore: string(coreBefore), UnitBefore: unitBefore, WasActive: status.Active == "active", Started: a.s.Now().UTC(), UFWPort: ch.UFWPort, XMReplaced: ch.XMReplaced}
	// Запускаем службу, что работала, и службу новой установки; остановленную владельцем — нет.
	run := tx.WasActive || unitBefore == nil
	if hadState {
		tx.PortBefore = prev.Server.Port
	}

	snap, err := a.s.Backup.Create(ctx, ch.Reason, backup.Meta{XM: a.s.XM, Xray: string(coreBefore)})
	if err != nil {
		return fmt.Errorf("снимок: %w", err)
	}
	tx.Snapshot = snap.ID
	if err := a.s.Store.WriteTx(tx); err != nil {
		return fmt.Errorf("журнал транзакции: %w", err)
	}

	if err := a.change(ctx, ch, st, rendered, version, coreBefore, run); err != nil {
		return a.fail(ctx, tx, err)
	}
	if err := a.s.Store.ClearTx(); err != nil {
		return fmt.Errorf("фиксация: %w", err)
	}
	// Изменение уже зафиксировано: сбой хранения его не отменяет, а повторится при следующем.
	if err := a.s.Backup.Prune(ctx, backup.Auto, backup.AutoKeep); err != nil {
		a.s.Logging.Logger().Warn("старые снимки не удалены", "причина", err.Error())
	}
	return nil
}

// change — шаги 4–7 ADR-0005: после журнала любой сбой откатывается вызывающим.
func (a *App) change(ctx context.Context, ch Change, st store.State, r config.Rendered, version, coreBefore core.Version, run bool) error {
	path, err := a.s.Config.Stage(r)
	if err != nil {
		return err
	}
	// Кандидат с секретами нужен только проверке: убираем сразу, а не в конце.
	err = a.s.Core.Validate(ctx, version, path)
	if uerr := a.s.Config.Unstage(); err == nil {
		err = uerr
	}
	if err != nil {
		return err
	}
	if version != coreBefore {
		if err := a.s.Core.Activate(ctx, version); err != nil {
			return err
		}
	}
	if ch.Unit != nil {
		if err := a.s.Server.InstallUnit(ctx, *ch.Unit); err != nil {
			return err
		}
	}
	if err := a.s.Config.Write(ctx, r); err != nil {
		return err
	}
	if err := a.s.Store.Save(st); err != nil {
		return err
	}
	if ch.UFWPort != 0 {
		if err := a.s.Network.AllowPort(ctx, ch.UFWPort); err != nil {
			return err
		}
	}
	if !run {
		return nil
	}
	svc := a.s.Server.Service()
	if err := svc.Restart(ctx); err != nil {
		return err
	}
	// Самопроверка — только здесь, в контроле изменения (ADR-0033).
	return a.control(ctx, st.Server.Port, true)
}

// control — контроль после перезапуска: служба активна и порт слушается (ожидание запуска), затем
// набор control движка diag. Исход набора, отличный от ok, — непройденный контроль и откат
// (ADR-0024). У каждого шага свой срок ControlTimeout: ожидание запуска не отнимает время у
// `xray run -test`.
func (a *App) control(ctx context.Context, port int, selftest bool) error {
	svc := a.s.Server.Service()
	rctx, cancel := context.WithTimeout(ctx, a.s.ControlTimeout)
	defer cancel()
	if err := svc.CheckRunning(rctx, port); err != nil {
		return err
	}
	r, err := a.controlReport(ctx, port, selftest)
	if err != nil {
		return err
	}
	return controlErr(r)
}

// controlReport прогоняет набор control движка diag. Тот же прогон — вердикт `xm status`
// (ADR-0024): одна реализация проверок. Свой срок ControlTimeout.
func (a *App) controlReport(ctx context.Context, port int, selftest bool) (diag.Report, error) {
	svc := a.s.Server.Service()
	ctx, cancelSet := context.WithTimeout(ctx, a.s.ControlTimeout)
	defer cancelSet()
	var st *diag.SelftestDeps
	if selftest {
		st = &diag.SelftestDeps{Host: a.s.Host, Socket: diag.SelftestSocket, Start: a.startSelftestClient}
	}
	e, err := diag.NewControl(diag.ControlDeps{
		Service: svc,
		Net:     svc,
		Port:    func(context.Context) (int, error) { return port, nil }, // тот же порт, что у CheckRunning
		Validate: func(ctx context.Context) (bool, error) {
			err := a.s.Core.ValidateCurrent(ctx, config.Path)
			if errors.Is(err, core.ErrConfig) {
				return false, nil
			}
			return err == nil, err
		},
		Selftest: st,
	})
	if err != nil {
		return diag.Report{}, fmt.Errorf("%w: %w", server.ErrControl, err)
	}
	r, err := e.Run(ctx, diag.SetControl)
	if err != nil {
		return diag.Report{}, fmt.Errorf("%w: %w", server.ErrControl, err)
	}
	return r, nil
}

// startSelftestClient запускает клиента самопроверки из действующего состояния: конфигурация —
// config.RenderClient, процесс — core.StartClient (ADR-0032). Состояние читается с диска: к
// контролю оно уже записано, а после отката — восстановлено.
func (a *App) startSelftestClient(ctx context.Context) (diag.Process, error) {
	st, err := a.s.Store.Load()
	if err != nil {
		return nil, err
	}
	if st.Selftest.ID == "" || st.Selftest.ShortID == "" {
		return nil, errors.New("в состоянии нет служебного клиента самопроверки")
	}
	r, err := a.s.Config.RenderClient(st, st.Selftest.ID, st.Selftest.ShortID, diag.SelftestSocket)
	if err != nil {
		return nil, err
	}
	p, err := a.s.Core.StartClient(ctx, r.Data)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// controlErr — ошибка по отчёту набора control; ok — nil. skip контроль не проваливает: без
// проваленной зависимости он значит «не измерено» (самопроверка при недоступном адресе,
// ADR-0033), а с проваленной зависимость сама даёт fail или error. Текст — названия и причины проверок,
// без значений измерений.
func controlErr(r diag.Report) error {
	if r.Summary.Fail+r.Summary.Error == 0 {
		return nil
	}
	if f := r.Cause(); f != nil {
		return fmt.Errorf("%w: %s (%s)", server.ErrControl, f.Title, strings.Join(f.Actions, "; "))
	}
	for _, o := range r.Observations {
		if o.Status == diag.StatusFail || o.Status == diag.StatusError {
			return fmt.Errorf("%w: проверка %s: %s %s", server.ErrControl, o.Check, o.Status, o.Reason)
		}
	}
	return server.ErrControl
}

// fail откатывает транзакцию после сбоя cause и сводит итог в одну из двух ошибок.
func (a *App) fail(ctx context.Context, tx store.Tx, cause error) error {
	a.s.Logging.Logger().Error("транзакция не прошла, откат", "причина", cause.Error())
	if err := a.rollback(ctx, tx); err != nil {
		return fmt.Errorf("%w: %w (причина отката: %w)", ErrRollbackFailed, err, cause)
	}
	return fmt.Errorf("%w: %w", ErrRolledBack, cause)
}

func (a *App) loadPrev() (st store.State, had bool, err error) {
	st, err = a.s.Store.Load()
	if errors.Is(err, store.ErrNoState) {
		return store.State{}, false, nil
	}
	if err != nil {
		return store.State{}, false, fmt.Errorf("состояние: %w", err)
	}
	a.register(st)
	return st, true, nil
}

// Redactor — реестр точных значений редактора (kind — вид значения: key, short-id, server-ip,
// domain). Нужен, чтобы шаблоны не были единственной защитой: shortId шаблон не ловит. JSON —
// копия значения, каждая строка которой прошла редактор (отчёт диагностики).
type Redactor interface {
	Register(kind, value string)
	JSON(v any) (any, error)
}

// register вносит в редактор секреты и данные установки из состояния.
func (a *App) register(st store.State) {
	r := a.s.Redactor
	for _, in := range st.Inbounds {
		r.Register("key", in.Reality.PrivateKey)
		r.Register("key", in.Reality.PublicKey)
		for _, n := range in.Reality.ServerNames {
			r.Register("domain", n)
		}
	}
	for _, p := range st.Profiles {
		r.Register("uuid", p.ID)
		r.Register("short-id", p.ShortID)
	}
	r.Register("uuid", st.Selftest.ID)
	r.Register("short-id", st.Selftest.ShortID)
	ad := st.Server.Addresses
	r.Register("server-ip", ad.IPv4)
	r.Register("server-ip", ad.IPv6)
	r.Register("domain", ad.Domain)
}

// Recover откатывает незавершённую транзакцию, если следующий запуск xm её нашёл
// (ADR-0005). Возвращает, был ли откат.
func (a *App) Recover(ctx context.Context) (bool, error) {
	unlock, err := a.s.Store.Lock(ctx)
	if err != nil {
		return false, fmt.Errorf("блокировка: %w", err)
	}
	defer unlock()
	return a.recover(ctx)
}

func (a *App) recover(ctx context.Context) (bool, error) {
	tx, ok, err := a.s.Store.ReadTx()
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrRollbackFailed, err)
	}
	if !ok {
		return false, nil
	}
	a.s.Logging.Logger().Warn("найдена незавершённая транзакция, откат", "снимок", tx.Snapshot)
	if err := a.rollback(ctx, tx); err != nil {
		return false, fmt.Errorf("%w: %w", ErrRollbackFailed, err)
	}
	return true, nil
}

// rollback возвращает систему к снимку и журналу: служба останавливается, возвращаются ядро,
// юнит, состояние и конфигурация; служба, что работала, поднимается и проходит контроль.
// Отмена ctx откат не прерывает: он идёт под собственным сроком.
func (a *App) rollback(ctx context.Context, tx store.Tx) error {
	if err := a.rollbackSystem(ctx, tx); err != nil {
		return err
	}
	// Прежний бинарник xm — после снятия журнала (ADR-0045): старый xm журнала с полем
	// xm_replaced не читает; обрыв между шагами оставляет новый xm над прежним состоянием, а его
	// он читает миграцией.
	if tx.XMReplaced {
		if err := a.s.Self.Restore(); err != nil {
			return fmt.Errorf("прежний xm: %w", err)
		}
	}
	return nil
}

// rollbackSystem — откат всего, кроме бинарника xm, со снятием журнала.
func (a *App) rollbackSystem(ctx context.Context, tx store.Tx) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
	defer cancel()
	arch, err := a.s.Backup.Read(ctx, tx.Snapshot)
	if err != nil {
		return fmt.Errorf("снимок %s: %w", tx.Snapshot, err)
	}
	svc := a.s.Server.Service()
	st, err := svc.Status(ctx)
	if err != nil {
		return err
	}
	if st.Loaded && st.Active != "inactive" {
		if err := svc.Stop(ctx); err != nil {
			return err
		}
	}
	if tx.CoreBefore != "" {
		before := core.Version(tx.CoreBefore)
		cur, err := a.s.Core.Current(ctx)
		if err != nil {
			return err
		}
		if cur != before {
			if err := a.s.Core.Activate(ctx, before); err != nil {
				return err
			}
		}
	}
	if err := a.s.Server.RestoreUnit(ctx, tx.UnitBefore); err != nil {
		return err
	}
	if err := a.s.Store.Restore(arch.State); err != nil {
		return err
	}
	if arch.Config != nil {
		err = a.s.Config.Write(ctx, config.Rendered{Data: arch.Config})
	} else {
		err = a.s.Config.Remove()
	}
	if err != nil {
		return err
	}
	if err := a.s.Config.Unstage(); err != nil {
		return err
	}
	// Снимается после возврата состояния, конфигурации и юнита: сбой ufw не оставляет их
	// полуоткаченными. Правило UFW, которое транзакция собиралась добавить: до неё его не было (добавляют только
	// при отсутствии), поэтому снимается безусловно; отсутствие правила — не ошибка (ADR-0041).
	if tx.UFWPort != 0 {
		if err := a.s.Network.RevokePort(ctx, tx.UFWPort); err != nil {
			return err
		}
	}

	if tx.UnitBefore != nil && tx.WasActive {
		// Службы без состояния не бывает; порта нет — поднимать и проверять нечего, служба
		// остаётся остановленной (ADR-0023).
		if tx.PortBefore == 0 {
			return a.s.Store.ClearTx()
		}
		if err := svc.Restart(ctx); err != nil {
			return err
		}
		if err := a.control(ctx, tx.PortBefore, false); err != nil {
			return fmt.Errorf("после отката: %w", err)
		}
	}
	return a.s.Store.ClearTx()
}
