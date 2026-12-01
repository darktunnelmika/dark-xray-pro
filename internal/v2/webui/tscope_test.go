package webui

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestLocalHelpersAreDefined: T (Persian or English text) is defined inside
// each page function, not globally. A page that calls T without its own
// definition throws "T is not defined" and shows nothing (the sub-seller
// page did, after its delete button was added).
func TestLocalHelpersAreDefined(t *testing.T) {
	raw, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	top := regexp.MustCompile(`^(async\s+)?function\s+(\w+)|^const\s+(\w+)\s*=\s*(async\s*)?\(`)
	use := regexp.MustCompile(`(^|[^\w.$])T\(`)
	def := regexp.MustCompile(`(const|let|var)\s+T\s*=|function\s+T\(`)
	name, body := "", []string{}
	check := func() {
		b := strings.Join(body, "\n")
		if name != "" && use.MatchString(b) && !def.MatchString(b) {
			t.Errorf("%s calls T without defining it", name)
		}
	}
	for _, l := range strings.Split(string(raw), "\n") {
		if m := top.FindStringSubmatch(l); m != nil {
			check()
			name, body = m[2]+m[3], nil
		}
		body = append(body, l)
	}
	check()
}
