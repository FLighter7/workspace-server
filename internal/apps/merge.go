package apps

import (
	"fmt"
	"sort"
	"time"
)

// MergeResult is what Merge did.
type MergeResult struct {
	// Gone are the apps this server lists that the family removed: the
	// caller removes them with their data and devices (Remove then keeps
	// the family's removal).
	Gone []string
	// Changed reports whether the list changed.
	Changed bool
	// Ahead reports whether this list holds something the one merged in
	// lacks: an app, a removal, or a name, quota or addition changed later.
	// Its server should then tell the other its list.
	Ahead bool
}

// takeTheirs reports whether a change made at theirs wins over one made at
// ours.
func takeTheirs(theirs, ours time.Time, tiesTheirs bool) bool {
	c := theirs.Compare(ours)
	return c > 0 || (c == 0 && tiesTheirs)
}

// Merge takes list and removed, the app list of another server of the
// family, into this one, so that every server of a family lists the same
// apps once they have told one another theirs:
//
//   - removals are the union; a removal removes the addition it names (an
//     app whose AddedAt it names) on every server, and nothing else: an app
//     added again, or another server's own addition of the same id, lives;
//   - an app's name and quota take the later of two changes, on equal
//     times the main's, which theirsWinTies says the list merged in is;
//   - two living additions of one id are one app, whose AddedAt is the
//     later of the two;
//   - a living app only the list merged in holds is added here.
//
// An app this server lists that the family removed is not deleted here: it
// is in Gone, for the caller to remove with its data. An entry that is not
// valid is left out. A quota out of range is not taken.
func (r *Registry) Merge(list []App, removed []Removal, theirsWinTies bool) (MergeResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.catchUp(); err != nil {
		return MergeResult{}, fmt.Errorf("%w: fix the list first: %v", ErrInvalid, err)
	}
	var res MergeResult
	prevApps, prevRemoved := r.apps, r.removed
	apps := make(map[string]App, len(r.apps))
	for id, a := range r.apps {
		apps[id] = a
	}
	gone := make(map[string]Removal, len(r.removed))
	for k, rm := range r.removed {
		gone[k] = rm
	}

	theirGone := map[string]bool{}
	for _, rm := range removed {
		if !ValidID(rm.ID) {
			continue
		}
		rm.At, rm.Added = rm.At.UTC(), rm.Added.UTC()
		k := rm.key()
		theirGone[k] = true
		if _, ok := gone[k]; !ok {
			gone[k] = rm
			res.Changed = true
		}
	}
	for k := range gone {
		if !theirGone[k] {
			res.Ahead = true
		}
	}
	dead := func(a App) bool {
		_, ok := gone[removalKey(a.ID, a.AddedAt)]
		return ok
	}

	theirs := map[string]bool{}
	for _, in := range list {
		a, err := normalize(in)
		if err != nil {
			continue
		}
		a.NameAt, a.QuotaAt, a.AddedAt = a.NameAt.UTC(), a.QuotaAt.UTC(), a.AddedAt.UTC()
		if dead(a) {
			continue // an addition the family removed: not taken, and nothing taken from it
		}
		theirs[a.ID] = true
		ours, ok := apps[a.ID]
		if !ok {
			apps[a.ID] = a
			res.Changed = true
			continue
		}
		if dead(ours) {
			continue // gone here; theirs is another addition, which a later merge takes
		}
		if takeTheirs(a.NameAt, ours.NameAt, theirsWinTies) {
			if ours.Name != a.Name || !ours.NameAt.Equal(a.NameAt) {
				ours.Name, ours.NameAt, res.Changed = a.Name, a.NameAt, true
			}
		} else if ours.Name != a.Name || !ours.NameAt.Equal(a.NameAt) {
			res.Ahead = true
		}
		if takeTheirs(a.QuotaAt, ours.QuotaAt, theirsWinTies) {
			if ours.Quota != a.Quota || !ours.QuotaAt.Equal(a.QuotaAt) {
				ours.Quota, ours.QuotaAt, res.Changed = a.Quota, a.QuotaAt, true
			}
		} else if ours.Quota != a.Quota || !ours.QuotaAt.Equal(a.QuotaAt) {
			res.Ahead = true
		}
		switch c := a.AddedAt.Compare(ours.AddedAt); {
		case c > 0:
			ours.AddedAt, res.Changed = a.AddedAt, true
		case c < 0:
			res.Ahead = true
		}
		apps[a.ID] = ours
	}
	for id, a := range apps {
		switch {
		case dead(a) && a.Excluded:
			delete(apps, id) // nothing of it here to remove
			res.Changed = true
		case dead(a):
			res.Gone = append(res.Gone, id)
		case !theirs[id]:
			res.Ahead = true
		}
	}
	sort.Strings(res.Gone)

	if !res.Changed {
		return res, nil
	}
	r.apps, r.removed = apps, gone
	if err := r.write(); err != nil {
		r.apps, r.removed = prevApps, prevRemoved
		return MergeResult{}, err
	}
	return res, nil
}
