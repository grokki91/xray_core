package export

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var reRun = regexp.MustCompile(`M(\d+) (\d+)h(\d+)v1h-(\d+)z`)

// decodeSVG читает путь SVG обратно в матрицу модулей без поля тишины.
func decodeSVG(t *testing.T, svg string) [][]bool {
	t.Helper()
	m := regexp.MustCompile(`viewBox="0 0 (\d+) (\d+)"`).FindStringSubmatch(svg)
	if m == nil || m[1] != m[2] {
		t.Fatalf("нет квадратного viewBox")
	}
	total, _ := strconv.Atoi(m[1])
	n := total - 2*quietZone
	rows := make([][]bool, n)
	for i := range rows {
		rows[i] = make([]bool, n)
	}
	d := regexp.MustCompile(`<path fill="#000" d="([^"]*)"/>`).FindStringSubmatch(svg)
	if d == nil {
		t.Fatal("нет пути модулей")
	}
	if rest := reRun.ReplaceAllString(d[1], ""); rest != "" {
		t.Fatalf("в пути лишнее: %q", rest)
	}
	for _, r := range reRun.FindAllStringSubmatch(d[1], -1) {
		x, _ := strconv.Atoi(r[1])
		y, _ := strconv.Atoi(r[2])
		w, _ := strconv.Atoi(r[3])
		if r[3] != r[4] || x < quietZone || y < quietZone || y-quietZone >= n || x-quietZone+w > n {
			t.Fatalf("отрезок вне матрицы: %q", r[0])
		}
		for i := 0; i < w; i++ {
			rows[y-quietZone][x-quietZone+i] = true
		}
	}
	return rows
}

// SVG кодирует ровно ту же строку, что показана ссылкой, — ту же матрицу, что у терминала.
func TestQRSVGMatchesLink(t *testing.T) {
	for _, host := range []string{"192.0.2.10", "2001:db8::10", "vpn.example.com"} {
		p, e := testProfile(), testEndpoint(host)
		link, err := (URI{}).Export(p, e)
		if err != nil {
			t.Fatal(err)
		}
		a, err := (QRSVG{}).Export(p, e)
		if err != nil {
			t.Fatal(err)
		}
		if a.Format != "qr-svg" {
			t.Fatalf("формат %q", a.Format)
		}
		got := decodeSVG(t, a.Text)
		if !sameMatrix(t, got, link.Text) {
			t.Fatalf("%s: SVG не кодирует ссылку", host)
		}
		if sameMatrix(t, got, link.Text+"x") {
			t.Fatalf("%s: матрица не различает строки", host)
		}
		term, err := (QR{}).Export(p, e)
		if err != nil {
			t.Fatal(err)
		}
		tm := decode(t, term.Text)
		for y := range got {
			for x := range got[y] {
				if got[y][x] != tm[y][x] {
					t.Fatalf("%s: матрицы SVG и терминала расходятся в (%d,%d)", host, x, y)
				}
			}
		}
	}
}

// Эталон: вывод побайтно детерминирован, разметка — только фон и путь модулей.
func TestQRSVGGolden(t *testing.T) {
	a, err := (QRSVG{}).Export(testProfile(), testEndpoint("192.0.2.10"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/qr-ipv4.svg")
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != string(want) {
		t.Fatalf("SVG расходится с эталоном testdata/qr-ipv4.svg:\n%s", a.Text)
	}
}

func TestQRSVGFormat(t *testing.T) {
	if (QRSVG{}).Format() != "qr-svg" {
		t.Fatal("Format() не qr-svg")
	}
}

// Отказ ссылки — отказ SVG: ни рисунка, ни значений ввода в ошибке; в рисунке нет текста ввода.
func TestQRSVGRejects(t *testing.T) {
	p, e := testProfile(), testEndpoint("192.0.2.10")
	e.Preset = "reality-vision"
	a, err := (QRSVG{}).Export(p, e)
	if !errors.Is(err, ErrPreset) || a != (Artifact{}) {
		t.Fatalf("ошибка %v, артефакт %q", err, a.Text)
	}
	p, e = testProfile(), testEndpoint("192.0.2.10")
	e.PublicKey = testPBK + "B"
	if _, err := (QRSVG{}).Export(p, e); !errors.Is(err, ErrInput) || strings.Contains(err.Error(), testPBK) {
		t.Fatalf("ошибка %v", err)
	}
	ok, err := (QRSVG{}).Export(testProfile(), testEndpoint("vpn.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{testID, testPBK, testSID, "alice", "vpn.example.com"} {
		if strings.Contains(ok.Text, v) {
			t.Fatalf("в SVG значение ввода %q", v)
		}
	}
}
