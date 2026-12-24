package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/tests"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/fact"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/users"
	"github.com/myrteametrics/myrtea-sdk/v5/engine"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func initGlobalRepository() {
	fm := fact.NewNativeMapRepository()
	fact.ReplaceGlobals(fm)
	_, err := fact.R().Create(engine.Fact{Name: "test1", Model: "model1"})
	if err != nil {
		return
	}
	_, err = fact.R().Create(engine.Fact{Name: "test2", Model: "model2"})
	if err != nil {
		return
	}
}

func initGlobalEmptyRepository() {
	fm := fact.NewNativeMapRepository()
	fact.ReplaceGlobals(fm)
}

func TestGetFacts(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionList), permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}
	rr := tests.BuildTestHandler(t, "GET", "/facts", ``, "/facts", GetFacts, user)
	tests.CheckTestHandler(t, rr,
		http.StatusOK,
		`[{"id":1,"name":"test1","isObject":false,"model":"model1","comment":"","isTemplate":false},{"id":2,"name":"test2","isObject":false,"model":"model2","comment":"","isTemplate":false}]`+"\n",
	)
}

func TestGetFactsEmpty(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalEmptyRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionList), permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}
	rr := tests.BuildTestHandler(t, "GET", "/facts", ``, "/facts", GetFacts, user)
	tests.CheckTestHandler(t, rr, http.StatusOK, `[]`+"\n")
}

func TestGetFact(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionGet)}}
	rr := tests.BuildTestHandler(t, "GET", "/facts/1", ``, "/facts/{id}", GetFact, user)
	tests.CheckTestHandler(t, rr, http.StatusOK, `{"id":1,"name":"test1","isObject":false,"model":"model1","comment":"","isTemplate":false}`+"\n")
}

// func TestGetFactByName(t *testing.T) {
// 	initGlobalRepository()
// 	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionGet)}}
// 	rr := tests.BuildTestHandler(t, "GET", "/fact/test1?byName=true", ``, "/fact/{id}", GetFact, user)
// 	tests.CheckTestHandler(t, rr, http.StatusOK, `{"id":1,"name":"test1","isObject":false,"model":"model1","comment":"","isTemplate":false}`+"\n")
// }

func TestGetFactInvalidID(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}
	rr := tests.BuildTestHandler(t, "GET", "/fact/not_an_id", ``, "/fact/{id}", GetFact, user)
	tests.CheckTestHandler(t, rr, http.StatusBadRequest, `{"requestID":"","status":400,"type":"ParsingError","code":1002,"message":"Failed to parse a query param of type 'integer'"}`+"\n")
}

func TestGetFactNotExistingID(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}
	rr := tests.BuildTestHandler(t, "GET", "/fact/999", ``, "/fact/{id}", GetFact, user)
	tests.CheckTestHandler(t, rr, http.StatusNotFound, `{"requestID":"","status":404,"type":"RessourceError","code":3000,"message":"Ressource not found"}`+"\n")
}

// func TestGetFactNotExistingName(t *testing.T) {
// 	initGlobalRepository()
// 	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionGet)}}
// 	rr := tests.BuildTestHandler(t, "GET", "/fact/not_an_id?byName=true", ``, "/fact/{id}", GetFact, user)
// 	tests.CheckTestHandler(t, rr, http.StatusNotFound, `{"requestID":"","status":404,"type":"RessourceError","code":3000,"message":"Ressource not found"}`+"\n")
// }

func TestPostFact(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionCreate)}}
	rr := tests.BuildTestHandler(t, "POST", "/fact", `{"name":"test3","model":"newmodel","intent":{"operator":"count","term":"myterm"}}`, "/fact", PostFact, user)
	tests.CheckTestHandler(t, rr, http.StatusOK, `{"id":3,"name":"test3","isObject":false,"model":"newmodel","intent":{"operator":"count","term":"myterm"},"comment":"","isTemplate":false}`+"\n")

	facts, err := fact.R().GetAll()
	if err != nil {
		t.Error(err)
		t.FailNow()
	}
	if _, exists := facts[3]; !exists {
		t.Error("Fact test3 should exists")
	}
}

