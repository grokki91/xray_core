//go:build l3

package app

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/config"
	"github.com/grokki91/xray_core/internal/core"
	"github.com/grokki91/xray_core/internal/platform"
	"github.com/grokki91/xray_core/internal/platform/xraytest"
	"github.com/grokki91/xray_core/internal/profile"
	"github.com/grokki91/xray_core/internal/security"
	"github.com/grokki91/xray_core/internal/store"
)

// L3, задача A10 (ADR-0054): shortId удалённого профиля снят с сервера — клиент с ним не проходит
// REALITY. Чтобы отделить уровень REALITY от VLESS, клиент несёт shortId удаляемого профиля и
// идентификатор оставшегося: запрос доходит до слушателя, только если сервер принял shortId.
// Контроль — до удаления тот же клиент проходит. Клиент — клиент самопроверки с shortId профиля:
// параметры ссылки и клиента совпадают (link_client_test.go). Петля разрешена правилом allow только
// ради слушателя стенда.
func TestL3RemovedProfileShortIDGoesToTarget(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("архив Xray-linux-64 — только для хоста amd64")
	}
	get := func(ctx context.Context, url string, hosts []string) ([]byte, error) {
		return platform.New().Net().Get(ctx, platform.Request{URL: url, Hosts: hosts, Max: platform.MaxFileSize})
	}
	for _, v := range xraytest.Versions() {
		t.Run(v, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(root+"/usr/local/lib", 0o755); err != nil {
				t.Fatal(err)
			}
			f := platform.NewFake(root, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			f.RunUnderRoot("xray")
			cm := core.New(f)
			rc, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
			defer cancel()
			if err := cm.Stage(rc, core.Version(v), xraytest.Archive(t, get, v)); err != nil {
				t.Fatal(err)
			}
			if err := cm.Activate(rc, core.Version(v)); err != nil {
				t.Fatal(err)
			}
			keys, err := security.New(f).NewRealityKeys(rc)
			if err != nil {
				t.Fatal(err)
			}

			realityTarget := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			realityTarget.EnableHTTP2 = true
			realityTarget.StartTLS()
			t.Cleanup(realityTarget.Close)

			var hits atomic.Int32
			svc := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
			t.Cleanup(svc.Close)

			srvPort := freeTCPPort(t)
			st := stateOf("phone", "tablet")
			st.Inbounds[0].Reality.Target = realityTarget.Listener.Addr().String()
			st.Server = store.Server{Port: srvPort, Addresses: store.Addresses{IPv4: "127.0.0.1"}}
			st.Inbounds[0].Reality.PrivateKey, st.Inbounds[0].Reality.PublicKey = keys.Private, keys.Public
			gone, err := profile.New().Remove(st, "tablet")
			if err != nil {
				t.Fatal(err)
			}

			dir, err := os.MkdirTemp("", "xm")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			sock := dir + "/client.sock"
			cfgm := config.New(f)

			// passes: сервер из состояния srvState, клиент с shortId shortID и идентификатором id;
			// дошёл ли запрос через тоннель до слушателя.
			passes := func(srvState store.State, shortID, id string) bool {
				t.Helper()
				r, err := cfgm.Render(srvState, json.RawMessage(`{"loglevel":"none"}`))
				if err != nil {
					t.Fatal(err)
				}
				srv, err := f.Start(rc, platform.Command{Program: "xray", Version: v, Args: []string{"run", "-c", "stdin:"}, Stdin: allowLoopback(t, r.Data)})
				if err != nil {
					t.Fatal(err)
				}
				defer srv.Stop()
				waitListening(t, rc, srvPort)
				cst := st
				cst.Inbounds = []store.Inbound{st.Inbounds[0]}
				cst.Inbounds[0].Reality.ShortIDs = []string{shortID}
				cr, err := cfgm.RenderClient(cst, id, sock)
				if err != nil {
					t.Fatal(err)
				}
				os.Remove(sock)
				cl, err := cm.StartClient(rc, cr.Data)
				if err != nil {
					t.Fatal(err)
				}
				defer cl.Stop()
				waitSocket(t, sock)
				proxy, _ := url.Parse("http://proxy.invalid")
				hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
					Proxy: http.ProxyURL(proxy),
					DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, "unix", sock)
					},
				}}
				before := hits.Load()
				if resp, err := hc.Get(svc.URL + "/"); err == nil {
					resp.Body.Close()
				}
				return hits.Load() > before
			}

			phone, tablet := st.Profiles[0], st.Profiles[1]
			if !passes(st, tablet.ShortID, phone.ID) {
				t.Fatal("контроль: до удаления клиент с shortId профиля не прошёл — стенд не работает")
			}
			if !passes(gone, phone.ShortID, phone.ID) {
				t.Fatal("контроль: после удаления не прошёл оставшийся профиль")
			}
			if passes(gone, tablet.ShortID, phone.ID) {
				t.Error("shortId удалённого профиля прошёл REALITY: он остался на сервере")
			}
		})
	}
}
