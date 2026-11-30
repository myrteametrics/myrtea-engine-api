package history

import (
	"time"

	"github.com/myrteametrics/myrtea-sdk/v5/expression"
)

// KnowledgeBasePreview is the knowledge base the rule engine would see for a situation (instance),
// rebuilt from the last stored fact results, without querying Elasticsearch, running rules nor writing anything.
//
// It holds, in the order the fact calculation builds them: the facts (their result as rules read it, under
// the fact name), the evaluated situation then instance parameters, the date keywords at Ts and the expression
// facts evaluated in order. GlobalVariables are the global variables as expressions read them (global_<key>),
// nil when they are not included. KnowledgeBase merges everything with the precedence of the evaluation.
//
// Not included: the baseline plugin results (_baseline_mp), the rule default parameters and the values set
// by the "set" actions of the rules, which only exist while rules run.
type KnowledgeBasePreview struct {
	SituationID         int64                     `json:"situationId"`
	SituationInstanceID int64                     `json:"situationInstanceId"`
	Ts                  time.Time                 `json:"ts"`
	Facts               map[string]interface{}    `json:"facts"`
	FactSources         []KnowledgeBaseFactSource `json:"factSources"`
	Parameters          map[string]interface{}    `json:"parameters"`
	DateKeywords        map[string]interface{}    `json:"dateKeywords"`
	ExpressionFacts     map[string]interface{}    `json:"expressionFacts"`
	GlobalVariables     map[string]interface{}    `json:"globalVariables"`
	KnowledgeBase       map[string]interface{}    `json:"knowledgeBase"`
}

// KnowledgeBaseFactSource tells which stored result a fact of the situation comes from
type KnowledgeBaseFactSource struct {
	FactID   int64  `json:"factId"`
	FactName string `json:"factName,omitempty"`
	// Found is false when no result of the fact is stored for the situation instance:
	// the fact is then absent from the knowledge base
	Found bool       `json:"found"`
	Ts    *time.Time `json:"ts,omitempty"`
}

// LastFactResultReader reads the last stored result of a fact for a situation instance; found is false when there is none
type LastFactResultReader func(situationID int64, instanceID int64, factID int64) (result HistoryFactsV4, found bool, err error)

// GetHistoryFactLast returns the last stored result of a fact for a situation instance; found is false when there is none
func (service HistoryService) GetHistoryFactLast(situationID int64, instanceID int64, factID int64) (HistoryFactsV4, bool, error) {
	historyFact, err := service.HistoryFactsQuerier.QueryOne(
		service.HistoryFactsQuerier.Builder.GetHistoryFactLast(situationID, instanceID, factID),
	)
	if err != nil {
		return HistoryFactsV4{}, false, err
	}
	// QueryOne returns a zero value when no row matches
	return historyFact, historyFact.ID != 0, nil
}

// BuildKnowledgeBasePreview rebuilds the knowledge base of a situation instance (0 for a situation which is not a template)
// the way CalculateAndPersistSituations does, every fact coming from its last stored result.
// Unlike the calculation, a fact without stored result is reported in FactSources instead of failing the whole build.
// globals are the global variables keyed as expressions read them (global_<key>); nil leaves them out.
func BuildKnowledgeBasePreview(situationID int64, instanceID int64, ts time.Time, readLastFact LastFactResultReader, globals map[string]interface{}) (KnowledgeBasePreview, error) {
	// Situation parameters overridden by the instance parameters, evaluated, as the calculation reads them
	s, parameters, err := ExtractSituationData(situationID, instanceID)
	if err != nil {
		return KnowledgeBasePreview{}, err
	}

	knowledgeBase := make(map[string]interface{})
	facts := make(map[string]interface{})
	sources := make([]KnowledgeBaseFactSource, 0, len(s.Facts))
	for _, factID := range s.Facts {
		historyFact, found, err := readLastFact(situationID, instanceID, factID)
		if err != nil {
			return KnowledgeBasePreview{}, err
		}
		if !found {
			sources = append(sources, KnowledgeBaseFactSource{FactID: factID})
			continue
		}
		data, err := historyFact.Result.ToAbstractMap()
		if err != nil {
			return KnowledgeBasePreview{}, err
		}
		ts := historyFact.Ts
		sources = append(sources, KnowledgeBaseFactSource{FactID: factID, FactName: historyFact.FactName, Found: true, Ts: &ts})
		facts[historyFact.FactName] = data
		knowledgeBase[historyFact.FactName] = data
	}

	for key, value := range parameters {
		knowledgeBase[key] = value
	}
	dateKeywords := expression.GetDateKeywords(ts)
	for key, value := range dateKeywords {
		knowledgeBase[key] = value
	}

	// Each expression fact sees the previous ones, and is left out when it fails or is not a valid number
	expressionFacts := EvaluateExpressionFacts(s.ExpressionFacts, knowledgeBase)

	var globalVariables map[string]interface{}
	if globals != nil {
		globalVariables = make(map[string]interface{}, len(globals))
		for key, value := range globals {
			globalVariables[key] = value
		}
		// The evaluation merges the global variables under the knowledge base
		for key, value := range globalVariables {
			if _, found := knowledgeBase[key]; !found {
				knowledgeBase[key] = value
			}
		}
	}

	return KnowledgeBasePreview{
		SituationID:         situationID,
		SituationInstanceID: instanceID,
		Ts:                  ts,
		Facts:               facts,
		FactSources:         sources,
		Parameters:          parameters,
		DateKeywords:        dateKeywords,
		ExpressionFacts:     expressionFacts,
		GlobalVariables:     globalVariables,
		KnowledgeBase:       knowledgeBase,
	}, nil
}