func TestPutFact(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionUpdate)}}
	rr := tests.BuildTestHandler(t, "PUT", "/fact/1", `{"name":"test1","model":"newmodel","intent":{"operator":"count","term":"myterm"}}`, "/fact/{id}", PutFact, user)
	tests.CheckTestHandler(t, rr, http.StatusOK, `{"id":1,"name":"test1","isObject":false,"model":"newmodel","intent":{"operator":"count","term":"myterm"},"comment":"","isTemplate":false}`+"\n")

	facts, err := fact.R().GetAll()
	if err != nil {
		t.Error(err)
		t.FailNow()
	}
	if _, exists := facts[1]; !exists {
		t.Error("Fact test1 should exists")
	}
	f := facts[1]
	if f.Model != "newmodel" {
		t.Error("Fact test1 has not been updated")
	}
}

func TestPutFactInvalidBody(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionUpdate)}}
	rr := tests.BuildTestHandler(t, "PUT", "/fact/1", `Not a json string`, "/fact/{id}", PutFact, user)
	tests.CheckTestHandler(t, rr, http.StatusBadRequest, `{"requestID":"","status":400,"type":"ParsingError","code":1000,"message":"Failed to parse the JSON body provided in the request","key":"request.invalid_json"}`+"\n")

	facts, err := fact.R().GetAll()
	if err != nil {
		t.Error(err)
		t.FailNow()
	}
	if _, exists := facts[1]; !exists {
		t.Error("Fact test1 should exists")
		t.FailNow()
	}
	f := facts[1]
	if f.Model != "model1" {
		t.Error("Fact test1 should not have been updated")
	}
}

func TestDeleteFact(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionDelete)}}
	rr := tests.BuildTestHandler(t, "DELETE", "/fact/1", ``, "/fact/{id}", DeleteFact, user)
	tests.CheckTestHandler(t, rr, http.StatusOK, ``)

	facts, err := fact.R().GetAll()
	if err != nil {
		t.Error(err)
		t.FailNow()
	}
	if _, exists := facts[1]; exists {
		t.Error("Fact test1 should have been deleted")
	}
	if _, exists := facts[2]; !exists {
		t.Error("Fact test2 should not have been deleted")
	}
}

func TestDeleteFactInvalidID(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping DB test in short mode")
	}
	initGlobalRepository()
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "1", permissions.ActionDelete)}}
	rr := tests.BuildTestHandler(t, "DELETE", "/fact/not_an_id", ``, "/fact/{id}", DeleteFact, user)
	tests.CheckTestHandler(t, rr, http.StatusBadRequest, `{"requestID":"","status":400,"type":"ParsingError","code":1002,"message":"Failed to parse a query param of type 'integer'"}`+"\n")

	facts, err := fact.R().GetAll()
	if err != nil {
		t.Error(err)
		t.FailNow()
	}
	if _, exists := facts[1]; !exists {
		t.Error("Fact test1 should not have been deleted")
	}
	if _, exists := facts[2]; !exists {
		t.Error("Fact test2 should not have been deleted")
	}
}

func TestBuildFactESQuery(t *testing.T) {
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}
	body := `{
		"fact": {"name": "missing_objects", "model": "record", "intent": {"name": "count", "operator": "count", "term": "id"},
			"condition": {"operator": "for", "term": "supervision", "value": "supervision"}},
		"time": "2026-10-20T12:00:00Z",
		"factParameters": {"supervision": "\"distri_eai_elit\""}
	}`
	rr := tests.BuildTestHandler(t, "POST", "/facts/es", body, "/facts/es", BuildFactESQuery, user)
	if rr.Code != http.StatusOK {
		t.Fatalf("handler returned wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), `"distri_eai_elit"`) {
		t.Errorf("query does not contain the fact parameter value: %s", rr.Body.String())
	}
}

