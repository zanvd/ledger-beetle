// Package chunk splits a batch of events into TigerBeetle-sized requests.
//
// TigerBeetle enforces a hard per-request event cap and rejects anything
// larger outright rather than truncating it, so an oversized batch has to be
// split before it goes out. Splitting is not a plain slice-up: linked event
// chains are only honored within a single submitted batch, so a chain must
// never straddle two requests.
package chunk

// Range is a half-open index range [Start, End) into the caller's slice.
type Range struct {
	Start int
	End   int
}

// Len reports how many items the range covers.
func (r Range) Len() int {
	return r.End - r.Start
}

// Plan splits n items into chunks of at most maxSize, without ever splitting a
// linked chain across two chunks. linked(i) reports whether item i has
// TigerBeetle's Linked flag set, i.e. whether it chains into i+1; a chain
// closes at the first item whose flag is unset, or at the last item.
//
// Chains are packed greedily: consecutive whole chains share a chunk for as
// long as they fit, and a chain that would overflow the current chunk opens
// the next one instead. A chain longer than maxSize cannot fit in a single
// TigerBeetle request at all, so it is reported in oversized rather than
// folded into a chunk; items on either side of it still chunk normally. Since
// chunks are contiguous ranges, an oversized chain acts as a hard boundary
// between the chunks before and after it.
//
// The returned ranges, taken together and ordered by Start, cover [0, n)
// exactly: no gaps, no overlaps, every index accounted for in one or the
// other. Either slice is nil when it holds nothing, so a request that needs no
// splitting yields a single chunk and no oversized ranges. A non-positive
// maxSize leaves every chain oversized, as no chain can fit.
func Plan(n int, maxSize int, linked func(i int) bool) (chunks []Range, oversized []Range) {
	if n <= 0 {
		return nil, nil
	}

	if maxSize > 0 {
		chunks = make([]Range, 0, (n-1)/maxSize+1)
	}

	// The chunk being packed and the chain being walked both start out empty
	// at index 0; a chunk stays open until a chain fails to fit into it.
	chunkStart, chunkEnd := 0, 0
	chainStart := 0
	for i := 0; i < n; i++ {
		if i < n-1 && linked(i) {
			// The chain continues into the next item.
			continue
		}

		chainEnd := i + 1
		switch {
		case chainEnd-chainStart > maxSize:
			// The chain cannot fit in a request of its own, so it can only be
			// reported, never packed. Flush whatever precedes it and resume
			// packing after it.
			if chunkEnd > chunkStart {
				chunks = append(chunks, Range{Start: chunkStart, End: chunkEnd})
			}
			oversized = append(oversized, Range{Start: chainStart, End: chainEnd})
			chunkStart, chunkEnd = chainEnd, chainEnd
		case chainEnd-chunkStart > maxSize:
			// The chain does not fit alongside what is already packed, so it
			// opens the next chunk instead of being split.
			chunks = append(chunks, Range{Start: chunkStart, End: chunkEnd})
			chunkStart, chunkEnd = chainStart, chainEnd
		default:
			chunkEnd = chainEnd
		}

		chainStart = chainEnd
	}
	if chunkEnd > chunkStart {
		chunks = append(chunks, Range{Start: chunkStart, End: chunkEnd})
	}

	if len(chunks) == 0 {
		chunks = nil
	}
	return chunks, oversized
}
