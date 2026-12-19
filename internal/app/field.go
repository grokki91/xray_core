package app

import (
	"context"
	"fmt"

	"github.com/grokki91/xray_core/internal/diag"
)

// FieldCommand — строка полевого замера (ADR-0056). Несёт адрес сервера и SNI цели (S2): её
// получает только `xm field`, печатает на экран и не пишет в журнал.
type FieldCommand = diag.FieldCommand

// Оболочки строк замера.
const (
	ShellPowerShell = diag.ShellPowerShell
	ShellPOSIX      = diag.ShellPOSIX
)

// Field — строки полевого замера из состояния установки. Ничего не меняет и в журнал не пишет.
func (a *App) Field(context.Context) ([]FieldCommand, error) {
	st, err := a.profileState()
	if err != nil {
		return nil, err
	}
	cmds, err := diag.FieldCommands(st)
	if err != nil {
		return nil, fmt.Errorf("полевой замер: %w", err)
	}
	return cmds, nil
}
