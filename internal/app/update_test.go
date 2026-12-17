package app

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/platform"
	"github.com/grokki91/xray_core/internal/store"
)

const vOld = "26.9.30" // версия старше предыдущей: после обновления удаляется

// installedOn — установка на v1; выложенная v2 убрана, чтобы обновление выложило её из архива
// источника; рядом лежит устаревшая vOld.
func installedOn(t *testing.T) *sys {
	t.Helper()
	s := newSys(t)
	if err := s.app.Apply(ctx(t), Change{Reason: "install", State: stateOf("phone"), Unit: unit1}); err != nil {
		t.Fatal(err)
	}
	if err := s.f.FS().RemoveTree(platform.CoreDir + "/" + v2); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{vOld, "foreign"} {
		if err := os.MkdirAll(s.f.Path(platform.CoreDir+"/"+d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.rel.tag, s.rel.archive = "v"+v2, release(t)
	return s
}

func coreDirs(t *testing.T, s *sys) []string {
	t.Helper()
	names, err := s.f.FS().ReadDir(platform.CoreDir)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(names, func(n string) bool { return n == "current" })
}

func TestUpdateSwitchesRecordsAndPrunes(t *testing.T) {
	s := installedOn(t)
	res, err := s.app.Update(ctx(t), UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Current != v1 || res.Target != v2 || !res.InRange || res.Unchecked == "" {
		t.Fatalf("итог: %+v", res)
	}
	got := s.snap(t)
	// Удалена только vOld: активная, предыдущая, current и чужое имя на месте.
	if got.current != v2 || !got.active || got.tx {
		t.Fatalf("после обновления: %+v", got)
	}
	st, err := s.app.s.Store.Load()
	if err != nil || st.Core.Version != v2 || st.Core.Previous != v1 {
		t.Fatalf("состояние: %+v %v", st.Core, err)
	}
	if dirs := coreDirs(t, s); !slices.Equal(dirs, []string{v1, v2, "foreign"}) {
		t.Fatalf("версии на диске: %v", dirs)
	}
	// status без сети видит, что новее в диапазоне нет.
	stat, err := s.app.Status(ctx(t))
	if err != nil || stat.Update.Version != "" || stat.Update.Checked == "" {
		t.Fatalf("status.update: %+v %v", stat.Update, err)
	}
}

// Провал контроля — автоматический откат: current и состояние прежние, версии не удалены.
func TestUpdateControlFailureRollsBack(t *testing.T) {
	s := installedOn(t)
	before := s.snap(t)
	s.restartListens = append(make([]bool, s.nRestart), false) // следующий перезапуск порт не поднимает
	for i := range s.nRestart {
		s.restartListens[i] = true
	}
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); !errors.Is(err, ErrRolledBack) {
		t.Fatalf("нужен откат: %v", err)
	}
	after := s.snap(t)
	if after.current != v1 || !after.active || after.tx || string(after.state) != string(before.state) {
		t.Fatalf("после отката: %+v", after)
	}
	if dirs := coreDirs(t, s); !slices.Contains(dirs, vOld) {
		t.Fatalf("при провале удалены версии: %v", dirs)
	}
}

// Провал `xray run -test` новой версией — служба не тронута.
func TestUpdateValidateFailureKeepsService(t *testing.T) {
	s := installedOn(t)
	restarts := s.restarts
	s.controlExits = []int{23} // после установки `run -test` отвечает из controlExits
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); err == nil {
		t.Fatal("конфигурация отвергнута, а обновление прошло")
	}
	if got := s.snap(t); got.current != v1 || s.restarts != restarts {
		t.Fatalf("служба тронута: %+v, перезапусков %d", got, s.restarts-restarts)
	}
}

// С NoWait (панель) обновление и проверка не ждут блокировку, которую держит другая команда: сразу
// ErrBusy класса busy, без сети и без изменений (ADR-0050).
func TestUpdateNoWaitBusy(t *testing.T) {
	s := installedOn(t)
	before := s.snap(t)
	unlock, err := s.app.s.Store.Lock(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, updErr := s.app.Update(NoWait(ctx(t)), UpdateOptions{})
	_, checkErr := s.app.Update(NoWait(ctx(t)), UpdateOptions{Check: true})
	unlock()
	for _, err := range []error{updErr, checkErr} {
		if c := Classify(err); !errors.Is(err, ErrBusy) || c.Class != ClassBusy {
			t.Fatalf("ждали ErrBusy: %v %+v", err, c)
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("NoWait ждал блокировку %v", d)
	}
	if s.rel.fetches != 0 || !s.snap(t).equal(before) {
		t.Fatalf("под чужой блокировкой: загрузок %d, система изменена: %v", s.rel.fetches, !s.snap(t).equal(before))
	}
	if res, err := s.app.Update(NoWait(ctx(t)), UpdateOptions{}); err != nil || !res.Updated {
		t.Fatalf("свободная блокировка: %+v %v", res, err)
	}
}

func TestUpdateCheckChangesNothing(t *testing.T) {
	s := installedOn(t)
	before := s.snap(t)
	res, err := s.app.Update(ctx(t), UpdateOptions{Check: true})
	if err != nil || res.Updated || res.Target != v2 || s.rel.fetches != 0 {
		t.Fatalf("%+v %v загрузок %d", res, err, s.rel.fetches)
	}
	if !s.snap(t).equal(before) {
		t.Fatal("--check изменил систему")
	}
	stat, err := s.app.Status(ctx(t))
	if err != nil || stat.Update.Version != v2 {
		t.Fatalf("status не показал доступную версию: %+v %v", stat.Update, err)
	}
}

func TestUpdateHoldChangesNothing(t *testing.T) {
	s := installedOn(t)
	if err := s.app.Apply(ctx(t), Change{Reason: "hold", Edit: func(st store.State) (store.State, error) {
		st.Core.Hold = true
		return st, nil
	}}); err != nil {
		t.Fatal(err)
	}
	before := s.snap(t)
	for _, o := range []UpdateOptions{{}, {To: v2}} {
		res, err := s.app.Update(ctx(t), o)
		if err != nil || !res.Held || res.Updated {
			t.Fatalf("%+v: %+v %v", o, res, err)
		}
	}
	if !s.snap(t).equal(before) || s.rel.fetches != 0 {
		t.Fatal("удержание не соблюдено")
	}
}

// Latest новее диапазона: ставится верхняя граница, запрошенная по тегу.
func TestUpdatePicksRangeMaxWhenLatestNewer(t *testing.T) {
	s := installedOn(t)
	s.rel.tag = "v99.0.0"
	res, err := s.app.Update(ctx(t), UpdateOptions{Check: true})
	if err != nil || res.Target != v2 || res.Latest != "99.0.0" || !slices.Equal(s.rel.tags, []string{v2}) {
		t.Fatalf("%+v %v теги %v", res, err, s.rel.tags)
	}
}

// --to вне списка закреплённых — отказ до сети, ничего не изменено (ADR-0055); прежде ставилась
// с пометкой in_range=false.
func TestUpdateToOutsideRange(t *testing.T) {
	s := installedOn(t)
	before := s.snap(t)
	for _, to := range []string{"v99.0.0", "26.11.1"} {
		if _, err := s.app.Update(ctx(t), UpdateOptions{To: to}); !errors.Is(err, ErrInput) || !strings.Contains(err.Error(), "26.11.9") {
			t.Fatalf("--to %s: %v", to, err)
		}
	}
	if len(s.rel.tags)+s.rel.latestCalls != 0 || !before.equal(s.snap(t)) {
		t.Fatal("версия вне списка дошла до сети или изменила систему")
	}
	if _, ok, _ := s.app.s.Checks.Load(); ok {
		t.Fatal("--to записал итог проверки")
	}
}

func TestUpdateRejectsInput(t *testing.T) {
	s := installedOn(t)
	for _, to := range []string{"latest", "1.2", "1.2.3/../4", "v1.2.3\n"} {
		if _, err := s.app.Update(ctx(t), UpdateOptions{To: to}); !errors.Is(err, ErrInput) {
			t.Errorf("--to %q: %v", to, err)
		}
	}
	if len(s.rel.tags)+s.rel.latestCalls != 0 {
		t.Fatal("неверный ввод дошёл до сети")
	}
}

func TestUpdateNotInstalled(t *testing.T) {
	s := fresh(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("%v", err)
	}
}

// install выбирает версию тем же правилом, что update: latest новее диапазона — верхняя граница.
func TestInstallPicksRangeMax(t *testing.T) {
	s := fresh(t)
	s.rel.tag = "v99.0.0"
	res, err := s.app.Install(ctx(t), okOpts)
	if err != nil || res.Xray != v2 || !slices.Equal(s.rel.tags, []string{v2}) {
		t.Fatalf("%+v %v теги %v", res, err, s.rel.tags)
	}
}

// Повторное обновление на ту же версию ничего не удаляет и не меняет.
func TestUpdateSameVersionChangesNothing(t *testing.T) {
	s := installedOn(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	before := s.snap(t)
	res, err := s.app.Update(ctx(t), UpdateOptions{})
	if err != nil || res.Updated || !s.snap(t).equal(before) {
		t.Fatalf("%+v %v", res, err)
	}
	if dirs := coreDirs(t, s); !slices.Equal(dirs, []string{v1, v2, "foreign"}) {
		t.Fatalf("версии: %v", dirs)
	}
}

// --rollback возвращает предыдущую версию той же транзакцией: current, состояние и версии на
// диске меняются местами, каталоги не удаляются, загрузки нет.
func TestUpdateRollbackSwitchesBack(t *testing.T) {
	s := installedOn(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	fetches := s.rel.fetches
	res, err := s.app.Update(ctx(t), UpdateOptions{Rollback: true})
	if err != nil || !res.Updated || res.Current != v2 || res.Target != v1 || res.Latest != "" {
		t.Fatalf("%+v %v", res, err)
	}
	if got := s.snap(t); got.current != v1 || !got.active || got.tx {
		t.Fatalf("после отката: %+v", got)
	}
	st, err := s.app.s.Store.Load()
	if err != nil || st.Core.Version != v1 || st.Core.Previous != v2 {
		t.Fatalf("состояние: %+v %v", st.Core, err)
	}
	if dirs := coreDirs(t, s); !slices.Equal(dirs, []string{v1, v2, "foreign"}) || s.rel.fetches != fetches || s.rel.latestCalls+len(s.rel.tags) > 2 {
		t.Fatalf("версии %v, загрузок %d", dirs, s.rel.fetches-fetches)
	}
}

// Провал контроля на предыдущей версии — автоматический возврат на активную.
func TestUpdateRollbackControlFailure(t *testing.T) {
	s := installedOn(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	before := s.snap(t)
	s.restartListens = append(make([]bool, s.nRestart), false)
	for i := range s.nRestart {
		s.restartListens[i] = true
	}
	if _, err := s.app.Update(ctx(t), UpdateOptions{Rollback: true}); !errors.Is(err, ErrRolledBack) {
		t.Fatalf("нужен откат: %v", err)
	}
	if after := s.snap(t); after.current != v2 || string(after.state) != string(before.state) || after.tx {
		t.Fatalf("после провала: %+v", after)
	}
}

// Нет предыдущей версии в состоянии или на диске — отказ без изменений.
func TestUpdateRollbackWithoutPrevious(t *testing.T) {
	s := installedOn(t)
	before := s.snap(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{Rollback: true}); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("%v", err)
	}
	if err := s.app.Apply(ctx(t), Change{Reason: "same", Edit: func(st store.State) (store.State, error) {
		st.Core.Previous = st.Core.Version
		return st, nil
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.app.Update(ctx(t), UpdateOptions{Rollback: true}); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("предыдущая совпадает с активной: %v", err)
	}
	if _, err := s.app.Update(ctx(t), UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.f.FS().RemoveTree(platform.CoreDir + "/" + v1); err != nil {
		t.Fatal(err)
	}
	mid := s.snap(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{Rollback: true}); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("каталога нет: %v", err)
	}
	if !s.snap(t).equal(mid) || before.current != v1 {
		t.Fatal("отказ изменил систему")
	}
}

func TestUpdateRollbackExclusiveFlags(t *testing.T) {
	s := installedOn(t)
	for _, o := range []UpdateOptions{{Rollback: true, Check: true}, {Rollback: true, To: v2}} {
		if _, err := s.app.Update(ctx(t), o); !errors.Is(err, ErrInput) {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// --to ниже границы безопасности — отказ до сети, система не меняется (ADR-0051).
func TestUpdateToBelowSecurityFloorRefused(t *testing.T) {
	s := installedOn(t)
	before := s.snap(t)
	for _, o := range []UpdateOptions{{To: "26.10.21"}, {To: "v26.10.30", Check: true}} {
		if _, err := s.app.Update(ctx(t), o); !errors.Is(err, ErrInsecureVersion) {
			t.Fatalf("%+v: %v", o, err)
		}
	}
	if len(s.rel.tags)+s.rel.latestCalls+s.rel.fetches != 0 || !s.snap(t).equal(before) {
		t.Fatal("отказ дошёл до сети или изменил систему")
	}
}

// --rollback на предыдущую версию ниже границы безопасности — отказ без изменений.
func TestUpdateRollbackBelowSecurityFloorRefused(t *testing.T) {
	s := installedOn(t)
	if err := os.MkdirAll(s.f.Path(platform.CoreDir+"/26.10.21"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.app.Apply(ctx(t), Change{Reason: "old", Edit: func(st store.State) (store.State, error) {
		st.Core.Previous = "26.10.21"
		return st, nil
	}}); err != nil {
		t.Fatal(err)
	}
	before := s.snap(t)
	if _, err := s.app.Update(ctx(t), UpdateOptions{Rollback: true}); !errors.Is(err, ErrInsecureVersion) {
		t.Fatalf("%v", err)
	}
	if !s.snap(t).equal(before) {
		t.Fatal("отказ изменил систему")
	}
}
