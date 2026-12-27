package quota

import (
	"context"
	"fmt"
	"testing"
)

type memStore struct {
	rows     map[UsageRow]uint64
	addCalls int
	failAdd  bool
}

func newMemStore() *memStore { return &memStore{rows: map[UsageRow]uint64{}} }

func (m *memStore) LoadWindow(_ context.Context, w uint64) ([]UsageRow, error) {
	var out []UsageRow
	for r, n := range m.rows {
		if r.Window == w {
			out = append(out, UsageRow{Window: r.Window, ContractID: r.ContractID, Name: r.Name, Used: n})
		}
	}
	return out, nil
}

func (m *memStore) AddUsage(_ context.Context, rows []UsageRow) error {
	m.addCalls++
	if m.failAdd {
		return errTest
	}
	for _, r := range rows {
		m.rows[UsageRow{Window: r.Window, ContractID: r.ContractID, Name: r.Name}] += r.Used
	}
	return nil
}

type testErr struct{}

func (testErr) Error() string { return "store down" }

var errTest error = testErr{}

// limits: window = 864 ledgers, so window total = daily*864/17280 = daily/20.
func testLimits() Limits {
	return Limits{
		DailyBudget:       1000000, // window total 50,000
		WindowLedgers:     864,
		ContractWindowCap: 3,
		NameDaily:         map[string]uint64{"transfer": 500000, "mint": 200000, "burn": 200000, "clawback": 100000},
	}
}

