// Package quota limits how many events are taken in. It never removes stored
// events: an event over its quota is skipped before it is stored, and the
// quota for the next window starts fresh.
package quota

import (
	"context"
	"fmt"
	"sync"
)

// LedgersPerDay is the number of ledgers in 24 hours at the Stellar close time.
const LedgersPerDay = 17280

// Limits are the intake budgets. Daily values are per 24 hours; they are spread
// over windows of WindowLedgers so the budget is used evenly through the day.
// A name's budget is a floor: once a name has appeared in a window, its unused
// floor is kept for it, and any other spare capacity can be used by other names.
// A name with no budget has no floor: it is taken only from spare capacity.
type Limits struct {
	DailyBudget       uint64
	WindowLedgers     uint32
	ContractWindowCap uint64
	// NameDaily maps an event name to its daily floor. Names not listed have no floor.
	NameDaily map[string]uint64
}

// Validate reports a configuration that cannot work.
func (l Limits) Validate() error {
	if l.DailyBudget == 0 {
		return fmt.Errorf("daily budget must be positive")
	}
	if l.WindowLedgers == 0 || l.WindowLedgers > LedgersPerDay {
		return fmt.Errorf("window ledgers must be between 1 and %d", LedgersPerDay)
	}
	if l.ContractWindowCap == 0 {
		return fmt.Errorf("contract window cap must be positive")
	}
	var sum uint64
	for name, v := range l.NameDaily {
		if v == 0 {
			return fmt.Errorf("event name %q has a zero budget", name)
		}
		sum += v
	}
	if sum > l.DailyBudget {
		return fmt.Errorf("event name budgets sum to %d, above the daily budget %d", sum, l.DailyBudget)
	}
	return nil
}

func (l Limits) windowOf(ledger uint32) uint64 {
	return uint64(ledger) / uint64(l.WindowLedgers)
}

func (l Limits) windowTotal() uint64 {
	return l.DailyBudget * uint64(l.WindowLedgers) / LedgersPerDay
}

// windowName is the name's floor for one window; 0 for a name with no budget.
func (l Limits) windowName(name string) uint64 {
	return l.NameDaily[name] * uint64(l.WindowLedgers) / LedgersPerDay
}

// Candidate is one event asking to be taken in.
type Candidate struct {
	Ledger     uint32
	ContractID string
	Name       string
}

// UsageRow is the number of events already taken for one contract and name in one window.
type UsageRow struct {
	Window     uint64
	ContractID string
	Name       string
	Used       uint64
}

// Store keeps the usage counters so a restart does not reset the window.
type Store interface {
	LoadWindow(ctx context.Context, window uint64) ([]UsageRow, error)
	AddUsage(ctx context.Context, rows []UsageRow) error
}

type counters struct {
	total      uint64
	byContract map[string]uint64
	byName     map[string]uint64
	// seen holds names that appeared in this window, taken in or not. Only seen
	// names keep their floor reserved, so an idle name does not waste capacity.
	seen map[string]bool
}

func newCounters() *counters {
	return &counters{byContract: map[string]uint64{}, byName: map[string]uint64{}, seen: map[string]bool{}}
}

func (c *counters) add(contract, name string, n uint64) {
	c.total += n
	c.byContract[contract] += n
	c.byName[name] += n
}

// Ledger decides which candidates are taken in. A batch is Admit, then the
// caller stores the admitted events, then Commit on success or Discard on failure.
type Ledger struct {
	mu        sync.Mutex
	limits    Limits
	store     Store
	committed map[uint64]*counters
	pending   map[uint64]*counters
	// pendingRows mirrors pending for the store, keyed by window, contract, name.
	pendingRows map[UsageRow]uint64
}

func NewLedger(limits Limits, store Store) (*Ledger, error) {
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	return &Ledger{
		limits:      limits,
		store:       store,
		committed:   map[uint64]*counters{},
		pending:     map[uint64]*counters{},
		pendingRows: map[UsageRow]uint64{},
	}, nil
}

