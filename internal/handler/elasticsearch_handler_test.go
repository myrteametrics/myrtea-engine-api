package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/coordinator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"
	"github.com/myrteametrics/myrtea-sdk/v5/modeler"
)

func unavailableMonitor(t *testing.T) *esstatus.Monitor {
	monitor := esstatus.NewMonitor(nil, 0, 1)
	monitor.Record(errors.New("connection refused"))
	t.Cleanup(esstatus.ReplaceGlobals(monitor))
	return monitor
}

func decodeAPIError(t *testing.T, rr *httptest.ResponseRecorder) httputil.APIError {
	var apiError httputil.APIError
	if err := json.Unmarshal(rr.Body.Bytes(), &apiError); err != nil {
		t.Fatalf("invalid error body %q: %v", rr.Body.String(), err)
	}
	return apiError
}

func TestRequireElasticsearch(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	// available: the request goes through
	rr := httptest.NewRecorder()
	RequireElasticsearch(next).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if !called || rr.Code != http.StatusOK {
		t.Fatalf("the request must go through while Elasticsearch is available (status %d)", rr.Code)
	}

	// unavailable: 503 with the dedicated code, the handler is not called
	unavailableMonitor(t)
	called = false
	rr = httptest.NewRecorder()
	RequireElasticsearch(next).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if called {
		t.Error("the handler must not be called while Elasticsearch is unavailable")
	}
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("unexpected status %d", rr.Code)
	}
	if apiError := decodeAPIError(t, rr); apiError.Code != httputil.ErrAPIElasticUnavailable.Code {
		t.Errorf("unexpected error code %d", apiError.Code)
	}
}

func TestElasticsearchError(t *testing.T) {
	// a query error while Elasticsearch is available keeps the fallback error
	rr := httptest.NewRecorder()
	elasticsearchError(rr, httptest.NewRequest(http.MethodGet, "/", nil), httputil.ErrAPIElasticSelectFailed, errors.New("parsing_exception"))
	if rr.Code != http.StatusInternalServerError || decodeAPIError(t, rr).Code != httputil.ErrAPIElasticSelectFailed.Code {
		t.Errorf("unexpected answer %d %s", rr.Code, rr.Body.String())
	}

	// a request interrupted because Elasticsearch became unavailable answers 503
	rr = httptest.NewRecorder()
	elasticsearchError(rr, httptest.NewRequest(http.MethodGet, "/", nil), httputil.ErrAPIElasticSelectFailed, esstatus.ErrUnavailable)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("unexpected status %d", rr.Code)
	}
}

func TestElasticsearchErrorOnConnectionError(t *testing.T) {
	connErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	req := httptest.NewRequest(http.MethodGet, "/", nil)

	// the cluster still answers the check: a single connection error keeps it available
	up := esstatus.NewMonitor(func(context.Context) error { return nil }, 0, 2)
	up.Record(nil)
	restore := esstatus.ReplaceGlobals(up)
	rr := httptest.NewRecorder()
	elasticsearchError(rr, req, httputil.ErrAPIElasticSelectFailed, connErr)
	restore()
	if rr.Code != http.StatusInternalServerError || !up.Available() {
		t.Errorf("unexpected answer %d (available %v)", rr.Code, up.Available())
	}

	// the cluster does not answer the check either: it is detected unavailable at once and the answer is 503
	down := esstatus.NewMonitor(func(context.Context) error { return errors.New("connection refused") }, 0, 2)
	down.Record(nil)
	t.Cleanup(esstatus.ReplaceGlobals(down))
	rr = httptest.NewRecorder()
	elasticsearchError(rr, req, httputil.ErrAPIElasticSelectFailed, connErr)
	if rr.Code != http.StatusServiceUnavailable || down.Available() {
		t.Errorf("unexpected answer %d (available %v)", rr.Code, down.Available())
	}
}

func TestElasticsearchErrorConcurrentConnectionErrors(t *testing.T) {
	connErr := &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}

	// the cluster answers the check (slowly, so that the failing requests overlap)
	up := esstatus.NewMonitor(func(context.Context) error {
		time.Sleep(5 * time.Millisecond)
		return nil
	}, 0, 2)
	up.Record(nil)
	t.Cleanup(esstatus.ReplaceGlobals(up))

	// an unrelated request running meanwhile
	running, cancel := up.Context(context.Background())
	defer cancel()

	const requests = 10
	codes := make([]int, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rr := httptest.NewRecorder()
			elasticsearchError(rr, httptest.NewRequest(http.MethodGet, "/", nil), httputil.ErrAPIElasticSelectFailed, connErr)
			codes[i] = rr.Code
		}()
	}
	wg.Wait()

	if !up.Available() {
		t.Fatal("concurrent request errors must not make a cluster answering the checks unavailable")
	}
	if running.Err() != nil {
		t.Errorf("the running request must not be cancelled: %v", context.Cause(running))
	}
	for i, code := range codes {
		if code != http.StatusInternalServerError {
			t.Errorf("request %d: unexpected status %d", i, code)
		}
	}
}

func TestGetEngineStatus(t *testing.T) {
	coordinator.NewInstance("myrtea", map[int64]modeler.Model{1: {ID: 1, Name: "model"}})
	unavailableMonitor(t)

	rr := httptest.NewRecorder()
	GetEngineStatus(rr, httptest.NewRequest(http.MethodGet, "/engine/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", rr.Code)
	}
	var status EngineStatus
	if err := json.Unmarshal(rr.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	es := status.Elasticsearch
	if es.Available || es.LastError != "connection refused" || es.Since == "" || es.LastCheck == "" {
		t.Errorf("unexpected status %+v", es)
	}
	if len(es.PendingModels) != 1 || es.PendingModels[0] != "model" {
		t.Errorf("unexpected pending models %v", es.PendingModels)
	}
}
