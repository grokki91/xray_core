package app

import (
	"strings"
	"testing"
)

func TestField(t *testing.T) {
	s := installed(t)
	cmds, err := s.app.Field(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(cmds) != 2 {
		t.Fatalf("у установки только IPv4: нужны 2 строки, получено %d", len(cmds))
	}
	for _, c := range cmds {
		if !strings.Contains(c.Line, "'example.com:443:203.0.113.10:") || !strings.Contains(c.Line, "XM-FIELD 1 ipv4") {
			t.Errorf("строка не из состояния: %s", c.Line)
		}
	}
}

func TestFieldNeedsInstall(t *testing.T) {
	s := newSys(t)
	if _, err := s.app.Field(ctx(t)); Classify(err).Class != ClassPreflight {
		t.Fatalf("без установки нужен код 3, получено %v", err)
	}
}
