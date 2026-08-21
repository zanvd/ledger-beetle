package chunk

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// linkedAt builds a linked func reporting true for exactly the given indices,
// so a test case can describe its chains by listing the items that chain into
// the next one.
func linkedAt(indices ...int) func(i int) bool {
	set := make(map[int]bool, len(indices))
	for _, i := range indices {
		set[i] = true
	}
	return func(i int) bool { return set[i] }
}

func TestPlan(t *testing.T) {
	tests := []struct {
		name      string
		n         int
		maxSize   int
		linked    func(i int) bool
		chunks    []Range
		oversized []Range
	}{
		{
			name:    "no items at all",
			n:       0,
			maxSize: 3,
			linked:  linkedAt(),
		},
		{
			name:    "a single item",
			n:       1,
			maxSize: 3,
			linked:  linkedAt(),
			chunks:  []Range{{0, 1}},
		},
		{
			name:    "fewer items than the cap stay in one chunk",
			n:       2,
			maxSize: 5,
			linked:  linkedAt(),
			chunks:  []Range{{0, 2}},
		},
		{
			name:    "exactly the cap stays in one chunk",
			n:       5,
			maxSize: 5,
			linked:  linkedAt(),
			chunks:  []Range{{0, 5}},
		},
		{
			name:    "unchained items split evenly",
			n:       10,
			maxSize: 5,
			linked:  linkedAt(),
			chunks:  []Range{{0, 5}, {5, 10}},
		},
		{
			name:    "unchained items split with a remainder",
			n:       7,
			maxSize: 3,
			linked:  linkedAt(),
			chunks:  []Range{{0, 3}, {3, 6}, {6, 7}},
		},
		{
			name:    "a chain exactly filling a chunk is left whole",
			n:       6,
			maxSize: 3,
			linked:  linkedAt(0, 1),
			chunks:  []Range{{0, 3}, {3, 6}},
		},
		{
			name:    "a chain crossing a boundary moves to the next chunk",
			n:       6,
			maxSize: 4,
			linked:  linkedAt(2, 3),
			chunks:  []Range{{0, 2}, {2, 6}},
		},
		{
			name:    "short chains pack together into one chunk",
			n:       6,
			maxSize: 6,
			linked:  linkedAt(0, 2, 4),
			chunks:  []Range{{0, 6}},
		},
		{
			name:      "a chain longer than the cap is oversized on its own",
			n:         5,
			maxSize:   3,
			linked:    linkedAt(0, 1, 2, 3),
			oversized: []Range{{0, 5}},
		},
		{
			name:      "an oversized chain does not corrupt its neighbors",
			n:         9,
			maxSize:   3,
			linked:    linkedAt(2, 3, 4, 5),
			chunks:    []Range{{0, 2}, {7, 9}},
			oversized: []Range{{2, 7}},
		},
		{
			name:      "two oversized chains keep the chunks between them apart",
			n:         13,
			maxSize:   3,
			linked:    linkedAt(0, 1, 2, 3, 9, 10, 11),
			chunks:    []Range{{5, 8}, {8, 9}},
			oversized: []Range{{0, 5}, {9, 13}},
		},
		{
			name:    "a trailing open chain is packed like any other chain",
			n:       5,
			maxSize: 3,
			linked:  linkedAt(3, 4),
			chunks:  []Range{{0, 3}, {3, 5}},
		},
		{
			name:      "a trailing open chain longer than the cap is oversized",
			n:         6,
			maxSize:   3,
			linked:    linkedAt(2, 3, 4, 5),
			chunks:    []Range{{0, 2}},
			oversized: []Range{{2, 6}},
		},
		{
			name:      "a non-positive cap leaves every chain oversized",
			n:         3,
			maxSize:   0,
			linked:    linkedAt(1),
			oversized: []Range{{0, 1}, {1, 3}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunks, oversized := Plan(tt.n, tt.maxSize, tt.linked)

			if diff := cmp.Diff(tt.chunks, chunks); diff != "" {
				t.Errorf("unexpected chunks (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.oversized, oversized); diff != "" {
				t.Errorf("unexpected oversized ranges (-want +got):\n%s", diff)
			}

			assertPartitions(t, tt.n, tt.maxSize, tt.linked, chunks, oversized)
		})
	}
}

// assertPartitions checks the guarantees Plan documents, so a hand-written
// expectation above cannot quietly drift into something a caller could not
// actually submit: every index lands in exactly one range, no chunk exceeds the
// cap, and no chain is split.
func assertPartitions(
	t *testing.T,
	n int,
	maxSize int,
	linked func(i int) bool,
	chunks []Range,
	oversized []Range,
) {
	t.Helper()

	all := make([]Range, 0, len(chunks)+len(oversized))
	all = append(all, chunks...)
	all = append(all, oversized...)
	// Both slices are ascending on their own, so merging them by Start is
	// enough to walk the whole plan in index order.
	for i := 1; i < len(all); i++ {
		for j := i; j > 0 && all[j].Start < all[j-1].Start; j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}

	next := 0
	for _, r := range all {
		if r.Start != next {
			t.Errorf("expected the range after index %d to start there, got %+v", next, r)
		}
		if r.Len() <= 0 {
			t.Errorf("expected a non-empty range, got %+v", r)
		}
		next = r.End
	}
	if next != n {
		t.Errorf("expected the ranges to cover all %d items, got %d covered", n, next)
	}

	for _, c := range chunks {
		if c.Len() > maxSize {
			t.Errorf("expected chunk %+v to hold at most %d items, got %d", c, maxSize, c.Len())
		}
	}
	for _, o := range oversized {
		if o.Len() <= maxSize {
			t.Errorf("expected oversized range %+v to hold more than %d items", o, maxSize)
		}
	}

	for _, r := range all {
		// A range's last item must not chain into the next one, or the chain
		// it belongs to was split across two requests.
		if last := r.End - 1; last < n-1 && linked(last) {
			t.Errorf("expected range %+v not to split the chain at index %d", r, last)
		}
	}
}

func TestRangeLen(t *testing.T) {
	tests := []struct {
		name     string
		r        Range
		expected int
	}{
		{"empty", Range{}, 0},
		{"from the start", Range{0, 3}, 3},
		{"offset", Range{7, 10}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.r.Len(); got != tt.expected {
				t.Errorf("expected length %d, got %d", tt.expected, got)
			}
		})
	}
}
