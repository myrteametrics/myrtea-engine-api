package scheduler

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/calendar"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/fact"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/metadata"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/evaluator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/model"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/rule"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/tasker"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/history"
	"github.com/myrteametrics/myrtea-sdk/v5/engine"
	"github.com/myrteametrics/myrtea-sdk/v5/expression"
	"github.com/myrteametrics/myrtea-sdk/v5/ruleeng"
	"go.uber.org/zap"
)

const timeLayout = "2006-01-02T15:04:05.000Z07:00"

// FactCalculationJob represent a scheduler job instance which process a group of facts, and persist the result in postgresql
// It also generate situations, persists them and notify the rule engine to evaluate them
type FactCalculationJob struct {
	FactIds        []int64             `json:"factIds"`
	From           string              `json:"from,omitempty"`
	To             string              `json:"to,omitempty"`
	LastDailyValue bool                `json:"lastDailyValue,omitempty"`
	JobBoostInfo   *model.JobBoostInfo `json:"jobBoostInfo,omitempty"`
	Debug          bool                `json:"debug"`
	ScheduleID     int64               `json:"-"`
}

// ResolveFromAndTo resolves the expressions in parameters From and To
func (job *FactCalculationJob) ResolveFromAndTo(t time.Time) (time.Time, time.Time, error) {

	var from time.Time
	var to time.Time

	if job.From == "" && job.To == "" {
		return from, to, nil
	}
	if job.From == "" || job.To == "" {
		return from, to, errors.New("missing From or To Parameter")
	}

	variables := expression.GetDateKeywords(t)
	result, err := expression.Process(expression.LangEval, job.From, variables)
	if err != nil {
		zap.L().Error("Error processing From expression in fact calculation jon", zap.Error(err))
		return from, to, err
	}
	from, err = time.ParseInLocation(timeLayout, result.(string), time.UTC)
	if err != nil {
		zap.L().Error("Error parsing From expression result as datetime in fact calculation job", zap.Error(err))
		return from, to, err
	}

	result, err = expression.Process(expression.LangEval, job.To, variables)
	if err != nil {
		zap.L().Error("Error processing To expression in fact calculation job", zap.Error(err))
		return from, to, err
	}
	to, err = time.ParseInLocation(timeLayout, result.(string), time.UTC)
	if err != nil {
		zap.L().Error("Error parsing To expression result as datetime in fact calculation job", zap.Error(err))
		return from, to, err
	}

	if job.LastDailyValue {
		from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
		to = time.Date(to.Year(), to.Month(), to.Day(), 23, 59, 59, 0, to.Location())
	}

	return from, to, nil
}

// IsValid checks if an internal schedule job definition is valid and has no missing mandatory fields
func (job FactCalculationJob) IsValid() (bool, error) {
	if job.FactIds == nil {
		return false, apierrors.Missing("FactIds")
	}
	if len(job.FactIds) <= 0 {
		return false, apierrors.Missing("FactIds")
	}
	if boostConfigured(job.JobBoostInfo) {
		if job.JobBoostInfo.Quota <= 0 {
			return false, errors.New("invalid JobBoostInfo.Quota")
		}
		if job.JobBoostInfo.Frequency == "" {
			return false, apierrors.Missing("JobBoostInfo.Frequency")
		}
		if _, err := cronParser.Parse(job.JobBoostInfo.Frequency); err != nil {
			return false, fmt.Errorf("invalid JobBoostInfo.Frequency: %w", err)
		}
	}
	return true, nil
}

// Run contains all the business logic of the job
func (job FactCalculationJob) Run() {
	if job.From != "" {
		FactRecalculationJob{
			FactIds:        job.FactIds,
			From:           job.From,
			To:             job.To,
			LastDailyValue: job.LastDailyValue,
			Debug:          job.Debug,
			ScheduleID:     job.ScheduleID,
		}.Run()
		return
	}

	if S().ExistingRunningJob(job.ScheduleID) {
		zap.L().Info("Skipping FactScheduleJob because last execution is still running", zap.Int64s("ids", job.FactIds))
		return
	}
	S().AddRunningJob(job.ScheduleID)

	zap.L().Info("Fact calculation job started", zap.Int64s("ids", job.FactIds))

	t := time.Now().Truncate(1 * time.Second).UTC()

	calendar.CBase().Update()
	localRuleEngine, err := evaluator.BuildLocalRuleEngine("standart")
	if err != nil {
		zap.L().Error("BuildLocalRuleEngine", zap.Error(err))
		S().RemoveRunningJob(job.ScheduleID)
		return
	}

	if jbi := job.JobBoostInfo; jbi != nil {
		jbi.DirectSwitch = true
		if jbi.Active {
			jbi.Used++
		}
	}

	situationsToUpdate, err := CalculateAndPersistFacts(t, job)
	if err != nil {
		zap.L().Error("CalculateAndPersistFacts", zap.Error(err))
		S().RemoveRunningJob(job.ScheduleID)
		return
	}

	taskBatchs, err := CalculateAndPersistSituations(localRuleEngine, situationsToUpdate)
	if err != nil {
		zap.L().Error("CalculateAndPersistSituations", zap.Error(err))
		S().RemoveRunningJob(job.ScheduleID)
		return
	}

	tasker.T().BatchReceiver <- taskBatchs
	zap.L().Info("FactScheduleJob Ended", zap.Int64s("ids", job.FactIds))

	S().RemoveRunningJob(job.ScheduleID)
}

