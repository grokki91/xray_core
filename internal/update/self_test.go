package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grokki91/xray_core/internal/platform"
)

var selfBin = []byte("\x7fELF фиктивный xm")

// selfEnv — релиз v0.2.0 с SHA256SUMS, подписанным ключом, созданным в тесте; sign меняет
// подпись перед выкладкой, nil — подписи в релизе нет.
func selfEnv(t *testing.T, sums string, sign ...func([]byte) []byte) (*platform.Fake, *Self) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(root+"/usr/local/lib", 0o755); err != nil {
		t.Fatal(err)
	}
	f := platform.NewFake(root, time.Time{})
	base := selfDownloadURL + "v0.2.0/"
	f.Serve(base+selfSums, []byte(sums))
	f.Serve(base+selfAsset, selfBin)
	sig := ed25519.Sign(priv, []byte(sums))
	for _, s := range sign {
		sig = s(sig)
	}
	if sig != nil {
		f.Serve(base+selfSig, sig)
	}
	return f, NewSelf(f, "", pemKey(der))
}

// pemKey — открытый ключ в виде PEM «PUBLIC KEY», как ReleaseKey.
func pemKey(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

// Подпись не подтверждена — ErrSignature до сверки сумм, файл не выложен (ADR-0055).
func TestSelfStageRejectsSignature(t *testing.T) {
	other, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherDER, err := x509.MarshalPKIXPublicKey(other)
	if err != nil {
		t.Fatal(err)
	}
	sums := selfSum() + "  xm-linux-amd64\n"
	for name, c := range map[string]struct {
		sign func([]byte) []byte
		key  func(string) string
	}{
		"нет подписи":       {sign: func([]byte) []byte { return nil }},
		"испорчена":         {sign: func(b []byte) []byte { b[0] ^= 1; return b }},
		"короткая":          {sign: func(b []byte) []byte { return b[:63] }},
		"ключ не закреплён": {key: func(string) string { return "" }},
		"чужой ключ":        {key: func(string) string { return pemKey(otherDER) }},
		"не PEM":            {key: func(string) string { return "%%%" }},
		"base64 без PEM":    {key: func(string) string { return base64.StdEncoding.EncodeToString(otherDER) }},
		"текст до блока":    {key: func(k string) string { return "x\n" + k }},
		"два блока":         {key: func(k string) string { return k + pemKey(otherDER) }},
		"другой тип": {key: func(k string) string {
			return strings.ReplaceAll(k, "PUBLIC KEY", "CERTIFICATE")
		}},
		"заголовок блока": {key: func(k string) string {
			return strings.Replace(k, "-----\n", "-----\nX-A: b\n\n", 1)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var opts []func([]byte) []byte
			if c.sign != nil {
				opts = append(opts, c.sign)
			}
			f, s := selfEnv(t, sums, opts...)
			if c.key != nil {
				s.key = c.key(s.key)
			}
			if err := s.Stage(ctx(t), Release{Tag: "v0.2.0"}); !errors.Is(err, ErrSignature) {
				t.Fatalf("ошибка %v", err)
			}
			if _, err := os.Stat(f.Path(platform.XMNextPath)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("файл выложен: %v", err)
			}
		})
	}
}

// Закреплённый ключ — Ed25519 в PEM, и install.sh несёт тот же: иначе один из путей установки
// отвергнет подписанный релиз (ADR-0055).
func TestReleaseKeyMatchesInstaller(t *testing.T) {
	if _, err := parseReleaseKey(ReleaseKey); err != nil {
		t.Fatal(err)
	}
	sh, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	line := "\n  local release_key=$'" + strings.ReplaceAll(ReleaseKey, "\n", `\n`) + "'\n"
	if !strings.Contains(string(sh), line) {
		t.Fatal("ключ в install.sh не совпадает с update.ReleaseKey")
	}
}

func selfSum() string {
	s := sha256.Sum256(selfBin)
	return hex.EncodeToString(s[:])
}

// Файл, чья сумма совпала с SHA256SUMS, выкладывается с правами 0755; в обеих записях, что
// читает install.sh.
func TestSelfStageVerifies(t *testing.T) {
	for _, line := range []string{"%s  xm-linux-amd64\n", "%s *xm-linux-amd64\n"} {
		f, s := selfEnv(t, "00  other\n"+fmt.Sprintf(line, selfSum()))
		if err := s.Stage(ctx(t), Release{Tag: "v0.2.0"}); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(f.Path(platform.XMNextPath))
		if err != nil || fi.Mode().Perm() != 0o755 {
			t.Fatalf("файл: %v %v", fi, err)
		}
	}
}

// Сумма не совпала или её нет — ErrIntegrity, файл не выложен.
func TestSelfStageRejects(t *testing.T) {
	for name, sums := range map[string]string{
		"чужая сумма": fmt.Sprintf("%064d  xm-linux-amd64\n", 0),
		"нет строки":  selfSum() + "  xm-linux-arm64\n",
		"не hex":      fmt.Sprintf("%064s  xm-linux-amd64\n", "z"),
	} {
		t.Run(name, func(t *testing.T) {
			f, s := selfEnv(t, sums)
			if err := s.Stage(ctx(t), Release{Tag: "v0.2.0"}); !errors.Is(err, ErrIntegrity) {
				t.Fatalf("ошибка %v", err)
			}
			if _, err := os.Stat(f.Path(platform.XMNextPath)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("файл выложен: %v", err)
			}
		})
	}
}

func TestNewerSelf(t *testing.T) {
	for _, c := range []struct {
		target, cur string
		want        bool
	}{{"0.2.0", "0.1.0", true}, {"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"0.1.0", "dev", true}} {
		if got := NewerSelf(c.target, c.cur); got != c.want {
			t.Errorf("%s над %s: %v", c.target, c.cur, got)
		}
	}
}
