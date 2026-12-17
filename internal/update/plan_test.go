package update

import (
	"context"
	"errors"
	"testing"
	"time"
)

type lookup struct {
	latest string
	tags   []string
}

func (l *lookup) Latest(context.Context) (Release, error) { return Release{Tag: "v" + l.latest}, nil }
func (l *lookup) Tag(_ context.Context, v string) (Release, error) {
	l.tags = append(l.tags, v)
	return Release{Tag: "v" + v}, nil
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"26.11.9", "26.11.9", 0}, {"26.9.30", "26.10.21", -1}, {"26.11.10", "26.11.9", 1}, {"27.0.0", "26.99.99", 1}}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, нужно %d", c.a, c.b, got, c.want)
		}
	}
}

// Выбор (ADR-0055): latest закреплён — он; новее старшей закреплённой или между закреплёнными —
// старшая закреплённая не новее latest по тегу; старше младшей — ошибка.
func TestChoose(t *testing.T) {
	cases := map[string]struct {
		latest, target string
		tags           int
	}{
		"закреплён":            {"26.10.31", "26.10.31", 0},
		"старший закреплённый": {"26.11.9", "26.11.9", 0},
		"между закреплёнными":  {"26.11.1", "26.10.31", 1},
		"новее закреплённых":   {"26.12.1", "26.11.9", 1},
	}
	for name, c := range cases {
		l := &lookup{latest: c.latest}
		target, latest, err := Choose(ctx(t), l)
		if err != nil || target.Version() != c.target || latest.Version() != c.latest || len(l.tags) != c.tags {
			t.Errorf("%s: %v %v %v теги %v", name, target, latest, err, l.tags)
		}
	}
	if _, _, err := Choose(ctx(t), &lookup{latest: "26.9.9"}); !errors.Is(err, ErrBelowRange) {
		t.Fatalf("старше диапазона: %v", err)
	}
}

// Диапазон — границы списка закреплённых; суммы — 64 hex.
func TestPinnedList(t *testing.T) {
	rg := Verified()
	for v, s := range pinned() {
		if !Pinned(v) || !rg.Contains(v) || len(s) != 64 || !hexRe.MatchString(s) {
			t.Errorf("%s: %q", v, s)
		}
	}
	if !Pinned(rg.Min) || !Pinned(rg.Max) || Pinned("26.11.1") {
		t.Fatalf("диапазон %+v не из списка", rg)
	}
}

func TestVerifiedRangeIsOrdered(t *testing.T) {
	rg := Verified()
	if Compare(rg.Min, rg.Max) > 0 || !rg.Contains(rg.Min) || !rg.Contains(rg.Max) {
		t.Fatalf("диапазон %+v", rg)
	}
}

func TestTagRequestsExactRelease(t *testing.T) {
	f, g := env(t)
	f.Serve(tagURL+"v26.10.31", releaseJSON("v26.10.31", false))
	r, err := g.Tag(ctx(t), "26.10.31")
	if err != nil || r.Tag != "v26.10.31" {
		t.Fatalf("%v %v", r, err)
	}
	f.Serve(tagURL+"v26.10.21", releaseJSON("v26.10.31", false))
	if _, err := g.Tag(ctx(t), "26.10.21"); err == nil {
		t.Fatal("другой тег в ответе принят")
	}
	f.Serve(tagURL+"v26.9.9", releaseJSON("v26.9.9", true))
	if _, err := g.Tag(ctx(t), "26.9.9"); err == nil {
		t.Fatal("предварительный релиз принят")
	}
	if _, err := g.Tag(ctx(t), "1.2/../3"); err == nil {
		t.Fatal("версия не N.N.N принята")
	}
}

func TestChecksRoundTripAndRejectsBadVersion(t *testing.T) {
	f, _ := env(t)
	c := NewChecks(f)
	if _, ok, err := c.Load(); ok || err != nil {
		t.Fatalf("до проверки: %v %v", ok, err)
	}
	in := Check{Target: "26.11.9", Latest: "26.12.1", Checked: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := c.Save(in); err != nil {
		t.Fatal(err)
	}
	if out, ok, err := c.Load(); !ok || err != nil || out != in {
		t.Fatalf("%+v %v %v", out, ok, err)
	}
	if err := c.Save(Check{Target: "\x1b[31m", Latest: "26.12.1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Load(); err == nil {
		t.Fatal("версия с управляющими символами принята")
	}
}

// Нижняя граница — не ниже v26.10.31: выпуск безопасности upstream выключает MPTCP у слушателей,
// более ранние версии штатные --to и откат вести не должны (A17).
func TestVerifiedMinNotBelowSecurityRelease(t *testing.T) {
	if Compare(Verified().Min, SecurityFloor) < 0 || SecurityFloor != "26.10.31" {
		t.Errorf("нижняя граница %s ниже v26.10.31", Verified().Min)
	}
}

func TestInsecure(t *testing.T) {
	for v, want := range map[string]bool{"26.10.21": true, "26.10.30": true, "26.10.31": false, "26.11.9": false} {
		if got := Insecure(v); got != want {
			t.Errorf("Insecure(%s) = %v, want %v", v, got, want)
		}
	}
}
