package reader

import "testing"

func TestEnrichWithTotalHits(t *testing.T) {
	item := EnrichWithTotalHits(&Item{}, 42)
	if item.Aggs["doc_count"].Value != int64(42) {
		t.Errorf("expected doc_count to be the total hits, got %v", item.Aggs["doc_count"].Value)
	}

	userDefined := &Item{Aggs: map[string]*ItemAgg{"doc_count": {Value: 7.0}}}
	item = EnrichWithTotalHits(userDefined, 42)
	if item.Aggs["doc_count"].Value != 7.0 {
		t.Errorf("expected user-defined doc_count to be kept, got %v", item.Aggs["doc_count"].Value)
	}
}