// Admit returns, for each candidate in order, whether it is taken in. Taking in
// an event uses its contract, name, and window budget. Nothing is final until Commit.
func (l *Ledger) Admit(ctx context.Context, candidates []Candidate) ([]bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pending) > 0 {
		return nil, fmt.Errorf("admit called before the previous batch was committed or discarded")
	}
	out := make([]bool, len(candidates))
	for i, c := range candidates {
		nameBudget := l.limits.windowName(c.Name)
		w := l.limits.windowOf(c.Ledger)
		if err := l.load(ctx, w); err != nil {
			return nil, err
		}
		com := l.committed[w]
		pen := l.pending[w]
		if pen == nil {
			pen = newCounters()
			l.pending[w] = pen
		}
		pen.seen[c.Name] = true
		total := com.total + pen.total
		if total >= l.limits.windowTotal() {
			continue
		}
		if com.byContract[c.ContractID]+pen.byContract[c.ContractID] >= l.limits.ContractWindowCap {
			continue
		}
		used := com.byName[c.Name] + pen.byName[c.Name]
		if used >= nameBudget {
			// Past its own floor (or no floor at all): only spare capacity is
			// left, after the floors still owed to every other name.
			remaining := l.limits.windowTotal() - total
			if remaining <= l.reservedForOthers(c.Name, com, pen) {
				continue
			}
		}
		pen.add(c.ContractID, c.Name, 1)
		l.pendingRows[UsageRow{Window: w, ContractID: c.ContractID, Name: c.Name}]++
		out[i] = true
	}
	return out, nil
}

// reservedForOthers is the unused part of every other name's floor in this window.
func (l *Ledger) reservedForOthers(name string, com, pen *counters) uint64 {
	var owed uint64
	for other := range l.limits.NameDaily {
		if other == name || (!com.seen[other] && !pen.seen[other]) {
			continue
		}
		floor := l.limits.windowName(other)
		used := com.byName[other] + pen.byName[other]
		if used < floor {
			owed += floor - used
		}
	}
	return owed
}

// Commit saves the admitted counts after their events are stored. If the store
// write fails, the counts stay pending and the caller must not advance its cursor.
func (l *Ledger) Commit(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.pendingRows) == 0 {
		// Nothing taken in, but names seen in this batch still count as seen.
		for w, pen := range l.pending {
			if com := l.committed[w]; com != nil {
				for k := range pen.seen {
					com.seen[k] = true
				}
			}
		}
		l.pending = map[uint64]*counters{}
		return nil
	}
	rows := make([]UsageRow, 0, len(l.pendingRows))
	for r, n := range l.pendingRows {
		r.Used = n
		rows = append(rows, r)
	}
	if err := l.store.AddUsage(ctx, rows); err != nil {
		return err
	}
	for w, pen := range l.pending {
		com := l.committed[w]
		com.total += pen.total
		for k, v := range pen.byContract {
			com.byContract[k] += v
		}
		for k, v := range pen.byName {
			com.byName[k] += v
		}
		for k := range pen.seen {
			com.seen[k] = true
		}
	}
	l.pending = map[uint64]*counters{}
	l.pendingRows = map[UsageRow]uint64{}
	l.evictOld()
	return nil
}

// Discard drops the admitted counts for a batch whose events were not stored.
func (l *Ledger) Discard() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pending = map[uint64]*counters{}
	l.pendingRows = map[UsageRow]uint64{}
}

func (l *Ledger) load(ctx context.Context, w uint64) error {
	if _, ok := l.committed[w]; ok {
		return nil
	}
	rows, err := l.store.LoadWindow(ctx, w)
	if err != nil {
		return err
	}
	c := newCounters()
	for _, r := range rows {
		c.add(r.ContractID, r.Name, r.Used)
	}
	l.committed[w] = c
	return nil
}

// evictOld keeps the two newest windows in memory; older windows are never read again
// by live ingest, and backfill reloads them from the store when needed.
func (l *Ledger) evictOld() {
	if len(l.committed) <= 2 {
		return
	}
	var newest uint64
	for w := range l.committed {
		if w > newest {
			newest = w
		}
	}
	for w := range l.committed {
		if w+2 <= newest {
			delete(l.committed, w)
		}
	}
}