func TestBuildFactESQueryMissingVariable(t *testing.T) {
	user := users.UserWithPermissions{Permissions: []permissions.Permission{permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}
	body := `{
		"fact": {"name": "missing_objects", "model": "record", "intent": {"name": "count", "operator": "count", "term": "id"},
			"condition": {"operator": "for", "term": "supervision", "value": "supervision"}}
	}`
	rr := tests.BuildTestHandler(t, "POST", "/facts/es", body, "/facts/es", BuildFactESQuery, user)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code: got %v want %v (%s)", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
}

func TestBuildFactESQueryNoPermission(t *testing.T) {
	user := users.UserWithPermissions{}
	rr := tests.BuildTestHandler(t, "POST", "/facts/es", `{}`, "/facts/es", BuildFactESQuery, user)
	if rr.Code != http.StatusForbidden {
		t.Errorf("handler returned wrong status code: got %v want %v", rr.Code, http.StatusForbidden)
	}
}

const (
	testCacheMaxHits  = 2
	testCacheMaxBytes = 1000
)

// A fixed execution time, so that the requests of a test are in the same time bucket of the cache keys
var testExecutionTime = time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

func newTestFactExecuteHandler(ttl time.Duration, calls *atomic.Int32, result func() (*reader.WidgetData, error)) *FactExecuteHandler {
	h := NewFactExecuteHandler(ttl, testCacheMaxHits, testCacheMaxBytes, 10, 0)
	h.execute = func(time.Time, engine.Fact, int64, int64, map[string]interface{}, int, int, bool) (*reader.WidgetData, error) {
		calls.Add(1)
		return result()
	}
	return h
}

func emptyResult() (*reader.WidgetData, error) {
	return &reader.WidgetData{Hits: []reader.Hit{}}, nil
}

func executeTwice(t *testing.T, h *FactExecuteHandler) {
	t.Helper()
	for i := 0; i < 2; i++ {
		_, _ = h.executeCached(testExecutionTime, engine.Fact{ID: 1}, map[string]interface{}{"site": "a"}, 10, 0, true)
	}
}

func TestFactExecuteCacheCalls(t *testing.T) {
	tooLarge := func() (*reader.WidgetData, error) {
		return &reader.WidgetData{Hits: make([]reader.Hit, testCacheMaxHits+1)}, nil
	}
	failure := func() (*reader.WidgetData, error) { return nil, errors.New("elasticsearch down") }
	// No hit, but many aggregation buckets
	largeAggregates := func() (*reader.WidgetData, error) {
		buckets := make([]*reader.Item, 100)
		for i := range buckets {
			buckets[i] = &reader.Item{Key: strconv.Itoa(i)}
		}
		return &reader.WidgetData{Hits: []reader.Hit{}, Aggregates: &reader.Item{Buckets: map[string][]*reader.Item{"by": buckets}}}, nil
	}

	cases := map[string]struct {
		ttl    time.Duration
		result func() (*reader.WidgetData, error)
		calls  int32
	}{
		"identical requests are executed once": {time.Minute, emptyResult, 1},
		"disabled cache":                       {0, emptyResult, 2},
		"errors are not cached":                {time.Minute, failure, 2},
		"large results are not cached":         {time.Minute, tooLarge, 2},
		"large aggregations are not cached":    {time.Minute, largeAggregates, 2},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			executeTwice(t, newTestFactExecuteHandler(c.ttl, &calls, c.result))
			if got := calls.Load(); got != c.calls {
				t.Errorf("expected %d executions, got %d", c.calls, got)
			}
		})
	}
}

