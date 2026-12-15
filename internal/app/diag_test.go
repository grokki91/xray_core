package app

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grokki91/xray_core/internal/contract"
	"github.com/grokki91/xray_core/internal/diag"
	"github.com/grokki91/xray_core/internal/platform"
)

// Отчёт сохраняется в историю и экспортируется одним и тем же отредактированным документом.
func TestDiagnoseSavesAndExports(t *testing.T) {
	s := fresh(t)
	if _, err := s.app.Install(ctx(t), okOpts); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.f.Path("/root"), 0o700); err != nil {
		t.Fatal(err)
	}
	env, err := s.app.Diagnose(ctx(t), DiagOptions{Export: "/root/diag.json"})
	if err != nil {
		t.Fatal(err)
	}
	r := env.Data.(contract.DiagReport)
	if r.ID == "" || r.Vantage.Kind != "local" || r.Env.XM != "0.1.0" || r.Env.Xray == "" || len(r.Observations) < 10 {
		t.Fatalf("отчёт: %+v", r)
	}
	saved, err := os.ReadFile(s.f.Path(path.Join(diag.HistoryDir, r.ID+".json")))
	if err != nil {
		t.Fatal(err)
	}
	exported, err := os.ReadFile(s.f.Path("/root/diag.json"))
	if err != nil || string(saved) != string(exported) || !strings.Contains(string(saved), `"diag-report"`) {
		t.Fatalf("экспорт расходится с историей: %v", err)
	}
	again, err := s.app.Diagnose(ctx(t), DiagOptions{Only: "xray"})
	if err != nil {
		t.Fatal(err)
	}
	r2 := again.Data.(contract.DiagReport)
	if r2.ID != r.ID+"-2" {
		t.Fatalf("повтор в ту же секунду: %q", r2.ID)
	}
	for _, o := range r2.Observations {
		if diag.Category(o.Check) != "xray" {
			t.Fatalf("--only xray запустил %s", o.Check)
		}
	}
}

