package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/api"
	"github.com/grokki91/xray_core/internal/app"
	"github.com/grokki91/xray_core/internal/cli"
	"github.com/grokki91/xray_core/internal/contract"
)

type uiFake struct {
	api.App  // профили xm ui здесь не вызываются
	startErr error
	released bool
}

func (f *uiFake) Status(context.Context) (contract.Status, error) { return contract.Status{}, nil }
func (f *uiFake) UISecret() (string, error) {
	return "CANARYuiTokenValue0000000000000000000000000", nil
}
func (f *uiFake) UIStart(context.Context) (func(), error) {
	if f.startErr != nil {
		return nil, f.startErr
	}
	return func() { f.released = true }, nil
}

type netFake struct {
	err  error
	addr netip.AddrPort
	l    chan net.Listener
}

func (n *netFake) Listen(_ context.Context, a netip.AddrPort) (net.Listener, error) {
	n.addr = a
	if n.err != nil {
		return nil, n.err
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if n.l != nil {
		n.l <- l
	}
	return l, err
}

type clock struct{}

func (clock) Now() time.Time { return time.Unix(1700000000, 0) }

func uiEnv(ctx context.Context) (cli.Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return cli.Env{Ctx: ctx, Stdout: &out, Stderr: &errb, Version: "1.2.3", Clock: clock{}, Redact: func(s string) string { return s }}, &out, &errb
}

// xm ui: ссылка с токеном во фрагменте, слушатель на 127.0.0.1:порт, страница панели из webui
// с политикой содержимого, выход по Ctrl-C — код 0.
func TestRunUIServesUntilCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	e, out, _ := uiEnv(ctx)
	f, n := &uiFake{}, &netFake{l: make(chan net.Listener, 1)}
	done := make(chan int, 1)
	go func() { done <- runUI([]string{"--port", "9001"}, e, f, n) }()
	l := <-n.l
	req, _ := http.NewRequest(http.MethodGet, "http://"+l.Addr().String()+"/", nil)
	req.Host = "127.0.0.1:9001"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), `src="/app.js"`) ||
		resp.Header.Get("Content-Security-Policy") != api.ContentPolicy || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("страница: %d %v", resp.StatusCode, resp.Header)
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 || !f.released {
			t.Fatalf("код %d, блокировка снята %v", code, f.released)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("xm ui не завершился")
	}
	if n.addr.String() != "127.0.0.1:9001" {
		t.Errorf("адрес %s", n.addr)
	}
	if !strings.Contains(out.String(), "http://127.0.0.1:9001/#token=CANARYuiTokenValue") {
		t.Errorf("ссылка: %q", out.String())
	}
}

// Второй xm ui, занятый порт — код 3; неверный порт — код 2 (ADR-0049).
func TestRunUIRefusals(t *testing.T) {
	e, _, _ := uiEnv(context.Background())
	busy := app.UIPortBusy(errors.New("x")).(*app.PreflightError)
	if code := runUI(nil, e, &uiFake{startErr: busy}, &netFake{}); code != 3 {
		t.Errorf("второй экземпляр: %d", code)
	}
	f := &uiFake{}
	if code := runUI(nil, e, f, &netFake{err: errors.New("address already in use")}); code != 3 || !f.released {
		t.Errorf("порт занят: %d, блокировка снята %v", code, f.released)
	}
	for _, args := range [][]string{{"--port", "0"}, {"--port", "70000"}, {"--port", "x"}, {"extra"}} {
		if code := runUI(args, e, &uiFake{}, &netFake{}); code != 2 {
			t.Errorf("%v: %d", args, code)
		}
	}
}
