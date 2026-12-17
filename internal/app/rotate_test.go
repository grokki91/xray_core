package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/store"
)

// Смена ключей (A11) одной транзакцией: новый ключ REALITY, новые служебный shortId и shortId
// каждого профиля, включённого и выключенного; профили и их идентификаторы остаются. Прежних
// значений нет ни в состоянии, ни в конфигурации — прежние ссылки не проходят REALITY.
func TestRotateKeys(t *testing.T) {
	s := installed(t)
	for _, n := range []string{"phone", "laptop"} {
		if _, err := s.app.ProfileAdd(ctx(t), n, ShareOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// Выключенный профиль — правкой состояния: команды выключения нет, а смена его не пропускает.
	if err := s.app.Apply(ctx(t), Change{Reason: "test", Edit: func(st store.State) (store.State, error) {
		st.Profiles[1].Enabled = false
		return st, nil
	}}); err != nil {
		t.Fatal(err)
	}
	before, err := s.app.s.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	restarts := s.restarts
	if err := s.app.RotateKeys(ctx(t)); err != nil {
		t.Fatal(err)
	}
	after, err := s.app.s.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.restarts == restarts || s.snap(t).tx {
		t.Fatal("смена не применена транзакцией")
	}
	b, a := before.Inbounds[0].Reality, after.Inbounds[0].Reality
	old := append([]string{b.PrivateKey, b.PublicKey}, b.ShortIDs...)
	if a.PrivateKey == b.PrivateKey || a.PublicKey == b.PublicKey || len(a.ShortIDs) != 1 || slices.Contains(b.ShortIDs, a.ShortIDs[0]) {
		t.Fatalf("ключ или служебный shortId не сменён: %+v", a)
	}
	seen := map[string]bool{a.ShortIDs[0]: true}
	if len(after.Profiles) != len(before.Profiles) {
		t.Fatalf("профилей %d, было %d", len(after.Profiles), len(before.Profiles))
	}
	for i, p := range after.Profiles {
		q := before.Profiles[i]
		old = append(old, q.ShortID)
		if p.Name != q.Name || p.ID != q.ID || p.Enabled != q.Enabled || !p.Created.Equal(q.Created) {
			t.Errorf("профиль изменён сверх shortId: %+v → %+v", q, p)
		}
		if p.ShortID == q.ShortID || seen[p.ShortID] {
			t.Errorf("shortId профиля %s не сменён или повторяется", p.Name)
		}
		seen[p.ShortID] = true
	}
	cfg := readConfig(t, s)
	for _, v := range old {
		if strings.Contains(cfg, v) {
			t.Errorf("прежнее значение в конфигурации: %s", v)
		}
	}
	// Канарейка: новые ключи и shortId — в редакторе.
	for _, v := range append([]string{a.PrivateKey, a.PublicKey, a.ShortIDs[0]}, after.Profiles[0].ShortID, after.Profiles[1].ShortID) {
		if got := s.reg.Text("сбой: " + v); strings.Contains(got, v) {
			t.Errorf("новое значение не в редакторе: %q", got)
		}
	}
	if got, _ := s.app.ProfileShow(ctx(t), "phone", ShareOptions{}); !strings.Contains(got.Links[0].URI, "sid="+after.Profiles[0].ShortID) ||
		!strings.Contains(got.Links[0].URI, "pbk="+a.PublicKey) {
		t.Fatalf("ссылка не новая: %s", got.Links[0].URI)
	}
}

// Провал контроля откатывает смену: прежние ключи на месте. Ключей нет в ошибке и журнале.
func TestRotateKeysRollsBack(t *testing.T) {
	s := installed(t)
	before := s.snap(t)
	st, err := s.app.s.Store.Load()
	if err != nil {
		t.Fatal(err)
	}
	s.nRestart, s.restartListens = 0, []bool{false}
	rerr := s.app.RotateKeys(ctx(t))
	if !errors.Is(rerr, ErrRolledBack) {
		t.Fatalf("ждали ErrRolledBack: %v", rerr)
	}
	if after := s.snap(t); !before.equal(after) {
		t.Fatal("откат не вернул исходное")
	}
	key := st.Inbounds[0].Reality.PrivateKey
	if strings.Contains(rerr.Error(), key) {
		t.Fatal("ключ в ошибке")
	}
	for _, j := range s.f.Journaled() {
		if strings.Contains(j.Message, key) {
			t.Fatalf("ключ в журнале: %q", j.Message)
		}
	}
}

func TestRotateKeysNeedsInstall(t *testing.T) {
	s := newFresh(t)
	if err := s.app.RotateKeys(ctx(t)); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("без установки: %v", err)
	}
}
