//go:build l3

package app

import (
	"net"
	"runtime"
	"testing"

	"github.com/grokki91/xray_core/internal/platform/xraytest"
	"github.com/grokki91/xray_core/internal/profile"
)

// L3, задача A10 (ADR-0054): после удаления профиля его shortId не проходит REALITY. Клиенты
// различаются только shortId: действующий UUID соседнего профиля со своим shortId проходит
// тоннель (контроль), со shortId удалённого — нет. Непринятого клиента REALITY отдаёт цели
// (docs/compatibility.md §2); цель видит и рукопожатия принятых, поэтому стенд её не считает.
func TestL3RemovedProfileShortIDRejected(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("архив Xray-linux-64 — только для хоста amd64")
	}
	for _, v := range xraytest.Versions() {
		t.Run(v, func(t *testing.T) {
			s := newEgressStand(t, v)
			st := s.state
			st.Profiles = append(st.Profiles, stateOf("phone", "tab").Profiles[1])
			gone, err := profile.New().Remove(st, "phone")
			if err != nil {
				t.Fatal(err)
			}
			cfg := allowLoopback(t, s.render(gone))
			target := net.JoinHostPort("127.0.0.1", s.svcPort)
			tab, phone := gone.Profiles[0], st.Profiles[0]

			if !s.runAs(cfg, tab.ID, tab.ShortID, target) {
				t.Fatal("контроль: действующий профиль не прошёл тоннель")
			}
			if s.runAs(cfg, tab.ID, phone.ShortID, target) {
				t.Fatal("shortId удалённого профиля прошёл REALITY")
			}
		})
	}
}
