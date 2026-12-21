package main

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// A14: SIGTERM и SIGHUP (обрыв SSH) отменяют команду, как Ctrl-C, а не убивают процесс посреди
// транзакции. Без перехвата сигнал завершил бы сам процесс теста.
func TestSignalContextCancelsOnTermAndHup(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		ctx, stop := signalContext()
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			stop()
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("%v не отменил контекст команды", sig)
		}
		// Повторный сигнал (второй SIGHUP при обрыве) процесс не убивает, пока контекст не остановлен.
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		stop()
	}
}
