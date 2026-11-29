package fact

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/elastic/go-elasticsearch/v8/typedapi/core/deletebyquery"
	"github.com/elastic/go-elasticsearch/v8/typedapi/types/enums/conflicts"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-sdk/v5/elasticsearch"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/coordinator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	"github.com/myrteametrics/myrtea-sdk/v5/engine"
	"github.com/myrteametrics/myrtea-sdk/v5/index"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// ExecuteFact executes a fact and returns the result
func ExecuteFact(
	ti time.Time,
	f engine.Fact, situationID int64, situationInstanceID int64, parameters map[string]interface{},
	nhit int, offset int, update bool,
) (*reader.WidgetData, error) {

	f.ContextualizeDimensions(ti)
	err := f.ContextualizeCondition(ti, parameters)
	if err != nil {
		return nil, err
	}

	searchRequest, err := elasticsearch.ConvertFactToSearchRequestV8(f, ti, parameters)
	if err != nil {
		zap.L().Error("ConvertFactToSearchRequestV8 failed", zap.Error(err))
		return nil, err
	}
	searchRequest.TrackTotalHits = true

	indices := FindIndices(f, ti, update)
	zap.L().Debug("search", zap.Strings("indices", indices), zap.Any("request", searchRequest))

	// the request is interrupted if Elasticsearch becomes unavailable meanwhile
	ctx, cancel := esstatus.M().Context(context.Background())
	defer cancel()

	if canUseElasticsearchCountAPI(f) {
		response, err := elasticsearch.C().Count().
			Index(strings.Join(indices, ",")).
			Query(searchRequest.Query).
			Do(ctx)
		if err != nil {
			err = esstatus.Unavailable(ctx, err)
			zap.L().Error("ES Count failed", zap.Error(err))
			return nil, err
		}
		if response.Shards_.Failed > 0 {
			zap.L().Warn("count", zap.Any("failures", response.Shards_.Failures))
			return nil, errors.New("elasticsearch count failed with shard failures")
		}

		widgetData := buildWidgetDataFromCount(response.Count)
		return widgetData, nil
	}

	response, err := elasticsearch.C().Search().
		Index(strings.Join(indices, ",")).
		Request(searchRequest).
		From(offset).
		Size(nhit).
		Do(ctx)
	if err != nil {
		err = esstatus.Unavailable(ctx, err)
		zap.L().Error("ES Search failed", zap.Error(err))
		return nil, err
	}
	if response.Shards_.Failed > 0 {
		zap.L().Warn("search", zap.Any("failures", response.Shards_.Failures))
		return nil, errors.New("search failed")
	}

	widgetData, err := reader.Parse(response)
	if err != nil {
		return nil, err
	}

	return widgetData, nil
}

func canUseElasticsearchCountAPI(f engine.Fact) bool {
	return f.Intent != nil &&
		f.Intent.Operator == engine.Count &&
		f.Intent.Term == f.Model &&
		len(f.Dimensions) == 0
}

func buildWidgetDataFromCount(count int64) *reader.WidgetData {
	return &reader.WidgetData{
		Hits: []reader.Hit{},
		Aggregates: &reader.Item{
			Aggs: map[string]*reader.ItemAgg{
				"doc_count": {Value: count},
			},
		},
	}
}

// ExecuteFactDeleteQuery executes a delete by query on the fact
func ExecuteFactDeleteQuery(ti time.Time, f engine.Fact) (*deletebyquery.Response, error) {
	parameters := make(map[string]interface{})
	f.ContextualizeDimensions(ti)
	err := f.ContextualizeCondition(ti, parameters)
	if err := f.ContextualizeCondition(ti, parameters); err != nil {
		return nil, fmt.Errorf("failed to contextualize condition: %w", err)
	}

	searchRequest, err := elasticsearch.ConvertFactToSearchRequestV8(f, ti, parameters)
	if err != nil {
		zap.L().Error("ConvertFactToSearchRequestV8 failed", zap.Error(err))
		return nil, fmt.Errorf("failed to convert fact to search request: %w", err)
	}

	indices := FindIndices(f, ti, false)
	if len(indices) == 0 {
		return nil, errors.New("no indices found for the fact")
	}

	zap.L().Debug("Preparing to execute DeleteByQuery",
		zap.Strings("indices", indices),
		zap.Any("request", searchRequest))

	// the request is interrupted if Elasticsearch becomes unavailable meanwhile
	ctx, cancel := esstatus.M().Context(context.Background())
	defer cancel()

	response, err := elasticsearch.C().DeleteByQuery(strings.Join(indices, ",")).
		Query(searchRequest.Query).
		Conflicts(conflicts.Proceed). // Ignore les conflits (insertion/suppression)
		Do(ctx)

	if err != nil {
		err = esstatus.Unavailable(ctx, err)
		zap.L().Error("ES DeleteByQuery execution failed", zap.Error(err))
		return nil, fmt.Errorf("failed to execute DeleteByQuery: %w", err)
	}

	// Check for failures in the response
	if len(response.Failures) > 0 {
		zap.L().Warn("DeleteByQuery encountered shard failures", zap.Any("failures", response.Failures))
		return nil, errors.New("one or more shards failed during DeleteByQuery")
	}

	// Check if the request timed out
	if response.TimedOut != nil && *response.TimedOut {
		zap.L().Warn("DeleteByQuery timed out")
		return nil, errors.New("delete by query operation timed out")
	}

	zap.L().Info("DeleteByQuery completed successfully",
		zap.Int64p("deleted", response.Deleted),
		zap.Int64p("version_conflicts", response.VersionConflicts))

	return response, nil
}

// FindIndices returns the list of indices to search for a fact
// It will first try to find the indices for the fact
// If no indices are found, it will fallback to the search-all index
func FindIndices(f engine.Fact, ti time.Time, update bool) []string {
	var indices []string
	var err error

	logicalIndex := coordinator.GetInstance().LogicalIndex(f.Model)
	if logicalIndex == nil {
		zap.L().Warn("LogicalIndex is nil, fallback on search-all", zap.String("fact", f.Name),
			zap.String("model", f.Model), zap.Int64("depth", f.CalculationDepth))
		return []string{index.BuildAliasName(viper.GetString("INSTANCE_NAME"), f.Model, index.All)}
	}

	if update {
		indices, err = logicalIndex.FindIndices(time.Now(),
			f.CalculationDepth+int64(time.Now().Sub(ti).Hours()/24)+5)
	} else {
		indices, err = logicalIndex.FindIndices(ti, f.CalculationDepth)
	}
	if err != nil {
		zap.L().Warn("FindIndices", zap.Error(err))
	}

	if len(indices) == 0 {
		zap.L().Info("No indices found, fallback on search-all", zap.String("fact", f.Name),
			zap.String("model", f.Model), zap.Int64("depth", f.CalculationDepth))
		indices = []string{index.BuildAliasName(viper.GetString("INSTANCE_NAME"), f.Model, index.All)}
	}

	return indices
}
