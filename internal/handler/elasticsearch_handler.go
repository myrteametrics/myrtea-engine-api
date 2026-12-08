package handler

import (
	"errors"
	"net"
	"net/http"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/coordinator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esclient"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"
	"go.uber.org/zap"
)

// EngineStatus is the status of the components the engine depends on
type EngineStatus struct {
	Elasticsearch ElasticsearchStatus `json:"elasticsearch"`
}

// ElasticsearchStatus is the availability of Elasticsearch.
// While it is not available, the features depending on it answer 503 with the error code 4001.
type ElasticsearchStatus struct {
	// Available is true when Elasticsearch is reachable
	Available bool `json:"available" example:"false"`
	// Since is the time of the last change of availability
	Since string `json:"since" example:"2026-11-29T10:15:00Z"`
	// LastCheck is the time of the last availability check
	LastCheck string `json:"lastCheck,omitempty" example:"2026-11-29T10:20:15Z"`
	// LastError is the error of the last failed check, while unavailable
	LastError string `json:"lastError,omitempty" example:"dial tcp 127.0.0.1:9200: connect: connection refused"`
	// PendingModels are the models whose logical index is not initialised yet (it is initialised when Elasticsearch is reachable)
	PendingModels []string `json:"pendingModels"`
}

const statusTimeFormat = "2006-01-02T15:04:05.000Z07:00"

// GetEngineStatus godoc
//
//	@Id				GetEngineStatus
//
//	@Summary		Get the status of the engine dependencies
//	@Description	Returns the availability of Elasticsearch. While it is unavailable, the features depending on it (fact execution, exports, model template update, fact calculation) are disabled and answer 503 with the error code 4001.
//	@Tags			System
//	@Produce		json
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	EngineStatus	"Status OK"
//	@Router			/engine/status [get]
func GetEngineStatus(w http.ResponseWriter, r *http.Request) {
	status := esstatus.M().Status()
	esStatus := ElasticsearchStatus{
		Available:     status.Available,
		Since:         status.Since.UTC().Format(statusTimeFormat),
		LastError:     status.LastError,
		PendingModels: coordinator.GetInstance().PendingModels(),
	}
	if !status.LastCheck.IsZero() {
		esStatus.LastCheck = status.LastCheck.UTC().Format(statusTimeFormat)
	}
	httputil.JSON(w, r, EngineStatus{Elasticsearch: esStatus})
}

// RequireElasticsearch is a middleware answering 503 (error code 4001) while Elasticsearch is unavailable,
// for the routes which cannot work without it.
func RequireElasticsearch(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if elasticsearchUnavailable(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// elasticsearchUnavailable answers 503 (error code 4001) and returns true when Elasticsearch is unavailable
func elasticsearchUnavailable(w http.ResponseWriter, r *http.Request) bool {
	status := esstatus.M().Status()
	if status.Available {
		return false
	}
	httputil.Error(w, r, httputil.ErrAPIElasticUnavailable, errors.New(status.LastError))
	return true
}

// elasticsearchError answers the error of a failed Elasticsearch request: 503 (error code 4001) when it failed
// because Elasticsearch is unavailable, the fallback error otherwise.
// A request which could not reach Elasticsearch triggers a check, so that a cluster which has just dropped is
// detected at once instead of at the next periodic check. The request error counts as a failure only when the
// check fails too (see esstatus.Monitor.ConfirmFailure).
func elasticsearchError(w http.ResponseWriter, r *http.Request, fallback httputil.APIError, err error) {
	if !errors.Is(err, esstatus.ErrUnavailable) && isConnectionError(err) {
		esstatus.M().ConfirmFailure(err)
	}
	if errors.Is(err, esstatus.ErrUnavailable) || !esstatus.M().Available() {
		httputil.Error(w, r, httputil.ErrAPIElasticUnavailable, err)
		return
	}
	httputil.Error(w, r, fallback, err)
}

func isConnectionError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr)
}

// reconnectElasticsearch applies a change of the Elasticsearch configuration while Elasticsearch is unavailable:
// the client is rebuilt from the default configuration and the availability is checked again, in the background.
// While Elasticsearch is available, nothing is done (as before, a configuration change is applied at the next
// start), so that a working engine is not switched to another cluster by surprise.
func reconnectElasticsearch() {
	if esstatus.M().Available() {
		return
	}
	go func() {
		zap.L().Info("Elasticsearch configuration changed while Elasticsearch is unavailable, reconnecting")
		esclient.Reconnect()
		esstatus.M().Check()
	}()
}
