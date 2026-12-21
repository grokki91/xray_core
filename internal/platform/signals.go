package platform

import (
	"os"
	"syscall"
)

// StopSignals — сигналы, которые отменяют команду xm, как Ctrl-C: SIGTERM (systemd, kill) и
// SIGHUP (обрыв SSH). Отмена ведёт к откату транзакции сразу, а не при следующем запуске (A14).
func StopSignals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} }
