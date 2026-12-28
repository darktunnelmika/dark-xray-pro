package hubcore

import (
	"context"
	"encoding/json"
	"sort"
)

// Two marks a package can carry.
//
// Owner only. A reseller that sells panels (resale.go) offers every package
// of the owner's, at its own prices. The owner's small packages (a hundred
// gigabytes for a panel that is just starting) are for the owner's own bot:
// in a reseller's shop they would undercut the volumes that reseller
// chooses to sell, and a reseller who wants small volumes sells a volume of
// its choice (SellPanelCustom). So a package can be the owner's alone: the
// owner's bot, Mini App and site sell it; a reseller's bot, Mini App and
// hand-made panels do not see it, and a partner key sells it only when the
// owner names it for that key (partnerPackages).
//
// Top-up only. A package can be for charging a panel that exists and not
// for opening a new one: a small volume keeps a panel going (a trial panel
// that is being paid for the first time, reptrial.go), while a new panel
// still starts from the volumes the owner chose for that.
//
// The marks are kept beside the packages, not in them: the panel, the Mini
// App and the bot each save the package list in their own way, and a field
// one of them did not know would be lost the first time it saved.

const (
	ownerOnlyKey = "rep_sale_owner_only"
	topupOnlyKey = "rep_sale_topup_only"
)

func (s *Store) pkgMarks(ctx context.Context, key string) map[string]bool {
	var ids []string
	_ = json.Unmarshal([]byte(s.Setting(ctx, key)), &ids)
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// setPkgMark sets or lifts a mark. A package may be marked before it is
// added, so that it is never on sale unmarked in between; the mark of one
// that is deleted goes with it (dropPkgMarks).
func (s *Store) setPkgMark(ctx context.Context, key, id string, on bool) error {
	if id == "" || len(id) > 64 {
		return ErrInvalid
	}
	marks := s.pkgMarks(ctx, key)
	marks[id] = on
	return s.putPkgMarks(ctx, key, marks)
}

func (s *Store) putPkgMarks(ctx context.Context, key string, marks map[string]bool) error {
	ids := []string{}
	for k, v := range marks {
		if v {
			ids = append(ids, k)
		}
	}
	sort.Strings(ids)
	b, _ := json.Marshal(ids)
	return s.SetSetting(ctx, key, string(b))
}

// dropPkgMarks forgets the marks of packages that were deleted: before are
// the packages as they were, after as they are saved now. Marks of ids that
// were never packages stay (they wait for theirs to be added).
func (s *Store) dropPkgMarks(ctx context.Context, before, after []RepPackage) {
	kept := map[string]bool{}
	for _, p := range after {
		kept[p.ID] = true
	}
	var gone []string
	for _, p := range before {
		if !kept[p.ID] {
			gone = append(gone, p.ID)
		}
	}
	if len(gone) == 0 {
		return
	}
	for _, key := range []string{ownerOnlyKey, topupOnlyKey} {
		marks := s.pkgMarks(ctx, key)
		had := false
		for _, id := range gone {
			had = had || marks[id]
			delete(marks, id)
		}
		if had {
			_ = s.putPkgMarks(ctx, key, marks)
		}
	}
}

// OwnerOnlyPackages are the ids of the packages only the owner sells.
func (s *Store) OwnerOnlyPackages(ctx context.Context) map[string]bool {
	return s.pkgMarks(ctx, ownerOnlyKey)
}

func (s *Store) SetPackageOwnerOnly(ctx context.Context, id string, on bool) error {
	return s.setPkgMark(ctx, ownerOnlyKey, id, on)
}

// TopupOnlyPackages are the ids of the packages that charge a panel but do
// not open a new one.
func (s *Store) TopupOnlyPackages(ctx context.Context) map[string]bool {
	return s.pkgMarks(ctx, topupOnlyKey)
}

func (s *Store) SetPackageTopupOnly(ctx context.Context, id string, on bool) error {
	return s.setPkgMark(ctx, topupOnlyKey, id, on)
}

// PackagesFor are the packages a seller may sell: all of them for the owner
// (""), and for a reseller all but the owner's own.
func (s *Store) PackagesFor(ctx context.Context, seller string) []RepPackage {
	all := s.RepSale(ctx).Packages
	if seller == "" {
		return all
	}
	return withoutMarked(all, s.OwnerOnlyPackages(ctx))
}

// ForNewPanel leaves out the packages that only charge a panel.
func (s *Store) ForNewPanel(ctx context.Context, pkgs []RepPackage) []RepPackage {
	return withoutMarked(pkgs, s.TopupOnlyPackages(ctx))
}

func withoutMarked(pkgs []RepPackage, marked map[string]bool) []RepPackage {
	if len(marked) == 0 {
		return pkgs
	}
	out := make([]RepPackage, 0, len(pkgs))
	for _, p := range pkgs {
		if !marked[p.ID] {
			out = append(out, p)
		}
	}
	return out
}
