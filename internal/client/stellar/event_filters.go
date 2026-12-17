package stellar

import (
	"fmt"

	rpc "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Stellar RPC accepts at most 5 filters per getEvents request, at most 5
// contract IDs per filter, and at most 5 topic filters per filter. A watch batch
// of 25 contracts therefore uses 5 filters of 5 contract IDs each.
const (
	maxRPCFilters            = 5
	maxContractIDsPerFilter  = 5
	maxTopicFiltersPerFilter = 5
)

// buildEventFilters builds the getEvents filters for one request. Contract IDs
// are grouped 5 per filter. Event names, when set, become topic filters
// "<name>, **" that match events whose first topic is that symbol.
func buildEventFilters(contractIDs, eventNames []string) ([]rpc.EventFilter, error) {
	topics, err := buildTopicFilters(eventNames)
	if err != nil {
		return nil, err
	}

	base := rpc.EventFilter{
		EventType: rpc.EventTypeSet{rpc.EventTypeContract: nil},
		Topics:    topics,
	}
	if len(contractIDs) == 0 {
		return []rpc.EventFilter{base}, nil
	}

	filters := make([]rpc.EventFilter, 0, (len(contractIDs)+maxContractIDsPerFilter-1)/maxContractIDsPerFilter)
	for i := 0; i < len(contractIDs); i += maxContractIDsPerFilter {
		end := i + maxContractIDsPerFilter
		if end > len(contractIDs) {
			end = len(contractIDs)
		}
		f := base
		f.ContractIDs = append([]string(nil), contractIDs[i:end]...)
		filters = append(filters, f)
	}
	if len(filters) > maxRPCFilters {
		return nil, fmt.Errorf("watch batch needs %d filters; RPC allows %d per request", len(filters), maxRPCFilters)
	}
	return filters, nil
}

func buildTopicFilters(eventNames []string) ([]rpc.TopicFilter, error) {
	if len(eventNames) == 0 {
		return nil, nil
	}
	if len(eventNames) > maxTopicFiltersPerFilter {
		return nil, fmt.Errorf("at most %d event names per watch, got %d", maxTopicFiltersPerFilter, len(eventNames))
	}
	out := make([]rpc.TopicFilter, 0, len(eventNames))
	for _, name := range eventNames {
		sym := xdr.ScSymbol(name)
		scv := xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}
		zeroOrMore := rpc.WildCardZeroOrMore
		out = append(out, rpc.TopicFilter{
			{ScVal: &scv},
			{Wildcard: &zeroOrMore},
		})
	}
	return out, nil
}
