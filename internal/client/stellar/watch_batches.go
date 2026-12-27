package stellar

import "strings"

// WatchSpec is one contract to read and the event names to keep for it.
// EventNames nil means the default event names apply.
type WatchSpec struct {
	ContractID string
	EventNames []string
}

// WatchBatch is one getEvents request's worth of contracts. Every contract in a
// batch shares the same event-name filter, which is what one RPC request can express.
type WatchBatch struct {
	ContractIDs []string
	EventNames  []string
}

// BuildWatchBatches groups watches by their event-name set, then splits each group
// into batches of at most batchSize contracts. defaultEvents applies to watches with
// no names of their own. With no watches it returns one batch for all contracts.
func BuildWatchBatches(watches []WatchSpec, defaultEvents []string, batchSize int) []WatchBatch {
	if batchSize <= 0 {
		batchSize = 25
	}
	if len(watches) == 0 {
		return []WatchBatch{{EventNames: defaultEvents}}
	}

	type group struct {
		names []string
		ids   []string
	}
	var groups []*group
	byKey := make(map[string]*group)
	for _, w := range watches {
		names := w.EventNames
		if names == nil {
			names = defaultEvents
		}
		key := strings.Join(names, "|")
		g, ok := byKey[key]
		if !ok {
			g = &group{names: names}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.ids = append(g.ids, w.ContractID)
	}

	var out []WatchBatch
	for _, g := range groups {
		for i := 0; i < len(g.ids); i += batchSize {
			end := i + batchSize
			if end > len(g.ids) {
				end = len(g.ids)
			}
			out = append(out, WatchBatch{
				ContractIDs: append([]string(nil), g.ids[i:end]...),
				EventNames:  append([]string(nil), g.names...),
			})
		}
	}
	return out
}