// ExternalAggregate contains all information to store a new aggregat in postgresql
type ExternalAggregate struct {
	FactID              int64               `json:"factId"`
	SituationID         int64               `json:"situationId"`
	SituationInstanceID int64               `json:"situationInstanceId"`
	Time                time.Time           `json:"time"`
	Value               reader.Item         `json:"value"`
	JobBoostInfo        *model.JobBoostInfo `json:"jobboostinfo,omitempty"`
}

// ReceiveAndPersistFacts process a slice of ExternalAggregates and trigger all standard fact-situation-rule process
func ReceiveAndPersistFacts(aggregates []ExternalAggregate) (map[string]history.HistoryRecordV4, error) {

	situationsToUpdate := make(map[string]history.HistoryRecordV4)
	for _, agg := range aggregates {
		t := agg.Time.UTC().Truncate(time.Second)

		f, found, err := fact.R().Get(agg.FactID)
		if err != nil {
			zap.L().Error("ReceiveAndPersistFacts fact get error, skipping aggregate", zap.Error(err), zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
			continue
		}
		if !found {
			zap.L().Error("ReceiveAndPersistFacts fact not found, skipping aggregate", zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
			continue
		}

		s, found, err := situation.R().Get(agg.SituationID)
		if err != nil {
			zap.L().Error("ReceiveAndPersistFacts situation get error, skipping aggregate", zap.Error(err), zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
			continue
		}
		if !found {
			zap.L().Error("ReceiveAndPersistFacts situation not found, skipping aggregate", zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
			continue
		}

		found = false
		for _, factID := range s.Facts {
			if f.ID == factID {
				found = true
			}
		}
		if !found {
			zap.L().Warn("Fact doesn't exist in situation", zap.Int64("factID", f.ID), zap.Int64("situationID", s.ID), zap.Int64s("factIDs", s.Facts))
			continue
		}

		// A situation instance only exists for template situations: a standard situation is identified by instance ID 0
		situationInstanceID := int64(0)
		if s.IsTemplate {
			si, found, err := situation.R().GetTemplateInstance(agg.SituationInstanceID)
			if err != nil {
				zap.L().Error("ReceiveAndPersistFacts situationInstance get error, skipping aggregate", zap.Error(err), zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
				continue
			}
			if !found {
				zap.L().Error("ReceiveAndPersistFacts situationInstance not found, skipping aggregate", zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
				continue
			}

			if s.ID != si.SituationID {
				zap.L().Warn("invalid s.ID != si.SituationID")
				continue
			}
			situationInstanceID = si.ID
		} else if agg.SituationInstanceID != 0 {
			zap.L().Warn("ReceiveAndPersistFacts situationInstanceId ignored, the situation is not a template", zap.Int64("situationId", agg.SituationID), zap.Int64("situationInstanceId", agg.SituationInstanceID), zap.Int64("factId", agg.FactID))
		}

		factSituationsHistory, err := GetEnabledSituations(f, t)
		if err != nil {
			zap.L().Warn("getFactSituations", zap.Int64("factID", f.ID), zap.Error(err))
			continue
		}
		if len(factSituationsHistory) == 0 {
			zap.L().Debug("Fact has no enabled situations", zap.Int64("factID", f.ID))
			continue
		}

		// zap.L().Sugar().Info("factSituationsHistory", factSituationsHistory)

		if !f.IsTemplate {
			// zap.L().Sugar().Info("fact is not a template")
			// calculate
			// already done !

			widgetData := &reader.WidgetData{
				Aggregates: &agg.Value,
			}

			historyFactNew := history.HistoryFactsV4{
				// ID:                  -1,
				FactID:              f.ID,
				FactName:            f.Name,
				SituationID:         0,
				SituationInstanceID: 0,
				Ts:                  t,
				Result:              *widgetData.Aggregates,
			}
			historyFactNew.ID, err = history.S().HistoryFactsQuerier.Insert(historyFactNew)
			if err != nil {
				zap.L().Error("Failed to insert fact history", zap.Error(err))
			}

			for _, sh := range factSituationsHistory {
				if sh.SituationID != s.ID || sh.SituationInstanceID != situationInstanceID {
					continue
				}
				key := fmt.Sprintf("%d-%d", sh.SituationID, sh.SituationInstanceID)
				if _, ok := situationsToUpdate[key]; !ok {
					situationsToUpdate[key] = history.HistoryRecordV4{
						SituationID:         sh.SituationID,
						SituationInstanceID: sh.SituationInstanceID,
						Ts:                  t,
						Parameters:          sh.Parameters,
						HistoryFacts:        []history.HistoryFactsV4{historyFactNew},
						EnableDependsOn:     sh.EnableDependsOn,
						DependsOnParameters: sh.DependsOnParameters,
						JobBoostInfo:        agg.JobBoostInfo,
					}
				} else {
					situation := situationsToUpdate[key]
					situation.HistoryFacts = append(situation.HistoryFacts, historyFactNew)
					situationsToUpdate[key] = situation
				}
			}
		} else {
			// zap.L().Sugar().Info("fact IS a template")
			for _, sh := range factSituationsHistory {
				if sh.SituationID != s.ID || sh.SituationInstanceID != situationInstanceID {
					// zap.L().Sugar().Info(sh.SituationID, s.ID, sh.SituationInstanceID, si.ID)
					continue
				}

				// calculate
				// already done !

				widgetData := &reader.WidgetData{
					Aggregates: &agg.Value,
				}

				historyFactNew := history.HistoryFactsV4{
					// ID:                  -1,
					FactID:              f.ID,
					FactName:            f.Name,
					SituationID:         sh.SituationID,
					SituationInstanceID: sh.SituationInstanceID,
					Ts:                  t,
					Result:              *widgetData.Aggregates,
				}
				historyFactNew.ID, err = history.S().HistoryFactsQuerier.Insert(historyFactNew)
				if err != nil {
					zap.L().Error("", zap.Error(err))
				}
				// zap.L().Sugar().Info("insert fact", historyFactNew)

				key := fmt.Sprintf("%d-%d", sh.SituationID, sh.SituationInstanceID)
				if _, ok := situationsToUpdate[key]; !ok {
					situationsToUpdate[key] = history.HistoryRecordV4{
						SituationID:         sh.SituationID,
						SituationInstanceID: sh.SituationInstanceID,
						Ts:                  t,
						Parameters:          sh.Parameters,
						HistoryFacts:        []history.HistoryFactsV4{historyFactNew},
						EnableDependsOn:     sh.EnableDependsOn,
						DependsOnParameters: sh.DependsOnParameters,
						JobBoostInfo:        agg.JobBoostInfo,
					}
				} else {
					situation := situationsToUpdate[key]
					situation.HistoryFacts = append(situation.HistoryFacts, historyFactNew)
					situationsToUpdate[key] = situation
				}
			}

		}
	}

	return situationsToUpdate, nil
}

func CalculateAndPersistFacts(t time.Time, job FactCalculationJob) (map[string]history.HistoryRecordV4, error) {
	situationsToUpdate := make(map[string]history.HistoryRecordV4)

	for _, factID := range job.FactIds {
		f, found, err := fact.R().Get(factID)
		if err != nil {
			zap.L().Error("Error Getting the Fact, skipping fact calculation...", zap.Int64("factID", factID))
			continue
		}
		if !found {
			zap.L().Warn("Fact does not exists, skipping fact calculation...", zap.Int64("factID", factID))
			continue
		}

		// get all enabled situations linked to this fact
		factSituationsHistory, err := GetEnabledSituations(f, t)
		if err != nil {
			zap.L().Debug("Fact has no enabled situations", zap.Int64("factID", f.ID))
			continue
		}
		if len(factSituationsHistory) == 0 {
			continue
		}

		if !f.IsTemplate {
			// execute fact, to get results
			widgetData, err := fact.ExecuteFact(t, f, 0, 0, make(map[string]interface{}), 0, 0, false)
			if err != nil {
				zap.L().Error("Fact calculation Error, skipping fact calculation...", zap.Int64("id", f.ID), zap.Any("fact", f), zap.Error(err))
				continue
			}

			historyFactNew := history.HistoryFactsV4{
				// ID:                  -1,
				FactID:              f.ID,
				FactName:            f.Name,
				SituationID:         0,
				SituationInstanceID: 0,
				Ts:                  t,
				Result:              *widgetData.Aggregates,
			}
			historyFactNew.ID, err = history.S().HistoryFactsQuerier.Insert(historyFactNew)
			if err != nil {
				zap.L().Error("", zap.Error(err))
			}

			for _, sh := range factSituationsHistory {
				key := fmt.Sprintf("%d-%d", sh.SituationID, sh.SituationInstanceID)
				if _, ok := situationsToUpdate[key]; !ok {
					situationsToUpdate[key] = history.HistoryRecordV4{
						SituationID:         sh.SituationID,
						SituationInstanceID: sh.SituationInstanceID,
						Ts:                  t,
						Parameters:          sh.Parameters,
						HistoryFacts:        []history.HistoryFactsV4{historyFactNew},
						EnableDependsOn:     sh.EnableDependsOn,
						DependsOnParameters: sh.DependsOnParameters,
						JobBoostInfo:        job.JobBoostInfo,
					}
				} else {
					situation := situationsToUpdate[key]
					situation.HistoryFacts = append(situation.HistoryFacts, historyFactNew)
					situationsToUpdate[key] = situation
				}
			}
		} else {
			for _, sh := range factSituationsHistory {

				var fCopy engine.Fact
				fData, _ := json.Marshal(f)
				err := json.Unmarshal(fData, &fCopy)
				if err != nil {
					zap.L().Error("Fact calculation Error (json.Unmarshal), skipping fact calculation...", zap.Int64("id", f.ID), zap.Any("fact", f), zap.Error(err))
					continue
				}

				widgetData, err := fact.ExecuteFact(t, fCopy, sh.SituationID, sh.SituationInstanceID, sh.Parameters, 0, 0, false)
				if err != nil {
					zap.L().Error("Fact calculation Error, skipping fact calculation...", zap.Int64("id", f.ID), zap.Any("fact", f), zap.Error(err))
					continue
				}

				historyFactNew := history.HistoryFactsV4{
					// ID:                  -1,
					FactID:              f.ID,
					FactName:            f.Name,
					SituationID:         sh.SituationID,
					SituationInstanceID: sh.SituationInstanceID,
					Ts:                  t,
					Result:              *widgetData.Aggregates,
				}
				historyFactNew.ID, err = history.S().HistoryFactsQuerier.Insert(historyFactNew)
				if err != nil {
					zap.L().Error("", zap.Error(err))
				}

				key := fmt.Sprintf("%d-%d", sh.SituationID, sh.SituationInstanceID)
				if _, ok := situationsToUpdate[key]; !ok {
					situationsToUpdate[key] = history.HistoryRecordV4{
						SituationID:         sh.SituationID,
						SituationInstanceID: sh.SituationInstanceID,
						Ts:                  t,
						Parameters:          sh.Parameters,
						HistoryFacts:        []history.HistoryFactsV4{historyFactNew},
						EnableDependsOn:     sh.EnableDependsOn,
						DependsOnParameters: sh.DependsOnParameters,
						JobBoostInfo:        job.JobBoostInfo,
					}
				} else {
					situation := situationsToUpdate[key]
					situation.HistoryFacts = append(situation.HistoryFacts, historyFactNew)
					situationsToUpdate[key] = situation
				}
			}
		}
	}

	return situationsToUpdate, nil
}

func CalculateAndPersistSituations(localRuleEngine *ruleeng.RuleEngine, situationsToUpdate map[string]history.HistoryRecordV4) ([]tasker.TaskBatch, error) {
	taskBatchs := make([]tasker.TaskBatch, 0)
	taskBatchsMap := make(map[string]tasker.TaskBatch)
	situationHistoryMetadata := make(map[model.Key]map[string]interface{})
	allMetadatas := make([]metadata.MetaData, 0)
	var aggregatedBoostInfo *model.JobBoostInfo
	for _, situationToUpdate := range situationsToUpdate {

		// zap.L().Sugar().Info(situationToUpdate)

		// Flatten parameters from situation definition + situation instance definition
		s, parameters, err := history.ExtractSituationData(situationToUpdate.SituationID, situationToUpdate.SituationInstanceID)
		if err != nil {
			zap.L().Error("", zap.Error(err))
			continue
		}

		// zap.L().Sugar().Info(s, parameters)

		historyFactsAll, historySituationFlattenData, err := history.S().ExtractFactData(situationToUpdate.SituationID, situationToUpdate.SituationInstanceID, situationToUpdate.HistoryFacts, s.Facts)
		if err != nil {
			zap.L().Error("", zap.Error(err))
			continue
		}
		for key, value := range parameters {
			historySituationFlattenData[key] = value
		}
		for key, value := range expression.GetDateKeywords(situationToUpdate.Ts) {
			historySituationFlattenData[key] = value
		}

		// zap.L().Sugar().Info("historyFactsAll", historyFactsAll)
		// zap.L().Sugar().Info("historySituationFlattenData", historySituationFlattenData)

		// Evaluate expression facts
		expressionFacts := history.EvaluateExpressionFacts(s.ExpressionFacts, historySituationFlattenData)
		for key, value := range expressionFacts {
			historySituationFlattenData[key] = value
		}

		// Expose the matrix profile results to the rules, so a condition can combine a
		// threshold on the value with how much the current pattern resembles the history. The
		// current tick's expression facts are passed directly rather than read back from
		// situation_history_v5, since that row is only inserted below, once the metadata
		// produced by the rules is known.
		if matrixProfiles := fact.GetMatrixProfileResults(situationToUpdate.SituationID, situationToUpdate.SituationInstanceID, situationToUpdate.Ts, expressionFacts); matrixProfiles != nil {
			historySituationFlattenData[fact.MatrixProfileKnowledgeKey] = matrixProfiles
		}

		// Evaluate rules
		enabledRuleIDs, err := rule.R().GetEnabledRuleIDs(situationToUpdate.SituationID, situationToUpdate.Ts)
		if err != nil {
			zap.L().Error("", zap.Error(err))
		}

		metadatas := make([]metadata.MetaData, 0)
		agenda := evaluator.EvaluateRules(localRuleEngine, historySituationFlattenData, enabledRuleIDs)
		var filteredAgenda []ruleeng.Action

		// Index the "set" actions resolved for the current tick (T) by their action set id,
		// so dependent actions can check whether the action set they depend on fired.
		currentActionSets := make(map[string]ruleeng.Action)
		for _, agen := range agenda {
			if agen.GetName() == tasker.ActionSet {
				currentActionSets[agen.GetID()] = agen
			}
		}

		// Lazily fetched and cached (one query, sized on the deepest offset used by the agenda):
		// the situation's previous history rows, used to verify "t-k" action dependency conditions.
		historyWindow := newActionHistoryWindow(situationToUpdate.SituationID, situationToUpdate.SituationInstanceID, maxActionConditionDepth(agenda))

		for _, agen := range agenda {
			if agen.GetName() == tasker.ActionSet {
				context := tasker.BuildContextData(agen.GetMetaData())
				for key, value := range agen.GetParameters() {
					metadatas = append(metadatas, metadata.MetaData{
						Key:         key,
						Value:       value,
						RuleID:      context.RuleID,
						RuleVersion: context.RuleVersion,
						CaseName:    context.CaseName,
						ActionID:    agen.GetID(),
					})
				}
				continue
			}

			if isActionConditionVerified(agen, currentActionSets, historyWindow) {
				filteredAgenda = append(filteredAgenda, agen)
			}
		}

		// Insert the situation history once the metadata produced by the rules is known, so no
		// row is ever persisted without its metadata.
		historySituationNew := history.HistorySituationsV4{
			SituationID:         situationToUpdate.SituationID,
			SituationInstanceID: situationToUpdate.SituationInstanceID,
			Ts:                  situationToUpdate.Ts,
			Parameters:          parameters,
			ExpressionFacts:     expressionFacts,
			Metadatas:           metadatas,
		}
		historySituationNew.ID, err = history.S().HistorySituationsQuerier.Insert(historySituationNew)
		if err != nil {
			zap.L().Error("", zap.Error(err))
		}
		allMetadatas = append(allMetadatas, metadatas...)
		if aggregatedBoostInfo == nil && situationToUpdate.JobBoostInfo != nil {
			boostCopy := *situationToUpdate.JobBoostInfo
			aggregatedBoostInfo = &boostCopy
		}
		// zap.L().Sugar().Info("insert new situation", historySituationNew)

		situationHistoryMetadata[model.Key{SituationID: situationToUpdate.SituationID, SituationInstanceID: situationToUpdate.SituationInstanceID}] = map[string]interface{}{
			"HistorySituation": historySituationNew,
		}
		// Build and insert HistorySituationFactsV4
		historySituationFactNew := make([]history.HistorySituationFactsV4, 0)
		for _, historyFactNew := range historyFactsAll {
			historySituationFactNew = append(historySituationFactNew, history.HistorySituationFactsV4{ // Replace entry for existing factID with new HistorySituationFactsV4{}
				HistorySituationID: historySituationNew.ID,
				HistoryFactID:      historyFactNew.ID,
				FactID:             historyFactNew.FactID,
			})
		}

		err = history.S().HistorySituationFactsQuerier.Execute(history.S().HistorySituationFactsQuerier.Builder.InsertBulk(historySituationFactNew))
		if err != nil {
			zap.L().Error(fmt.Sprintf("error inserting historySituationFact: make sure you added all facts of situation (%d) to a scheduler", situationToUpdate.SituationID), zap.Error(err))
		}

		if filteredAgenda != nil {
			newTaskBatch := tasker.TaskBatch{
				Context: map[string]interface{}{
					"situationID":                 situationToUpdate.SituationID,
					"templateInstanceID":          situationToUpdate.SituationInstanceID,
					"ts":                          situationToUpdate.Ts,
					"historySituationFlattenData": historySituationFlattenData,
					"situationHistoryID":          historySituationNew.ID,
				},
				Agenda:       filteredAgenda,
				JobBoostInfo: situationToUpdate.JobBoostInfo,
			}
			taskBatchs = append(taskBatchs, newTaskBatch)
			key := fmt.Sprintf("%v-%v", situationToUpdate.SituationID, situationToUpdate.SituationInstanceID)
			taskBatchsMap[key] = newTaskBatch
		}
	}

	// Evaluate once per scheduler run with aggregated metadata from all updated instance situation.
	// Attention: if a job updates multiple situation instances in one run, a single "critical"
	// metadata is enough to trigger boost mode for the whole job.
	if aggregatedBoostInfo != nil {
		JBM().Evaluate(allMetadatas, *aggregatedBoostInfo)
	}

	filteredTaskBatch := filterTask(situationsToUpdate, situationHistoryMetadata, taskBatchsMap)

	return filteredTaskBatch, nil
}

// isActionConditionVerified checks whether an action's action-set dependency
// conditions (actionCondition.slots, one per offset) allow it to be executed.
//
//   - If the action does not have action-set conditions enabled, or has none configured,
//     it is always verified.
//   - The slot at offset 0 ("T") is verified if the action set it depends on fired during
//     the current tick (present in currentActionSets).
//   - The slot at offset k >= 1 ("T-k") is verified if the action set it depends on fired
//     k ticks ago (present in the metadata of the k-th previous history row of the situation).
//   - Only enabled slots are checked, and all enabled slots must be verified (AND).
//     If no slot is enabled, the action is verified by default.
func isActionConditionVerified(agen ruleeng.Action, currentActionSets map[string]ruleeng.Action, window *actionHistoryWindow) bool {
	if !agen.GetEnableActionCondition() {
		return true
	}

	condition := agen.GetActionCondition()
	if condition == nil {
		return true
	}

	for _, slot := range condition.Slots {
		if !slot.Enabled {
			continue
		}
		if slot.Offset == 0 {
			if _, fired := currentActionSets[slot.ActionSetID]; !fired {
				return false
			}
			continue
		}
		if !window.actionSetFiredAt(slot.Offset, slot.ActionSetID) {
			return false
		}
	}
	return true
}

// clampActionConditionDepth bounds the history window to T-10 (ruleeng.MaxActionConditionOffset),
// whatever the stored configuration asks for.
func clampActionConditionDepth(depth int) int {
	if depth > ruleeng.MaxActionConditionOffset {
		return ruleeng.MaxActionConditionOffset
	}
	return depth
}

// maxActionConditionDepth returns the deepest history offset needed by the actions of an agenda.
func maxActionConditionDepth(agenda []ruleeng.Action) int {
	depth := 0
	for _, agen := range agenda {
		if !agen.GetEnableActionCondition() {
			continue
		}
		if d := agen.GetActionCondition().MaxEnabledOffset(); d > depth {
			depth = d
		}
	}
	return clampActionConditionDepth(depth)
}

// actionHistoryWindow lazily loads, once, the previous history rows of a situation instance
// (most recent first: rows[0] is T-1, rows[1] is T-2, ...) so that every action of the
// situation can check its "T-k" dependencies without querying again.
type actionHistoryWindow struct {
	situationID         int64
	situationInstanceID int64
	depth               int
	loaded              bool
	rows                []history.HistorySituationsV4
}

func newActionHistoryWindow(situationID, situationInstanceID int64, depth int) *actionHistoryWindow {
	return &actionHistoryWindow{situationID: situationID, situationInstanceID: situationInstanceID, depth: depth}
}

// actionSetFiredAt checks whether a "set" action with the given action set id produced metadata
// k ticks ago. It returns false if the situation has less than k previous rows, or if the
// history cannot be read.
func (w *actionHistoryWindow) actionSetFiredAt(offset int, actionSetID string) bool {
	if offset < 1 || offset > ruleeng.MaxActionConditionOffset {
		return false
	}
	if !w.loaded {
		// Fetch at least the requested offset, even if the window was sized smaller.
		depth := w.depth
		if offset > depth {
			depth = offset
		}
		rows, err := history.S().HistorySituationsQuerier.GetLatestHistories(w.situationID, w.situationInstanceID, depth)
		if err != nil {
			zap.L().Warn("Unable to read the situation history for an action condition",
				zap.Int64("situationID", w.situationID), zap.Int64("situationInstanceID", w.situationInstanceID), zap.Error(err))
			return false
		}
		w.rows = rows
		w.loaded = true
	}
	if offset > len(w.rows) {
		return false
	}
	for _, md := range w.rows[offset-1].Metadatas {
		if md.ActionID == actionSetID {
			return true
		}
	}
	return false
}

// filtration
func filterTask(situationsToUpdate map[string]history.HistoryRecordV4, situationHistoryMetadata map[model.Key]map[string]interface{}, taskBatchsMap map[string]tasker.TaskBatch) []tasker.TaskBatch {
	filteredTaskBatch := make(map[string]tasker.TaskBatch, len(taskBatchsMap))
	for key, taskBatch := range taskBatchsMap {
		info := taskBatch.JobBoostInfo

		if info != nil && info.Active && info.Used < info.Quota {
			ignoredActions := extractIgnoredActionNames(taskBatch)
			zap.L().Info(
				"Task batch ignored: boost quota not yet exhausted",
				zap.String("taskBatchKey", key),
				zap.Int("quota", info.Quota),
				zap.Int("used", info.Used),
				zap.Strings("ignoredActions", ignoredActions),
			)
			continue
		}
		filteredTaskBatch[key] = taskBatch
	}

	for _, situation := range situationsToUpdate {
		if situation.EnableDependsOn {

			DependsOnMetadata := situation.DependsOnParameters[KeyMetadataDependsOn]
			DependsOnMetadataValue := situation.DependsOnParameters[ValueMetadataDependsOn]
			keychild := fmt.Sprintf("%v-%v", situation.SituationID, situation.SituationInstanceID)

			keyParent, idSituationDependsOn, idInstanceDependsOn, err := generateKeyAndValues(situation.DependsOnParameters)
			if err != nil {
				zap.L().Error("Error to generating key", zap.Error(err))
				continue
			}

			IsChildCritical := false

			// check if an child is critical
			if childFilterdTaskBatch, exists := filteredTaskBatch[keychild]; exists {
				for _, agenda := range childFilterdTaskBatch.Agenda {
					if agenda.GetName() == ActionSetValue &&
						agenda.GetEnableDependsForAllAction() &&
						agenda.GetEnabledDependsAction() {
						metadataInterface, err := agenda.GetParameters()[DependsOnMetadata]
						if err {
							metadata, err := metadataInterface.(string)
							if err && metadata == DependsOnMetadataValue {
								IsChildCritical = true
								break
							}
						}
					}
				}
			}
			// check if there an parent who is critical
			if IsChildCritical {
				if ParentFilterdTaskBatch, exists := taskBatchsMap[keyParent]; exists {
					for _, agenda := range ParentFilterdTaskBatch.Agenda {
						if agenda.GetName() == ActionSetValue {
							metadataInterface, err := agenda.GetParameters()[DependsOnMetadata]
							if err {
								metadata, err := metadataInterface.(string)
								if err && metadata == DependsOnMetadataValue {
									// Filter the actions to execute, retaining only those actions that do not adhere to the dependency management.
									// Also, set the situation's action to pending.
									err := filterAgendaAndUpdateHistory(keychild, DependsOnMetadata, filteredTaskBatch, situationHistoryMetadata, situation)
									if err != nil {
										zap.L().Error("Failed to filter agenda and update history", zap.Error(err))
									}

									break
								}

							}
						}
					}
				} else {
					// search for the parent in the database
					Parent, err := history.S().HistorySituationsQuerier.GetLatestHistory(int64(idSituationDependsOn), int64(idInstanceDependsOn))
					if err != nil {
						logDataRetrieval(false, idSituationDependsOn, idInstanceDependsOn, situation.SituationID, situation.SituationInstanceID, err, "")
					} else {
						for _, metadata := range Parent.Metadatas {
							if metadata.Key == DependsOnMetadata && metadata.Value == DependsOnMetadataValue {
								logDataRetrieval(true, idSituationDependsOn, idInstanceDependsOn, situation.SituationID, situation.SituationInstanceID, err, Parent.Ts.String())
								err := filterAgendaAndUpdateHistory(keychild, DependsOnMetadata, filteredTaskBatch, situationHistoryMetadata, situation)
								if err != nil {
									zap.L().Error("Failed to filter agenda and update history", zap.Error(err))
								}
							}
						}
					}

				}
			}

		}
	}

	taskBatchSlice := make([]tasker.TaskBatch, 0, len(filteredTaskBatch))
	for _, taskBatch := range filteredTaskBatch {
		taskBatchSlice = append(taskBatchSlice, taskBatch)
	}

	return taskBatchSlice
}

func extractIgnoredActionNames(taskBatch tasker.TaskBatch) []string {
	ignored := make([]string, 0, len(taskBatch.Agenda))
	for _, action := range taskBatch.Agenda {
		actionName := action.GetName()
		// "set" actions are metadata-only and intentionally excluded from ignored action logs.
		if actionName == ActionSetValue || actionName == tasker.ActionSet {
			continue
		}
		ignored = append(ignored, actionName)
	}
	return ignored
}

func filterAgendaAndUpdateHistory(keychild string, DependsOnMetadata string, filteredTaskBatch map[string]tasker.TaskBatch, situationHistoryMetadata map[model.Key]map[string]interface{}, situation history.HistoryRecordV4) error {
	// Filter agenda...
	filteredAgenda := make([]ruleeng.Action, 0)
	for _, action := range filteredTaskBatch[keychild].Agenda {
		if (action.GetEnableDependsForAllAction() == false) || (action.GetEnableDependsForAllAction() == true && action.GetEnabledDependsAction() == false) {
			filteredAgenda = append(filteredAgenda, action)
		}
	}
	taskBatch := filteredTaskBatch[keychild]
	taskBatch.Agenda = filteredAgenda
	filteredTaskBatch[keychild] = taskBatch

	// Update history situation...
	valuesituationHistoryMetadata := situationHistoryMetadata[model.Key{SituationID: situation.SituationID, SituationInstanceID: situation.SituationInstanceID}]
	historySituation := valuesituationHistoryMetadata["HistorySituation"].(history.HistorySituationsV4)
	for i, metadata := range historySituation.Metadatas {
		if metadata.Key == DependsOnMetadata {
			historySituation.Metadatas[i].Value = ActionPendingValue
			break
		}
	}

	return history.S().HistorySituationsQuerier.Update(historySituation)
}

// GetEnabledSituations returns all situation linked to a fact
func GetEnabledSituations(fact engine.Fact, t time.Time) ([]history.HistoryRecordV4, error) {
	factSituationsHistory := make([]history.HistoryRecordV4, 0)
	factSituations, err := situation.R().GetSituationsByFactID(fact.ID, true, t)
	if err != nil {
		zap.L().Error("Cannot get the situations to update for fact", zap.Int64("id", fact.ID), zap.Any("fact", fact), zap.Error(err))
		return nil, err
	}

	// zap.L().Sugar().Info("factID ", fact.ID)
	// zap.L().Sugar().Info("situations ", factSituations)

	for _, s := range factSituations {
		if !s.IsTemplate {
			//We consider that if the calendar is not found then is in valid period
			found, valid, _ := calendar.CBase().InPeriodFromCalendarID(s.CalendarID, t)
			if !found || valid {
				factSituationsHistory = append(factSituationsHistory, history.HistoryRecordV4{
					SituationID:         s.ID,
					SituationInstanceID: 0,
					Parameters:          s.Parameters,
				})
			} else {
				zap.L().Debug("Situation not within a valid calendar period, situation id: ", zap.Int64("id", s.ID))
			}

		} else {
			templateInstances, err := situation.R().GetAllTemplateInstances(s.ID)
			if err != nil {
				zap.L().Error("Cannot get the situations template instances for situation", zap.Int64("id", s.ID), zap.Any("fact", fact), zap.Error(err))
				return nil, err
			}

			// zap.L().Sugar().Info("instances", templateInstances)
			for _, ti := range templateInstances {
				calendarID := ti.CalendarID
				if calendarID == 0 {
					calendarID = s.CalendarID
					zap.L().Debug("Situation template withour calendar id, taking the one from the situation with id: ", zap.Int64("id", s.ID))
				}

				//We consider that if the calendar is not found then is in valid period
				found, valid, _ := calendar.CBase().InPeriodFromCalendarID(calendarID, t)
				if !found || valid {
					sh := history.HistoryRecordV4{
						SituationID:         s.ID,
						SituationInstanceID: ti.ID,
						Parameters:          map[string]interface{}{},
						EnableDependsOn:     ti.EnableDependsOn,
						DependsOnParameters: ti.DependsOnParameters,
					}
					sh.OverrideParameters(s.Parameters)
					sh.OverrideParameters(ti.Parameters)
					factSituationsHistory = append(factSituationsHistory, sh)
				} else {
					zap.L().Debug("Situation template not within a valid calendar period, situation id: ", zap.Int64("id", s.ID))
				}
			}
		}
	}
	return factSituationsHistory, nil
}

// UnmarshalJSON unmarshals a quoted json string to a valid FactCalculationJob struct
func (job *FactCalculationJob) UnmarshalJSON(data []byte) error {
	type Alias FactCalculationJob
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(job),
	}
	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}
	if _, _, err := job.ResolveFromAndTo(time.Now()); err != nil {
		return err
	}
	return nil
}

// boostConfigured returns true only if the job is explicitly configured to allow boost.
//
// Note: "Configured" does NOT mean boost is active at runtime.
// It only indicates that boost is allowed for this job.
// A value of false (or missing, e.g., legacy configs) means boost is ignored by default.
//
// Runtime activation still depends on boost logic (quota, conditions, etc.).
func boostConfigured(info *model.JobBoostInfo) bool {
	if info == nil {
		return false
	}
	return info.Configured
}

func asFactCalculationJob(job InternalJob) (FactCalculationJob, bool) {
	switch typedJob := job.(type) {
	case FactCalculationJob:
		return typedJob, true
	case *FactCalculationJob:
		if typedJob == nil {
			return FactCalculationJob{}, false
		}
		return *typedJob, true
	default:
		return FactCalculationJob{}, false
	}
}

func extractFactCalculationJob(schedule InternalSchedule) (FactCalculationJob, bool) {
	switch typedJob := schedule.Job.(type) {
	case FactCalculationJob:
		return typedJob, true
	case *FactCalculationJob:
		if typedJob == nil {
			return FactCalculationJob{}, false
		}
		return *typedJob, true
	default:
		return FactCalculationJob{}, false
	}
}

func isFactBoostManagedSchedule(schedule InternalSchedule) bool {
	if schedule.JobType != "fact" {
		return false
	}
	factJob, ok := extractFactCalculationJob(schedule)
	return ok && boostConfigured(factJob.JobBoostInfo)
}
