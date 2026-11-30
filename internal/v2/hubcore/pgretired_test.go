package hubcore

import (
	"context"
	"reflect"
	"testing"
)

// TestPGRetiredGroup: a Mirza bot still set to an inbound that was switched
// off gets the seller's active inbounds, not a user with no configs or an
// error.
func TestPGRetiredGroup(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	seed(t, s)
	if _, err := s.CreateNode(ctx, "fi-1", "Finland"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutInbound(ctx, "fi-tls", "fi-1", []byte(vlessTemplate), true); err != nil {
		t.Fatal(err)
	}
	_ = s.PutRep(ctx, Rep{ID: "ali", Name: "Ali", Enabled: true})
	_ = s.PutRep(ctx, Rep{ID: "bo", Name: "Bo", Enabled: true})
	if _, err := s.db.Exec(`UPDATE reps SET inbounds='de-vless,fi-tls' WHERE id='bo'`); err != nil {
		t.Fatal(err)
	}
	var oldID, newID int64
	_ = s.db.QueryRow(`SELECT rowid FROM inbounds WHERE tag='de-vless'`).Scan(&oldID)
	_ = s.db.QueryRow(`SELECT rowid FROM inbounds WHERE tag='fi-tls'`).Scan(&newID)

	for _, seller := range []string{"ali", "bo"} {
		if got, err := s.pgTags(ctx, seller, []int64{oldID}); err != nil || !reflect.DeepEqual(got, []string{"de-vless"}) {
			t.Fatalf("%s before: %v %v", seller, got, err)
		}
	}
	if err := s.SetInboundEnabled(ctx, "de-vless", false); err != nil {
		t.Fatal(err)
	}
	for _, seller := range []string{"ali", "bo"} {
		if got, err := s.pgTags(ctx, seller, []int64{oldID}); err != nil || !reflect.DeepEqual(got, []string{"fi-tls"}) {
			t.Fatalf("%s asks for the retired group: %v %v", seller, got, err)
		}
		if got, err := s.pgTags(ctx, seller, []int64{oldID, newID}); err != nil || !reflect.DeepEqual(got, []string{"fi-tls"}) {
			t.Fatalf("%s asks for both: %v %v", seller, got, err)
		}
		if _, err := s.pgTags(ctx, seller, []int64{9999}); err == nil {
			t.Fatalf("%s: an unknown group is still an error", seller)
		}
	}
}
