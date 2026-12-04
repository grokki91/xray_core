package app

import (
	"errors"
	"testing"
)

// xm ui требует установку, а второй экземпляр — предусловие (код 3) без долгого ожидания.
func TestUIStartNeedsInstallAndSingleInstance(t *testing.T) {
	s := fresh(t)
	if _, err := s.app.UIStart(ctx(t)); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("без установки: %v", err)
	}
	if _, err := s.app.Install(ctx(t), okOpts); err != nil {
		t.Fatal(err)
	}
	release, err := s.app.UIStart(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.app.UIStart(ctx(t))
	if c := Classify(err); c.Class != ClassPreflight || c.Code != CodeUIRunning {
		t.Fatalf("второй xm ui: %v → %+v", err, c)
	}
	release()
	again, err := s.app.UIStart(ctx(t))
	if err != nil {
		t.Fatalf("после выхода первого: %v", err)
	}
	again()
}

// Секрет панели — 43 знака base64 RawURL, каждый раз новый и сразу известен редактору.
func TestUISecretRegistered(t *testing.T) {
	s := fresh(t)
	a, err := s.app.UISecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.app.UISecret()
	if len(a) != 43 || a == b {
		t.Fatalf("секреты %q %q", a, b)
	}
	if got := s.reg.Text("x " + a); got == "x "+a {
		t.Fatalf("секрет не зарегистрирован: %q", got)
	}
}

// Класс ошибки — одна таблица для cli и api (ADR-0049).
func TestClassify(t *testing.T) {
	for err, want := range map[error]Classified{
		ErrInput:          {Class: ClassUsage, Code: "cli.bad_arguments"},
		ErrNotInstalled:   {Class: ClassPreflight, Code: "app.not_installed"},
		ErrRolledBack:     {Class: ClassFail, Code: "app.rolled_back"},
		ErrRollbackFailed: {Class: ClassRollback, Code: "app.rollback_failed"},
		ErrBusy:           {Class: ClassBusy, Code: "app.busy"},
		errors.New("x"):   {Class: ClassFail, Code: "app.failed"},
	} {
		if got := Classify(err); got.Class != want.Class || got.Code != want.Code || got.Hint == "" {
			t.Errorf("%v: %+v", err, got)
		}
	}
}
