package platform

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
)

// Обе реализации слушают только 127.0.0.1; любой иной адрес — ErrNotLoopback без сокета.
func TestListenLoopbackOnly(t *testing.T) {
	for _, i := range impls(t) {
		t.Run(i.name, func(t *testing.T) {
			ctx := deadline(t, 5*time.Second)
			for _, a := range []string{"0.0.0.0:0", "[::]:0", "[::1]:0", "127.0.0.2:0", "[::ffff:127.0.0.1]:0", "192.0.2.10:0"} {
				l, err := i.p.Net().Listen(ctx, netip.MustParseAddrPort(a))
				if !errors.Is(err, ErrNotLoopback) {
					if l != nil {
						l.Close()
					}
					t.Errorf("%s: ожидался ErrNotLoopback, получено %v", a, err)
				}
			}

			l, err := i.p.Net().Listen(ctx, netip.MustParseAddrPort("127.0.0.1:0"))
			if err != nil {
				t.Fatalf("петля: %v", err)
			}
			addr := l.Addr().(*net.TCPAddr)
			if !addr.IP.Equal(net.IPv4(127, 0, 0, 1)) || addr.Port == 0 {
				t.Fatalf("слушает %v", addr)
			}
			c, err := net.Dial("tcp4", addr.String())
			if err != nil {
				t.Fatalf("соединение: %v", err)
			}
			c.Close()

			// Занятый порт — ошибка, а не тихий выбор другого.
			if l2, err := i.p.Net().Listen(ctx, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(addr.Port))); err == nil {
				l2.Close()
				t.Error("второй слушатель на занятом порту открылся")
			}
			l.Close()
			if c, err := net.Dial("tcp4", addr.String()); err == nil {
				c.Close()
				t.Error("после Close порт ещё принимает соединения")
			}
		})
	}
}

// MPTCP у слушателя выключен (A17): Go с 1.24 включает его у слушателей по умолчанию. Без MPTCP
// в ядре тест ничего не доказывает — пропуск с причиной.
func TestListenWithoutMultipathTCP(t *testing.T) {
	if b, err := os.ReadFile("/proc/sys/net/mptcp/enabled"); err != nil || strings.TrimSpace(string(b)) != "1" {
		t.Skip("MPTCP в ядре выключен или недоступен: net.mptcp.enabled != 1")
	}
	for _, i := range impls(t) {
		t.Run(i.name, func(t *testing.T) {
			ctx := deadline(t, 5*time.Second)
			l, err := i.p.Net().Listen(ctx, netip.MustParseAddrPort("127.0.0.1:0"))
			if err != nil {
				t.Fatalf("петля: %v", err)
			}
			defer l.Close()
			// Клиент просит MPTCP: принятое соединение — MPTCP, только если его принял слушатель.
			var d net.Dialer
			d.SetMultipathTCP(true)
			c, err := d.DialContext(ctx, "tcp4", l.Addr().String())
			if err != nil {
				t.Fatalf("соединение: %v", err)
			}
			defer c.Close()
			a, err := l.Accept()
			if err != nil {
				t.Fatalf("accept: %v", err)
			}
			defer a.Close()
			mp, err := a.(*net.TCPConn).MultipathTCP()
			if err != nil {
				t.Fatalf("MultipathTCP: %v", err)
			}
			if mp {
				t.Error("слушатель использует MPTCP")
			}
		})
	}
}
