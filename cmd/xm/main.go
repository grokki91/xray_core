// Команда xm — менеджер Xray-core. Здесь только сборка зависимостей: логика живёт в internal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"

	"github.com/grokki91/xray_core/internal/api"
	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/backup"
	"github.com/grokki91/xray_core/internal/cli"
	"github.com/grokki91/xray_core/internal/config"
	"github.com/grokki91/xray_core/internal/core"
	"github.com/grokki91/xray_core/internal/logging"
	"github.com/grokki91/xray_core/internal/network"
	"github.com/grokki91/xray_core/internal/platform"
	"github.com/grokki91/xray_core/internal/profile"
	"github.com/grokki91/xray_core/internal/redact"
	"github.com/grokki91/xray_core/internal/security"
	"github.com/grokki91/xray_core/internal/server"
	"github.com/grokki91/xray_core/internal/store"
	"github.com/grokki91/xray_core/internal/update"
	"github.com/grokki91/xray_core/internal/webui"
)

// version подставляется при сборке: -ldflags "-X main.version=<тег>". Пакетная переменная —
// единственный способ принять значение от компоновщика; после старта она не меняется.
var version = "dev"

// xmVersion — версия xm без «v» тега: в том же виде её даёт релиз (update.Release.Version), и
// xm update --self сравнивает с ней версию нового бинарника.
func xmVersion() string { return strings.TrimPrefix(version, "v") }

// registry связывает app с редактором: app называет вид значения строкой и не знает пакета redact.
type registry struct{ r *redact.Redactor }

func (g registry) Register(kind, value string) { g.r.Register(redact.Kind(kind), value) }

func (g registry) JSON(v any) (any, error) { return g.r.JSON(v) }

func main() {
	ctx, stop := signalContext()
	code := run(ctx)
	stop()
	os.Exit(code)
}

// signalContext — контекст команды: Ctrl-C, SIGTERM и SIGHUP (обрыв SSH) отменяют команду, но не
// откат транзакции — он идёт под собственным сроком (A14). Повторный сигнал процесс не убивает,
// пока контекст не остановлен. SIGKILL перехватить нельзя: журнал остаётся, и следующий запуск
// откатит транзакцию (ADR-0005).
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), platform.StopSignals()...)
}

func run(ctx context.Context) int {
	p := platform.New()
	reg := redact.New()
	token := githubToken(os.Getenv, reg)
	a := app.New(app.Services{
		Store:    store.New(p.FS()),
		Backup:   backup.New(p),
		Config:   config.New(p),
		Core:     core.New(p),
		Server:   server.New(p, config.Path),
		Logging:  logging.New(p, reg, slog.LevelInfo),
		Profile:  profile.New(),
		Network:  network.New(p),
		Security: security.New(p),
		Redactor: registry{reg},
		Host:     p,
		Releases: update.NewGitHub(p, token),
		Self:     update.NewSelf(p, token, update.ReleaseKey),
		Checks:   update.NewChecks(p),
		XM:       xmVersion(),
		Now:      p.Clock().Now,
	})
	env := cli.Env{
		Ctx: ctx, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Version: xmVersion(), Clock: p.Clock(), App: a, Redact: reg.Text,
	}
	if len(os.Args) > 1 && os.Args[1] == "ui" {
		return runUI(os.Args[2:], env, a, p.Net())
	}
	return cli.Run(os.Args[1:], env)
}

// githubToken — значение update.TokenEnv (ADR-0031). Верное по формату регистрируется в
// редакторе; неверное — нет: короткое значение редактор заменял бы во всём выводе, а команду,
// которой нужен релиз, всё равно остановит проверка формата в update.
func githubToken(getenv func(string) string, reg *redact.Redactor) string {
	t := getenv(update.TokenEnv)
	if update.ValidToken(t) {
		reg.Register(redact.Token, t)
	}
	return t
}

// uiApp — то, что нужно xm ui от app.
type uiApp interface {
	api.App
	UIStart(ctx context.Context) (release func(), err error)
}

// uiNet — слушатель только на 127.0.0.1 (platform.Net.Listen).
type uiNet interface {
	Listen(ctx context.Context, addr netip.AddrPort) (net.Listener, error)
}

// runUI — xm ui (ADR-0049): предусловия, слушатель на петле, ссылка с разовым токеном, API и
// страница панели до Ctrl-C или срока без запросов.
func runUI(args []string, e cli.Env, a uiApp, n uiNet) int {
	fs := flag.NewFlagSet("xm ui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.Int("port", 8088, "порт панели на 127.0.0.1")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || *port < 1 || *port > 65535 {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(e.Stdout, "Использование: %s\n%s\n", cli.UIUsage, cli.UISummary)
			return 0
		}
		fmt.Fprintf(e.Stderr, "xm: неверные аргументы; использование: %s\n", cli.UIUsage)
		return 2
	}
	release, err := a.UIStart(e.Ctx)
	if err != nil {
		return cli.Fail(e, err)
	}
	defer release()
	static, err := webui.Handler()
	if err != nil {
		return cli.Fail(e, err)
	}
	l, err := n.Listen(e.Ctx, netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(*port)))
	if err != nil {
		return cli.Fail(e, app.UIPortBusy(err))
	}
	srv, err := api.New(api.Config{App: a, Port: *port, Version: e.Version, Now: e.Clock.Now, Redact: e.Redact, Static: static})
	if err != nil {
		l.Close()
		return cli.Fail(e, err)
	}
	// Токен во фрагменте: он не уходит на сервер и в журналы (ADR-0007); stdout — исключение.
	fmt.Fprintf(e.Stdout, "Панель: http://127.0.0.1:%d/#token=%s\n"+
		"С ПК: ssh -L %d:127.0.0.1:%d <сервер>, затем откройте ссылку. Выход — Ctrl-C или %d минут без запросов.\n",
		*port, srv.Token(), *port, *port, int(api.IdleTimeout.Minutes()))
	if err := srv.Serve(e.Ctx, l); err != nil {
		return cli.Fail(e, err)
	}
	return 0
}
