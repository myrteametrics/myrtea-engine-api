package history

// Flatten situation data (old and new facts + parameters).
func (service HistoryService) ExtractFactData(situationID int64, instanceID int64, historyFactsNew []HistoryFactsV4, existingFactIDs []int64) ([]HistoryFactsV4, map[string]interface{}, error) {
	return extractFactData(situationID, instanceID, historyFactsNew, existingFactIDs, service.GetHistoryFactLast)
}

// extractFactData flattens the new fact results and the last stored result of the other facts of a situation instance.
// A fact without stored result is absent from the flattened data (it used to be stored under the empty key "", which no
// expression can read); it is still returned in the fact list, with a zero value, as before.
func extractFactData(situationID int64, instanceID int64, historyFactsNew []HistoryFactsV4, existingFactIDs []int64, readLastFact LastFactResultReader) ([]HistoryFactsV4, map[string]interface{}, error) {
	historySituationFlattenData := make(map[string]interface{})
	historyFactsAll := make([]HistoryFactsV4, 0)

	for _, historyFactNew := range historyFactsNew {
		historyFactNewData, err := historyFactNew.Result.ToAbstractMap()
		if err != nil {
			return make([]HistoryFactsV4, 0), make(map[string]interface{}), err
		}

		historySituationFlattenData[historyFactNew.FactName] = historyFactNewData

		historyFactsAll = append(historyFactsAll, historyFactNew)
	}

	for _, factID := range existingFactIDs {
		exists := false

		for _, historyFactNew := range historyFactsNew {
			if factID == historyFactNew.FactID {
				exists = true
			}
		}

		if !exists {
			historyFactLast, found, err := readLastFact(situationID, instanceID, factID)
			if err != nil {
				return make([]HistoryFactsV4, 0), make(map[string]interface{}), err
			}

			if found {
				historyFactLastData, err := historyFactLast.Result.ToAbstractMap()
				if err != nil {
					return make([]HistoryFactsV4, 0), make(map[string]interface{}), err
				}

				historySituationFlattenData[historyFactLast.FactName] = historyFactLastData
			}

			historyFactsAll = append(historyFactsAll, historyFactLast)
		}
	}

	return historyFactsAll, historySituationFlattenData, nil
}