func admitCommit(t *testing.T, l *Ledger, cands []Candidate) []bool {
	t.Helper()
	ok, err := l.Admit(context.Background(), cands)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestWindowBudgetsDerivedFromDaily(t *testing.T) {
	l := testLimits()
	if got := l.windowTotal(); got != 50000 {
		t.Fatalf("window total: got %d want 50000", got)
	}
	if got := l.windowName("transfer"); got != 25000 {
		t.Fatalf("transfer window: got %d want 25000", got)
	}
}

func TestContractCapStopsOneContractDominating(t *testing.T) {
	led, _ := NewLedger(testLimits(), newMemStore())
	var cands []Candidate
	for i := 0; i < 10; i++ {
		cands = append(cands, Candidate{Ledger: 100, ContractID: "BUSY", Name: "transfer"})
	}
	got := admitCommit(t, led, cands)
	taken := 0
	for _, v := range got {
		if v {
			taken++
		}
	}
	if taken != 3 {
		t.Fatalf("busy contract should take 3 (cap), took %d", taken)
	}
}

func TestOtherContractsStillGetCapacity(t *testing.T) {
	led, _ := NewLedger(testLimits(), newMemStore())
	cands := []Candidate{
		{Ledger: 100, ContractID: "BUSY", Name: "transfer"},
		{Ledger: 100, ContractID: "BUSY", Name: "transfer"},
		{Ledger: 100, ContractID: "BUSY", Name: "transfer"},
		{Ledger: 100, ContractID: "BUSY", Name: "transfer"}, // over cap
		{Ledger: 101, ContractID: "QUIET", Name: "transfer"},
	}
	got := admitCommit(t, led, cands)
	if got[3] {
		t.Fatal("4th busy event must be refused")
	}
	if !got[4] {
		t.Fatal("quiet contract must still be admitted")
	}
}

func TestNameFloorProtectsRareEventsFromBusyOnes(t *testing.T) {
	// Window total 2000. Floors: transfer 1000, mint 500, burn 300, clawback 200.
	lim := Limits{
		DailyBudget:       2000,
		WindowLedgers:     17280,
		ContractWindowCap: 1000000,
		NameDaily:         map[string]uint64{"transfer": 1000, "mint": 500, "burn": 300, "clawback": 200},
	}
	led, _ := NewLedger(lim, newMemStore())
	// The rare names appear first, so their floors are reserved from then on.
	admitCommit(t, led, []Candidate{
		{Ledger: 100, ContractID: "M0", Name: "mint"},
		{Ledger: 100, ContractID: "B0", Name: "burn"},
		{Ledger: 100, ContractID: "K0", Name: "clawback"},
	})
	var transfers []Candidate
	for i := 0; i < 1500; i++ {
		transfers = append(transfers, Candidate{Ledger: 100, ContractID: "C" + itoa(i), Name: "transfer"})
	}
	gotT := admitCommit(t, led, transfers)
	if countTrue(gotT) != 1000 {
		t.Fatalf("transfer must leave the owed floors of mint, burn, clawback: took %d, want 1000", countTrue(gotT))
	}
	var mints []Candidate
	for i := 1; i < 600; i++ {
		mints = append(mints, Candidate{Ledger: 100, ContractID: "M" + itoa(i), Name: "mint"})
	}
	gotM := admitCommit(t, led, mints)
	if countTrue(gotM) != 499 {
		t.Fatalf("mint must reach its floor of 500 (1 already taken), got %d more", countTrue(gotM))
	}
}

func TestUnusedFloorsAreNotWasted(t *testing.T) {
	lim := Limits{
		DailyBudget:       2000,
		WindowLedgers:     17280,
		ContractWindowCap: 1000000,
		NameDaily:         map[string]uint64{"transfer": 1000, "mint": 500, "burn": 300, "clawback": 200},
	}
	led, _ := NewLedger(lim, newMemStore())
	var transfers []Candidate
	for i := 0; i < 1900; i++ {
		transfers = append(transfers, Candidate{Ledger: 100, ContractID: "C" + itoa(i), Name: "transfer"})
	}
	got := admitCommit(t, led, transfers)
	if countTrue(got) != 1900 {
		t.Fatalf("with no other events, transfer may use the spare window: took %d, want 1900", countTrue(got))
	}
}

func countTrue(v []bool) int {
	n := 0
	for _, b := range v {
		if b {
			n++
		}
	}
	return n
}

func TestUnlistedNameTakenFromSpareCapacity(t *testing.T) {
	led, _ := NewLedger(testLimits(), newMemStore())
	got := admitCommit(t, led, []Candidate{{Ledger: 100, ContractID: "X", Name: "fee"}})
	if !got[0] {
		t.Fatal("unlisted name should be taken when nothing else needs the capacity")
	}
}

func TestUnlistedNameCannotTakeReservedFloor(t *testing.T) {
	// Window total 864, transfer floor 864. Once transfer has appeared, its unused
	// floor is reserved, so an unlisted name gets nothing from the window.
	lim := Limits{DailyBudget: 17280, WindowLedgers: 864, ContractWindowCap: 100000, NameDaily: map[string]uint64{"transfer": 17280}}
	led, _ := NewLedger(lim, newMemStore())
	cands := []Candidate{{Ledger: 100, ContractID: "T", Name: "transfer"}}
	for i := 0; i < 1000; i++ {
		cands = append(cands, Candidate{Ledger: 100, ContractID: fmt.Sprintf("F%d", i), Name: "fee"})
	}
	got := admitCommit(t, led, cands)
	if !got[0] {
		t.Fatal("transfer should be taken")
	}
	for i := 1; i < len(got); i++ {
		if got[i] {
			t.Fatal("unlisted name took capacity reserved for transfer")
		}
	}
}

func TestUnlistedNameFillsWindowWhenNothingElseSeen(t *testing.T) {
	lim := Limits{DailyBudget: 17280, WindowLedgers: 864, ContractWindowCap: 100000, NameDaily: map[string]uint64{"transfer": 17280}}
	led, _ := NewLedger(lim, newMemStore())
	var cands []Candidate
	for i := 0; i < 1000; i++ {
		cands = append(cands, Candidate{Ledger: 100, ContractID: fmt.Sprintf("F%d", i), Name: "fee"})
	}
	got := admitCommit(t, led, cands)
	n := 0
	for _, ok := range got {
		if ok {
			n++
		}
	}
	if n != 864 {
		t.Fatalf("admitted %d unlisted events, want the full window total 864", n)
	}
}

func TestNewWindowGetsFreshBudget(t *testing.T) {
	lim := testLimits()
	lim.ContractWindowCap = 1
	led, _ := NewLedger(lim, newMemStore())
	first := admitCommit(t, led, []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}})
	second := admitCommit(t, led, []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}})
	third := admitCommit(t, led, []Candidate{{Ledger: 900, ContractID: "A", Name: "transfer"}}) // next window (900/864 = 1)
	if !first[0] || second[0] || !third[0] {
		t.Fatalf("want first=true second=false third=true, got %v %v %v", first, second, third)
	}
}