func TestFactExecuteCacheKey(t *testing.T) {
	f := engine.Fact{ID: 1, Name: "fact"}
	params := map[string]interface{}{"site": "a"}
	bucket := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	keyAt := func(bucket time.Time, f engine.Fact, p map[string]interface{}, nhit, offset int, debug bool) string {
		k, err := factExecuteCacheKey(bucket, f, p, nhit, offset, debug)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	key := func(f engine.Fact, p map[string]interface{}, nhit, offset int, debug bool) string {
		return keyAt(bucket, f, p, nhit, offset, debug)
	}
	reference := key(f, params, 10, 0, true)

	if key(f, map[string]interface{}{"site": "a"}, 10, 0, true) != reference {
		t.Error("identical inputs must have the same key")
	}
	if keyAt(bucket.In(time.FixedZone("CET", 3600)), f, params, 10, 0, true) != reference {
		t.Error("the same bucket in another time zone must have the same key")
	}
	for name, other := range map[string]string{
		"time bucket":     keyAt(bucket.Add(time.Minute), f, params, 10, 0, true),
		"fact definition": key(engine.Fact{ID: 1, Name: "updated"}, params, 10, 0, true),
		"parameters":      key(f, map[string]interface{}{"site": "b"}, 10, 0, true),
		"nhit":            key(f, params, 11, 0, true),
		"offset":          key(f, params, 10, 1, true),
		"debug":           key(f, params, 10, 0, false),
	} {
		if other == reference {
			t.Errorf("a different %s must change the key", name)
		}
	}
}

func TestFactExecuteCacheMaxEntries(t *testing.T) {
	var calls atomic.Int32
	h := newTestFactExecuteHandler(time.Minute, &calls, emptyResult)
	h.maxEntries = 1

	for _, id := range []int64{1, 2, 1, 2} {
		_, _ = h.executeCached(testExecutionTime, engine.Fact{ID: id}, nil, 10, 0, true)
	}

	// Only the first result fits in the cache: fact 2 is executed twice
	if got := calls.Load(); got != 3 {
		t.Errorf("expected 3 executions, got %d", got)
	}
}

func TestFactExecuteCacheStats(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	t.Cleanup(zap.ReplaceGlobals(zap.New(core)))

	var calls atomic.Int32
	h := newTestFactExecuteHandler(time.Minute, &calls, emptyResult)
	h.maxEntries = 1

	// miss, hit, hit, then a miss which does not fit in the cache
	for _, id := range []int64{1, 1, 1, 2} {
		_, _ = h.executeCached(testExecutionTime, engine.Fact{ID: id}, nil, 10, 0, true)
	}
	h.logCacheStats()
	h.logCacheStats() // the counters are reset: nothing more to log

	entries := logs.FilterMessage("Fact execute cache stats").All()
	if len(entries) != 1 {
		t.Fatalf("expected 1 stats log, got %d", len(entries))
	}
	fields := entries[0].ContextMap()
	for name, expected := range map[string]int64{
		"requests": 4, "hits": 2, "shared": 0, "misses": 2, "savedPercent": 50,
		"notStoredCacheFull": 1, "notStoredTooManyHits": 0, "notStoredTooBig": 0, "entries": 1, "maxEntries": 1,
	} {
		if fields[name] != expected {
			t.Errorf("%s: expected %d, got %v", name, expected, fields[name])
		}
	}
}

func TestFactExecuteMaxConcurrent(t *testing.T) {
	for name, ttl := range map[string]time.Duration{"with cache": time.Minute, "without cache": 0} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			started, release := make(chan struct{}, 10), make(chan struct{})
			h := newTestFactExecuteHandler(ttl, &calls, func() (*reader.WidgetData, error) {
				started <- struct{}{}
				<-release
				return emptyResult()
			})
			h.maxConcurrent = 1
			execute := func(id int64) error {
				_, err := h.executeCached(testExecutionTime, engine.Fact{ID: id}, nil, 10, 0, true)
				return err
			}

			first := make(chan error, 1)
			go func() { first <- execute(1) }()
			<-started

			if err := execute(2); !errors.Is(err, errTooManyExecutions) {
				t.Errorf("expected a rejection, got %v", err)
			}
			close(release)
			if err := <-first; err != nil {
				t.Errorf("unexpected error %v", err)
			}
			// The slot is released, and the rejection has not been cached
			if err := execute(2); err != nil {
				t.Errorf("unexpected error %v", err)
			}
			if calls.Load() != 2 || h.running.Load() != 0 || h.stats.rejected.Load() != 1 || h.stats.misses.Load() != 2 {
				t.Errorf("calls %d, running %d, rejected %d, misses %d",
					calls.Load(), h.running.Load(), h.stats.rejected.Load(), h.stats.misses.Load())
			}
		})
	}
}

// A result requested continuously must still expire
func TestFactExecuteCacheExpiresDespiteReads(t *testing.T) {
	var calls atomic.Int32
	h := newTestFactExecuteHandler(300*time.Millisecond, &calls, emptyResult)

	executeTwice(t, h)
	time.Sleep(200 * time.Millisecond)
	executeTwice(t, h)
	time.Sleep(200 * time.Millisecond)
	executeTwice(t, h)

	if got := calls.Load(); got != 2 {
		t.Errorf("expected 2 executions, got %d", got)
	}
}

