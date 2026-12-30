package hubcore

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestNodeExitAddresses(t *testing.T) {
	s, _ := newStore(t)
	seed(t, s)
	ctx := context.Background()
	r := s.Routing(ctx)
	r.Exits = map[string]map[string]string{"de-1": {"not-ip": "10.0.0.2"}}
	if err := s.PutRouting(ctx, r); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	r.Exits = map[string]map[string]string{"de-1": {"62.50.145.20": "62.50.145.20"}, "other": {}}
	if err := s.PutRouting(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Routing(ctx).Exits["other"]; ok {
		t.Fatal("empty node entry kept")
	}
	c := renderFor(t, s, "de-1")
	found := false
	for _, o := range c.Outbounds {
		if o["tag"] == "exit-1" && o["sendThrough"] == "62.50.145.20" && o["protocol"] == "freedom" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no exit outbound: %v", c.Outbounds)
	}
	rules := c.Routing.Rules
	last := rules[len(rules)-1]
	if last["outboundTag"] != "exit-1" || !strings.Contains(ruleText(c), `"localIP":["62.50.145.20"]`) {
		t.Fatalf("exit rule must be last: %s", ruleText(c))
	}
	// The block rules still come first.
	if !strings.Contains(ruleText(c), "bittorrent") || strings.Index(ruleText(c), "bittorrent") > strings.Index(ruleText(c), "localIP") {
		t.Fatal("block rules must stay before the exit rule")
	}
}