func TestDiscardDoesNotCountUnstoredEvents(t *testing.T) {
	lim := testLimits()
	lim.ContractWindowCap = 1
	led, _ := NewLedger(lim, newMemStore())
	if _, err := led.Admit(context.Background(), []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}}); err != nil {
		t.Fatal(err)
	}
	led.Discard() // persist failed, so this event was not stored
	got := admitCommit(t, led, []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}})
	if !got[0] {
		t.Fatal("discarded admission must not use the quota")
	}
}

func TestCommitFailureKeepsCountsPending(t *testing.T) {
	st := newMemStore()
	st.failAdd = true
	led, _ := NewLedger(testLimits(), st)
	if _, err := led.Admit(context.Background(), []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}}); err != nil {
		t.Fatal(err)
	}
	if err := led.Commit(context.Background()); err == nil {
		t.Fatal("commit must report the store error")
	}
	if _, err := led.Admit(context.Background(), nil); err == nil {
		t.Fatal("admit must refuse while a commit is still pending")
	}
}

func TestCountsSurviveRestart(t *testing.T) {
	lim := testLimits()
	lim.ContractWindowCap = 2
	st := newMemStore()
	led1, _ := NewLedger(lim, st)
	admitCommit(t, led1, []Candidate{
		{Ledger: 100, ContractID: "A", Name: "transfer"},
		{Ledger: 100, ContractID: "A", Name: "transfer"},
	})
	led2, _ := NewLedger(lim, st) // new process, same store
	got := admitCommit(t, led2, []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}})
	if got[0] {
		t.Fatal("restart must not reset the contract budget within the window")
	}
}

func TestValidateRejectsOverBudget(t *testing.T) {
	lim := testLimits()
	lim.NameDaily["transfer"] = 2000000
	if err := lim.Validate(); err == nil {
		t.Fatal("name budgets above daily budget must be rejected")
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	return string(b)
}

func TestSeenNameKeptWhenNothingTaken(t *testing.T) {
	lim := Limits{
		DailyBudget:       2000,
		WindowLedgers:     17280,
		ContractWindowCap: 1,
		NameDaily:         map[string]uint64{"transfer": 1000, "mint": 500},
	}
	led, _ := NewLedger(lim, newMemStore())
	admitCommit(t, led, []Candidate{{Ledger: 100, ContractID: "A", Name: "transfer"}})
	// Contract A already took its one event this window, so this mint is refused by the cap.
	got := admitCommit(t, led, []Candidate{{Ledger: 100, ContractID: "A", Name: "mint"}})
	if got[0] {
		t.Fatal("contract A is already at its cap of 1, so this event must be refused")
	}
	// Mint was seen, so transfer must now leave mint's owed floor of 500.
	var transfers []Candidate
	for i := 0; i < 2000; i++ {
		transfers = append(transfers, Candidate{Ledger: 100, ContractID: "T" + itoa(i), Name: "transfer"})
	}
	gotT := admitCommit(t, led, transfers)
	// 1500 may be taken in total for transfer (2000 minus mint's owed 500); one was already taken.
	if countTrue(gotT) != 1499 {
		t.Fatalf("with mint seen, transfer may reach 1500 in total; took %d more, want 1499", countTrue(gotT))
	}
}
