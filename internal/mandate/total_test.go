package mandate

import (
	"testing"

	"agent-mandate/internal/money"
)

func TestTotal(t *testing.T) {
	limit := Limit{Alone: 100, AloneTotal: 300, Most: 500, MostTotal: 1000}
	yes, ask := Decision{true, false, "allowed"}, Decision{true, true, "needs approval"}
	over := Decision{false, false, OverTotal}
	for _, tt := range []struct {
		name       string
		limit      Limit
		alone, all money.Amount // what was paid before
		amount     money.Amount
		want       Decision
	}{
		{"the first", limit, 0, 0, 100, yes},
		{"exactly the total alone", limit, 200, 200, 100, yes},
		{"a little more", limit, 201, 201, 100, ask},
		{"what the person approved does not use up the part alone", limit, 200, 900, 100, yes},
		{"exactly the total", limit, 300, 900, 100, ask},
		{"over the total", limit, 0, 901, 100, over},
		{"over both", limit, 300, 1000, 1, over},
		{"always asked", Limit{Most: 500, MostTotal: 1000}, 0, 0, 1, ask},
		{"no totals is not unlimited", Limit{Alone: 100, Most: 500}, 0, 0, 1, over},
		{"no money", limit, 0, 0, 0, Decision{false, false, NoAmount}},
		{"negative", limit, 0, 0, -1, Decision{false, false, NoAmount}},
	} {
		if got := tt.limit.Total(Spent{tt.alone, tt.all}, tt.amount); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}