// Редактор проходит весь отчёт: адрес сервера и ключ из наблюдения в документ не попадают.
func TestDiagnoseRedacts(t *testing.T) {
	s := installed(t)
	_, doc, err := s.app.redactReport(s.f.Clock().Now(), contract.DiagReport{Observations: []contract.DiagObservation{
		{Check: "reach.listen", Target: "203.0.113.10:443", Status: "ok", Value: map[string]string{"key": secretKey}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), "203.0.113.10") || strings.Contains(string(doc), secretKey) {
		t.Fatalf("данные установки в отчёте:\n%s", doc)
	}
}

func TestDiagnoseInput(t *testing.T) {
	s := installed(t)
	if err := os.MkdirAll(s.f.Path("/root"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.f.Path("/root/old.json"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, o := range []DiagOptions{{Only: "dns"}, {Export: "diag.json"}, {Export: "/root/../x.json"}, {Export: "/root/old.json"},
		{Export: "/etc/ssh/sshd_config"}, {Export: "/var/lib/xm/state.json"}, {Export: "/root/"}, {Export: "/rootx/a.json"}} {
		if _, err := s.app.Diagnose(ctx(t), o); !errors.Is(err, ErrInput) {
			t.Fatalf("%+v: %v", o, err)
		}
	}
	if b, _ := os.ReadFile(s.f.Path("/root/old.json")); string(b) != "keep" {
		t.Fatalf("существующий файл заменён: %q", b)
	}
}

// Категория host связана с измерениями узла: место, память, OOM службы, часы, ядро, автообновления.
func TestDiagnoseHost(t *testing.T) {
	s := installed(t)
	for _, p := range []string{"/var/lib/xm", "/usr/local/lib/xm"} {
		s.f.SetUsage(p, platform.DiskUsage{Avail: 8 << 30, Total: 20 << 30})
	}
	if err := s.f.FS().WriteFile("/proc/meminfo", []byte("MemTotal: 2000000 kB\nMemAvailable: 1000000 kB\n"), 0o644, platform.Root()); err != nil {
		t.Fatal(err)
	}
	s.f.Handle(platform.Journalctl, func(platform.Command) (platform.Result, error) {
		return platform.Result{Stdout: []byte("xray.service: Failed with result 'oom-kill'.\n")}, nil
	})
	s.f.Handle(platform.Timedatectl, func(platform.Command) (platform.Result, error) {
		return platform.Result{Stdout: []byte("yes\n")}, nil
	})
	for p, data := range map[string]string{
		"/proc/sys/kernel/osrelease":          "6.8.0-1-generic\n",
		"/run/reboot-required":                "*** System restart required ***\n",
		"/etc/apt/apt.conf.d/20auto-upgrades": "APT::Periodic::Unattended-Upgrade \"1\";\n",
	} {
		if err := os.MkdirAll(filepath.Dir(s.f.Path(p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := s.f.FS().WriteFile(p, []byte(data), 0o644, platform.Root()); err != nil {
			t.Fatal(err)
		}
	}
	env, err := s.app.Diagnose(ctx(t), DiagOptions{Only: "host"})
	if err != nil {
		t.Fatal(err)
	}
	r := env.Data.(contract.DiagReport)
	got := map[string]string{}
	for _, o := range r.Observations {
		got[o.Check+" "+o.Target] = o.Status
	}
	want := map[string]string{
		"host.disk disk:/var/lib/xm": "ok", "host.disk disk:/usr/local/lib/xm": "ok",
		"host.memory memory": "ok", "host.memory.oom xray.service": "fail", "host.clock clock": "ok",
		"host.kernel kernel": "fail", "host.os.autoupdates unattended-upgrades": "ok",
	}
	if len(got) != len(want) {
		t.Fatalf("наблюдения: %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, нужно %q (все: %v)", k, got[k], v, got)
		}
	}
	if r.Health != "degraded" {
		t.Errorf("health %s, нужно degraded", r.Health)
	}
}

// Цель REALITY из состояния проверяется каждым прогоном: стала негодной — tls.target fail с
// именами критериев (без текста причин), вердикт down (найдено приёмкой L5 v0.0.4, 2026-11-30).
func TestDiagnoseRealityTarget(t *testing.T) {
	s := installed(t)
	env, err := s.app.Diagnose(ctx(t), DiagOptions{Only: "tls"})
	if err != nil {
		t.Fatal(err)
	}
	if o := observation(t, env.Data.(contract.DiagReport), diag.CheckTarget); o.Status != "ok" {
		t.Fatalf("годная цель: %+v", o)
	}
	s.f.SetTLS("example.com", platform.TLSInfo{Version: tls.VersionTLS13, ALPN: "h2", Curve: tls.X25519,
		Addr: netip.MustParseAddr("198.51.100.20"), Status: 200}, nil)
	env, err = s.app.Diagnose(ctx(t), DiagOptions{Only: "tls"})
	if err != nil {
		t.Fatal(err)
	}
	r := env.Data.(contract.DiagReport)
	o := observation(t, r, diag.CheckTarget)
	got, _ := json.Marshal(o.Value)
	if o.Status != "fail" || string(got) != `["x25519mlkem768"]` || r.Health != "down" {
		t.Fatalf("негодная цель: %+v, value %s, health %s", o, got, r.Health)
	}
}

func observation(t *testing.T, r contract.DiagReport, check string) contract.DiagObservation {
	t.Helper()
	for _, o := range r.Observations {
		if o.Check == check {
			return o
		}
	}
	t.Fatalf("нет наблюдения %s: %+v", check, r.Observations)
	return contract.DiagObservation{}
}

// История для панели: строка на отчёт с вердиктом и итогами; отчёт по id — те же байты, что
// сохранил Diagnose; неверное или чужое имя — ErrInput.
func TestDiagHistory(t *testing.T) {
	s := installed(t)
	env, err := s.app.Diagnose(ctx(t), DiagOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r := env.Data.(contract.DiagReport)
	runs, err := s.app.DiagRuns(ctx(t))
	if err != nil || len(runs.Runs) != 1 || runs.Runs[0] != (contract.DiagRun{ID: r.ID, Health: r.Health, Summary: r.Summary}) {
		t.Fatalf("история: %+v %v", runs, err)
	}
	b, err := s.app.DiagRun(ctx(t), r.ID)
	saved, _ := os.ReadFile(s.f.Path(path.Join(diag.HistoryDir, r.ID+".json")))
	if err != nil || string(b) != string(saved) {
		t.Fatalf("отчёт по id: %v", err)
	}
	for _, id := range []string{"../state", "20200101T000000Z"} {
		if _, err := s.app.DiagRun(ctx(t), id); !errors.Is(err, ErrInput) {
			t.Fatalf("%q: %v", id, err)
		}
	}
}

// Один повреждённый файл истории не роняет весь список — пропускается, остальные отчёты видны.
func TestDiagRunsSkipsCorrupted(t *testing.T) {
	s := installed(t)
	env, err := s.app.Diagnose(ctx(t), DiagOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r := env.Data.(contract.DiagReport)
	if err := s.f.FS().WriteFile(path.Join(diag.HistoryDir, "20200101T000000Z.json"), []byte("не json"), 0o600, platform.Root()); err != nil {
		t.Fatal(err)
	}
	runs, err := s.app.DiagRuns(ctx(t))
	if err != nil || len(runs.Runs) != 1 || runs.Runs[0].ID != r.ID {
		t.Fatalf("история с повреждённым файлом: %+v %v", runs, err)
	}
}

// Отчёт, записанный в историю в обход Diagnose (без редактора), всё равно уходит из DiagRun без
// секретов: редактор проходит отчёт на каждой выдаче, а не только при сохранении.
func TestDiagRunRedactsBypassedReport(t *testing.T) {
	s := installed(t)
	rep := contract.DiagReport{ID: "20260101T000000Z", Health: "ok",
		Observations: []contract.DiagObservation{{Check: "reach.listen", Status: "ok", Value: map[string]string{"key": secretKey}}},
		Findings:     []contract.DiagFinding{}}
	var buf bytes.Buffer
	if err := contract.Encode(&buf, contract.New(s.app.s.XM, s.f.Clock().Now(), rep)); err != nil {
		t.Fatal(err)
	}
	if err := s.f.FS().WriteFile(path.Join(diag.HistoryDir, rep.ID+".json"), buf.Bytes(), 0o600, platform.Root()); err != nil {
		t.Fatal(err)
	}
	b, err := s.app.DiagRun(ctx(t), rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), secretKey) {
		t.Fatalf("секрет из отчёта, записанного в обход Diagnose:\n%s", b)
	}
}
