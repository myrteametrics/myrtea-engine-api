package coordinator

import (
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/myrteametrics/myrtea-sdk/v5/modeler"
	"go.uber.org/zap"
)

// Instance represents a functional Myrtea instance
type Instance struct {
	Initialized    bool
	Name           string
	Urls           []string
	LogicalIndices map[string]LogicalIndex

	// pending holds the models whose logical index is not initialised yet (Elasticsearch was not reachable)
	pending map[string]modeler.Model
	mu      sync.RWMutex
	initMu  sync.Mutex
}

var (
	_instance *Instance
)

func GetInstance() *Instance {
	return _instance
}

// LogicalIndex returns the logical index of a model, or nil when it is unknown or not initialised yet.
// It is safe to call on a nil instance.
func (i *Instance) LogicalIndex(modelName string) LogicalIndex {
	if i == nil {
		return nil
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.LogicalIndices[modelName]
}

// GetLogicalIndices returns a copy of the initialised logical indices, by model name.
func (i *Instance) GetLogicalIndices() map[string]LogicalIndex {
	logicalIndices := make(map[string]LogicalIndex)
	if i == nil {
		return logicalIndices
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	for name, logicalIndex := range i.LogicalIndices {
		logicalIndices[name] = logicalIndex
	}
	return logicalIndices
}

// PendingModels returns the sorted names of the models whose logical index is not initialised yet.
// It is safe to call on a nil instance.
func (i *Instance) PendingModels() []string {
	names := make([]string, 0)
	if i == nil {
		return names
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	for name := range i.pending {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// NewInstance creates the global instance with the logical index of every model left to initialise
// (see InitPendingLogicalIndices). It does not contact Elasticsearch.
func NewInstance(instanceName string, models map[int64]modeler.Model) *Instance {
	instance := &Instance{
		Initialized:    len(models) == 0,
		Name:           instanceName,
		LogicalIndices: make(map[string]LogicalIndex),
		pending:        make(map[string]modeler.Model),
	}
	for _, model := range models {
		instance.pending[model.Name] = model
	}
	_instance = instance
	return instance
}

// InitInstance creates the global instance and initialises the logical index of every model.
// The instance is created even when some logical indices cannot be initialised: their models stay pending and an
// error is returned.
func InitInstance(instanceName string, models map[int64]modeler.Model) error {
	zap.L().Info("Initialize coordinator instance", zap.String("instanceName", instanceName))
	instance := NewInstance(instanceName, models)
	_, err := instance.InitPendingLogicalIndices()
	return err
}

// InitPendingLogicalIndices tries to initialise the logical index of every pending model and returns the logical
// indices newly initialised (their crons are not started). The models which fail stay pending and an error
// describing them is returned.
func (i *Instance) InitPendingLogicalIndices() ([]LogicalIndex, error) {
	i.initMu.Lock()
	defer i.initMu.Unlock()

	i.mu.RLock()
	models := make([]modeler.Model, 0, len(i.pending))
	for _, model := range i.pending {
		models = append(models, model)
	}
	i.mu.RUnlock()
	sort.Slice(models, func(a, b int) bool { return models[a].Name < models[b].Name })

	initialized := make([]LogicalIndex, 0)
	var errs []error
	for _, model := range models {
		logicalIndex, err := newLogicalIndex(i.Name, model)
		if err != nil {
			errs = append(errs, fmt.Errorf("model %s: %w", model.Name, err))
			continue
		}

		i.mu.Lock()
		delete(i.pending, model.Name)
		if logicalIndex != nil {
			i.LogicalIndices[model.Name] = logicalIndex
		}
		i.mu.Unlock()

		if logicalIndex == nil {
			zap.L().Warn("Unknown rollmode, no logical index for this model", zap.String("model", model.Name),
				zap.String("rollmode", string(model.ElasticsearchOptions.Rollmode.Type)))
			continue
		}
		initialized = append(initialized, logicalIndex)
	}

	i.mu.Lock()
	i.Initialized = len(i.pending) == 0
	i.mu.Unlock()

	return initialized, errors.Join(errs...)
}

// newLogicalIndex returns a nil logical index (and no error) for an unknown rollmode
func newLogicalIndex(instanceName string, model modeler.Model) (LogicalIndex, error) {
	switch model.ElasticsearchOptions.Rollmode.Type {
	case modeler.RollmodeCron:
		logicalIndex, err := NewLogicalIndexCron(instanceName, model, false)
		if err != nil {
			return nil, err
		}
		return logicalIndex, nil
	case modeler.RollmodeTimeBased:
		logicalIndex, err := NewLogicalIndexTimeBased(instanceName, model, false)
		if err != nil {
			return nil, err
		}
		return logicalIndex, nil
	}
	return nil, nil
}
