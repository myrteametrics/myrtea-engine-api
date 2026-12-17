// Package esclient builds the global Elasticsearch client from the default Elasticsearch configuration.
//
// Building the client never fails the engine: when the configuration is invalid, a client which cannot reach any
// cluster is installed instead (so that the code using the global client never gets a nil client), and the error is
// reported by Ping, which makes Elasticsearch unavailable (see the esstatus package).
package esclient

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/config/esconfig"
	elasticsearchsdk "github.com/myrteametrics/myrtea-sdk/v5/elasticsearch"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// placeholderURL is used when the configured client cannot be built. The ".invalid" top level domain never resolves.
const placeholderURL = "http://elasticsearch.invalid:9200"

var (
	connectMu sync.Mutex

	configErrMu sync.RWMutex
	configErr   error
)

// Init builds the global client from the default Elasticsearch configuration stored in PostgreSQL. When there is no
// default configuration, one is created from the ELASTICSEARCH_* settings. It is called once at start-up.
func Init() {
	connect(true)
}

// Reconnect rebuilds the global client from the current default Elasticsearch configuration (or from the
// ELASTICSEARCH_* settings when there is none, without creating it). It is used to apply a configuration change.
func Reconnect() {
	connect(false)
}

func connect(createIfMissing bool) {
	connectMu.Lock()
	defer connectMu.Unlock()

	config := defaultConfig(createIfMissing)
	esClientConfig := clientConfig(config)

	zap.L().Info("Initializing ElasticSearch client", zap.Strings("urls", config.URLs),
		zap.Bool("auth", config.Auth), zap.Bool("insecure", config.Insecure))
	err := elasticsearchsdk.ReplaceGlobals(esClientConfig)
	if err != nil {
		zap.L().Error("Could not init the elasticsearch client, the features depending on Elasticsearch are disabled until the configuration is fixed",
			zap.Error(err), zap.Strings("urls", config.URLs))
		setConfigError(fmt.Errorf("invalid elasticsearch configuration: %w", err))
		if placeholderErr := elasticsearchsdk.ReplaceGlobals(elasticsearch.Config{Addresses: []string{placeholderURL}}); placeholderErr != nil {
			zap.L().Error("Could not init the placeholder elasticsearch client", zap.Error(placeholderErr))
		}
		return
	}
	setConfigError(nil)
}

func defaultConfig(createIfMissing bool) esconfig.Config {
	config, exists, err := esconfig.R().GetDefaultForAuth() // Use ForAuth to get cleartext password
	replaceWithEnv := true

	if err != nil {
		zap.L().Error("Could not get default ElasticSearch config", zap.Error(err))
	} else if !exists {
		urls := viper.GetStringSlice("ELASTICSEARCH_URLS")
		auth := viper.GetBool("ELASTICSEARCH_AUTH")
		insecure := viper.GetBool("ELASTICSEARCH_INSECURE")
		username := viper.GetString("ELASTICSEARCH_USERNAME")
		password := viper.GetString("ELASTICSEARCH_PASSWORD")

		config = esconfig.Config{
			Name:     "default",
			URLs:     urls,
			Default:  true,
			Auth:     auth,
			Insecure: insecure,
			Username: username,
			Password: password,
		}
		if createIfMissing {
			zap.L().Warn("Default ElasticSearch config does not exists, creating one using environment variables",
				zap.Strings("urls", urls), zap.Bool("auth", auth), zap.Bool("insecure", insecure))
			id, err := esconfig.R().Create(config)
			if err != nil {
				zap.L().Error("Could not create default ElasticSearch config", zap.Error(err))
			} else {
				zap.L().Info("Default ElasticSearch config created", zap.Int64("id", id), zap.Strings("urls", urls))
			}
		} else {
			zap.L().Warn("Default ElasticSearch config does not exists, using environment variables",
				zap.Strings("urls", urls), zap.Bool("auth", auth), zap.Bool("insecure", insecure))
		}
		replaceWithEnv = false
	}

	if replaceWithEnv && len(config.URLs) == 0 {
		config.URLs = viper.GetStringSlice("ELASTICSEARCH_URLS")
		zap.L().Warn("ElasticSearch default config does not contains any urls, using ELASTICSEARCH_URLS", zap.Strings("urls", config.URLs))
	}
	return config
}

func clientConfig(config esconfig.Config) elasticsearch.Config {
	esClientConfig := elasticsearch.Config{
		Addresses: config.URLs,
	}

	// Apply authentication if enabled (password is cleartext from GetDefaultForAuth)
	if config.Auth {
		esClientConfig.Username = config.Username
		esClientConfig.Password = config.Password
		zap.L().Info("ElasticSearch authentication enabled", zap.String("username", config.Username))
	}

	// A connection attempt to an unreachable cluster fails after ELASTICSEARCH_DIAL_TIMEOUT instead of the system
	// default (up to minutes), so that the engine does not hang when Elasticsearch is down.
	dialer := &net.Dialer{Timeout: dialTimeout(), KeepAlive: 30 * time.Second}

	if config.Insecure {
		esClientConfig.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			DialContext:     dialer.DialContext,
		}
		zap.L().Warn("ElasticSearch TLS verification disabled (insecure mode)")
	} else {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.DialContext = dialer.DialContext
		esClientConfig.Transport = transport
	}
	return esClientConfig
}

func dialTimeout() time.Duration {
	timeout := viper.GetDuration("ELASTICSEARCH_DIAL_TIMEOUT")
	if timeout <= 0 {
		return 5 * time.Second
	}
	return timeout
}

func setConfigError(err error) {
	configErrMu.Lock()
	defer configErrMu.Unlock()
	configErr = err
}

func getConfigError() error {
	configErrMu.RLock()
	defer configErrMu.RUnlock()
	return configErr
}

// Ping checks that the cluster of the global client answers. It is the check function of the availability monitor.
func Ping(ctx context.Context) error {
	if err := getConfigError(); err != nil {
		return err
	}
	client := elasticsearchsdk.C()
	if client == nil {
		return errors.New("elasticsearch client is not initialized")
	}
	res, err := client.Ping().Perform(ctx)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("elasticsearch answered the ping with the status %d", res.StatusCode)
	}
	return nil
}