func TestFactExecuteCacheConcurrentCalls(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	h := newTestFactExecuteHandler(time.Minute, &calls, func() (*reader.WidgetData, error) {
		<-release
		return emptyResult()
	})

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := h.executeCached(testExecutionTime, engine.Fact{ID: 1}, nil, 10, 0, true)
			if err != nil || data == nil {
				t.Errorf("unexpected result %v, %v", data, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Errorf("expected 1 execution, got %d", got)
	}
	if misses, saved := h.stats.misses.Load(), h.stats.hits.Load()+h.stats.shared.Load(); misses != 1 || saved != 19 {
		t.Errorf("expected 1 miss and 19 saved executions, got %d and %d", misses, saved)
	}
}

// A cached result must never be served to a user without the permission on the fact
func TestExecuteFactOrGetHitsCachePermission(t *testing.T) {
	t.Cleanup(fact.ReplaceGlobals(fact.NewNativeMapRepository()))
	id, err := fact.R().Create(engine.Fact{Name: "cached", Model: "model", Intent: &engine.IntentFragment{Operator: engine.Count}})
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	// The handler executes at the current time: a long ttl keeps both requests in the same time bucket
	h := newTestFactExecuteHandler(24*time.Hour, &calls, emptyResult)
	body := `{"factId":` + strconv.FormatInt(id, 10) + `}`
	allowed := users.UserWithPermissions{Permissions: []permissions.Permission{
		permissions.New(permissions.TypeFact, "*", permissions.ActionGet)}}

	call := func(user users.UserWithPermissions, status int) {
		t.Helper()
		rr := tests.BuildTestHandler(t, "POST", "/facts/execute", body, "/facts/execute", h.ExecuteFactOrGetHits, user)
		if rr.Code != status {
			t.Errorf("expected status %d, got %d: %s", status, rr.Code, rr.Body.String())
		}
	}
	call(allowed, http.StatusOK)
	call(allowed, http.StatusOK)
	call(users.UserWithPermissions{}, http.StatusForbidden)

	if got := calls.Load(); got != 1 {
		t.Errorf("expected 1 execution, got %d", got)
	}
}

// A rejected request must not occupy a slot, even transiently
func TestFactExecuteMaxConcurrentRejectedDoNotOccupySlots(t *testing.T) {
	h := NewFactExecuteHandler(0, testCacheMaxHits, testCacheMaxBytes, 10, 2)
	for i := 0; i < 2; i++ {
		if _, ok := h.acquire(); !ok {
			t.Fatalf("slot %d must be available", i)
		}
	}
	if _, ok := h.acquire(); ok {
		t.Error("expected a rejection")
	}
	if got := h.running.Load(); got != 2 {
		t.Errorf("expected 2 running executions, got %d", got)
	}

	// Under contention, executions never see more running executions than the limit
	h = NewFactExecuteHandler(0, testCacheMaxHits, testCacheMaxBytes, 10, 2)
	var observed atomic.Int64
	h.execute = func(time.Time, engine.Fact, int64, int64, map[string]interface{}, int, int, bool) (*reader.WidgetData, error) {
		if running := h.running.Load(); running > observed.Load() {
			observed.Store(running)
		}
		time.Sleep(time.Millisecond)
		return emptyResult()
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = h.executeCached(testExecutionTime, engine.Fact{ID: 1}, nil, 10, 0, true)
			}
		}()
	}
	wg.Wait()
	if got := observed.Load(); got > 2 {
		t.Errorf("observed %d running executions, limit is 2", got)
	}
	if got := h.running.Load(); got != 0 {
		t.Errorf("expected no running execution, got %d", got)
	}
}

// The rejection of a shared execution must not reject the identical requests waiting for it
func TestFactExecuteSharedRejectionRetried(t *testing.T) {
	var calls atomic.Int32
	h := newTestFactExecuteHandler(time.Minute, &calls, emptyResult)
	h.maxConcurrent = 1
	ti := testExecutionTime
	key, err := factExecuteCacheKey(ti.Truncate(h.ttl), engine.Fact{ID: 1}, nil, 10, 0, true)
	if err != nil {
		t.Fatal(err)
	}

	// A shared execution, rejected once identical requests are waiting for it
	started, release := make(chan struct{}), make(chan struct{})
	leader := make(chan error, 1)
	go func() {
		_, err, _ := h.group.Do(key, func() (interface{}, error) {
			close(started)
			<-release
			return nil, errTooManyExecutions
		})
		leader <- err
	}()
	<-started

	follower := make(chan error, 1)
	go func() {
		_, err := h.executeCached(ti, engine.Fact{ID: 1}, nil, 10, 0, true)
		follower <- err
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)

	if err := <-leader; !errors.Is(err, errTooManyExecutions) {
		t.Errorf("expected a rejection of the leader, got %v", err)
	}
	if err := <-follower; err != nil {
		t.Errorf("unexpected error %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("expected 1 execution, got %d", got)
	}
}

// A cached result is only served to requests of the same time bucket
func TestFactExecuteCacheTimeBucket(t *testing.T) {
	var calls atomic.Int32
	h := newTestFactExecuteHandler(10*time.Minute, &calls, emptyResult)
	execute := func(ti time.Time) {
		_, _ = h.executeCached(ti, engine.Fact{ID: 1}, nil, 10, 0, true)
	}

	start := time.Date(2026, 1, 1, 23, 50, 0, 0, time.UTC)
	execute(start)
	execute(start.Add(9 * time.Minute)) // same bucket
	if got := calls.Load(); got != 1 {
		t.Errorf("expected 1 execution in the same bucket, got %d", got)
	}
	execute(start.Add(10 * time.Minute)) // next bucket, on the next day
	if got := calls.Load(); got != 2 {
		t.Errorf("expected 2 executions across buckets, got %d", got)
	}
}
