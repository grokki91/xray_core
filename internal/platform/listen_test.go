package platform

import (
	"errors"
	"net"
	"net/netip"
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
