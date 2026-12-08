package reader

import (
	"encoding/json"
	"testing"

	"github.com/elastic/go-elasticsearch/v8/typedapi/core/search"
)

func TestParseUserDefinedDocCount(t *testing.T) {
	// a user-defined aggregation named doc_count (7) which differs from the total hits (42),
	// next to buckets having their usual numeric doc_count (15)
	body := `{"took":1,"timed_out":false,"_shards":{"total":1,"successful":1,"failed":0},
		"hits":{"total":{"value":42,"relation":"eq"},"hits":[]},
		"aggregations":{
			"doc_count":{"value":7},
			"by_status":{"buckets":[{"key":"sent","doc_count":15}]}
		}}`
	var response search.Response
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatal(err)
	}

	data, err := Parse(&response)
	if err != nil {
		t.Fatal(err)
	}

	if value := data.Aggregates.Aggs["doc_count"].Value; value != 7.0 {
		t.Errorf("expected the user-defined doc_count 7, got %v", value)
	}
	buckets := data.Aggregates.Buckets["by_status"]
	if len(buckets) != 1 {
		t.Fatalf("expected one bucket, got %d", len(buckets))
	}
	if value := buckets[0].Aggs["doc_count"].Value; value != 15.0 {
		t.Errorf("expected the doc_count of the bucket 15, got %v", value)
	}
}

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
