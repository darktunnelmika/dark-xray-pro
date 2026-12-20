package tgbot

import (
	"bytes"
	"strings"
	"testing"
)

// A backup too big for Telegram goes in numbered parts that join back to it.
func TestBackupParts(t *testing.T) {
	small := []byte("small")
	if p := backupParts("b.dkb", small, "cap"); len(p) != 1 || p[0].name != "b.dkb" || p[0].caption != "cap" {
		t.Fatalf("small: %+v", p)
	}
	big := bytes.Repeat([]byte{7}, 2*tgDocMax+10)
	p := backupParts("b.dkb", big, "cap")
	if len(p) != 3 || p[0].name != "b.dkb.part01" || p[2].name != "b.dkb.part03" || len(p[2].data) != 10 {
		t.Fatalf("parts: %d", len(p))
	}
	if !strings.HasPrefix(p[0].caption, "cap") || !strings.Contains(p[0].caption, "b.dkb.part01+b.dkb.part02+b.dkb.part03") || strings.Contains(p[1].caption, "cap") {
		t.Fatalf("captions: %q / %q", p[0].caption, p[1].caption)
	}
	var joined []byte
	for _, x := range p {
		if len(x.data) > tgDocMax {
			t.Fatalf("part too big: %d", len(x.data))
		}
		joined = append(joined, x.data...)
	}
	if !bytes.Equal(joined, big) {
		t.Fatal("parts do not join back")
	}
}
