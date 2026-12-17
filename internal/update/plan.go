package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/grokki91/xray_core/internal/platform"
)

// Range — проверенный диапазон версий Xray: границы включительно, N.N.N (ADR-0043). Границы —
// младшая и старшая версии списка закреплённых (ADR-0055).
type Range struct{ Min, Max string }

// pinned — проверенные версии Xray этой версии xm и SHA-256 `Xray-linux-64.zip` (ADR-0055): на
// них прошли L3 и сверена таблица совместимости клиентов. Сумма при записи сверена с `.dgst`
// релиза и с загрузкой (docs/compatibility.md). Расширяется выпуском xm.
func pinned() map[string]string {
	return map[string]string{
		"26.10.31": "e4bd9119f50ae7c41658b1abd0679ae06f98bd864a2907ff33f2f2cf7081b214",
		"26.11.9":  "b651f7e1d9966ee2c1b1ee1bf8b52c72771824d3065dce96bbc8bcc19ed95f82",
	}
}

// Pinned сообщает, входит ли версия в список закреплённых.
func Pinned(v string) bool { _, ok := pinned()[v]; return ok }

// Verified — проверенный диапазон этой версии xm: границы списка закреплённых.
func Verified() Range {
	var r Range
	for v := range pinned() {
		if r.Min == "" || Compare(v, r.Min) < 0 {
			r.Min = v
		}
		if r.Max == "" || Compare(v, r.Max) > 0 {
			r.Max = v
		}
	}
	return r
}

// SecurityFloor — граница безопасности: ниже неё upstream отозвал версии как небезопасные
// (v26.10.31 — экстренный выпуск, MPTCP у слушателей выключен). На версию ниже xm не
// переключает ни `--to`, ни `--rollback`; установленная такая версия — не ok (ADR-0051).
const SecurityFloor = "26.10.31"

// Insecure сообщает, ниже ли версия границы безопасности.
func Insecure(v string) bool { return Compare(v, SecurityFloor) < 0 }

// Contains сообщает, входит ли версия в диапазон.
func (r Range) Contains(v string) bool { return Compare(v, r.Min) >= 0 && Compare(v, r.Max) <= 0 }

// Compare сравнивает версии N.N.N покомпонентно: -1, 0, 1. Ввод проверен platform.ValidVersion.
func Compare(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range 3 {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
	}
	return 0
}

// Lookup — что нужно выбору версии от источника; настоящий — GitHub.
type Lookup interface {
	Latest(ctx context.Context) (Release, error)
	Tag(ctx context.Context, version string) (Release, error)
}

// ErrBelowRange — последний стабильный релиз старше проверенного диапазона: ставить нечего.
var ErrBelowRange = errors.New("последний стабильный релиз старше проверенного диапазона")

// Choose — старшая закреплённая версия не новее последнего стабильного релиза и сам последний
// стабильный (ADR-0043, ADR-0055): latest закреплён — он; иначе — релиз той версии по тегу.
func Choose(ctx context.Context, src Lookup) (target, latest Release, err error) {
	latest, err = src.Latest(ctx)
	if err != nil {
		return Release{}, Release{}, err
	}
	best := ""
	for v := range pinned() {
		if Compare(v, latest.Version()) <= 0 && (best == "" || Compare(v, best) > 0) {
			best = v
		}
	}
	switch {
	case best == "":
		return Release{}, latest, fmt.Errorf("%w: %s < %s", ErrBelowRange, latest.Version(), Verified().Min)
	case best == latest.Version():
		return latest, latest, nil
	}
	target, err = src.Tag(ctx, best)
	return target, latest, err
}

// checkFile — итог последней проверки обновления: его читает `xm status` без сети. Лежит в
// кэше update (docs/architecture/data-model.md §1).
const checkFile = cacheDir + "/update-check.json"

// Check — итог проверки: целевая версия внутри диапазона, последняя стабильная и когда проверено.
type Check struct {
	Target  string    `json:"target"`
	Latest  string    `json:"latest"`
	Checked time.Time `json:"checked"`
}

// Checks — запись и чтение итога последней проверки.
type Checks struct{ p platform.Platform }

func NewChecks(p platform.Platform) *Checks { return &Checks{p: p} }

// Save записывает итог атомарно (0600).
func (c *Checks) Save(ch Check) error {
	for _, dir := range []string{dataDir, cacheDir} {
		if err := c.p.FS().Mkdir(dir, 0o700, platform.Root()); err != nil {
			return fmt.Errorf("итог проверки: %w", err)
		}
	}
	data, err := json.Marshal(ch)
	if err != nil {
		return err
	}
	if err := c.p.FS().WriteFile(checkFile, data, 0o600, platform.Root()); err != nil {
		return fmt.Errorf("итог проверки: %w", err)
	}
	return nil
}

// Load читает итог; проверки не было — ok=false без ошибки. Версии в файле проверяются: файл
// печатается человеку.
func (c *Checks) Load() (ch Check, ok bool, err error) {
	data, err := c.p.FS().ReadFile(checkFile)
	if errors.Is(err, platform.ErrNotFound) {
		return Check{}, false, nil
	}
	if err != nil {
		return Check{}, false, fmt.Errorf("итог проверки: %w", err)
	}
	// Испорченный файл — отказ с подсказкой: xm update --check его перезаписывает (ADR-0043).
	if err := json.Unmarshal(data, &ch); err != nil {
		return Check{}, false, fmt.Errorf("итог проверки %s испорчен (%w): выполните xm update --check", checkFile, err)
	}
	if !platform.ValidVersion(ch.Target) || !platform.ValidVersion(ch.Latest) {
		return Check{}, false, fmt.Errorf("итог проверки %s испорчен (версия не вида N.N.N): выполните xm update --check", checkFile)
	}
	return ch, true, nil
}
