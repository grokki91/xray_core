package export

import (
	"strconv"
	"strings"

	"github.com/grokki91/xray_core/internal/store"
)

// QRSVG — QR-код в SVG для Web UI: та же матрица, что у формата qr, из той же ссылки uri.
// Один <path> из отрезков чёрных модулей по строкам на белом фоне; размер задаёт страница
// (только viewBox). Без текста, ссылок, скриптов и внешних ресурсов: в разметке нет значений
// ввода, кроме самих модулей.
type QRSVG struct{}

var _ Exporter = QRSVG{}

func (QRSVG) Format() string { return "qr-svg" }

// Export рисует матрицу ссылки; отказ ссылки — отказ SVG.
func (QRSVG) Export(p store.Profile, e Endpoint) (Artifact, error) {
	c, err := linkMatrix(p, e)
	if err != nil {
		return Artifact{}, err
	}
	total := strconv.Itoa(c.Size + 2*quietZone)
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ` + total + " " + total +
		`" shape-rendering="crispEdges"><rect width="` + total + `" height="` + total +
		`" fill="#fff"/><path fill="#000" d="`)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; {
			if !c.Black(x, y) {
				x++
				continue
			}
			run := 1
			for x+run < c.Size && c.Black(x+run, y) {
				run++
			}
			n := strconv.Itoa(run)
			b.WriteString("M" + strconv.Itoa(x+quietZone) + " " + strconv.Itoa(y+quietZone) +
				"h" + n + "v1h-" + n + "z")
			x += run
		}
	}
	b.WriteString(`"/></svg>` + "\n")
	return Artifact{Format: "qr-svg", Text: b.String()}, nil
}
