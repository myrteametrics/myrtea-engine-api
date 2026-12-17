package app

import (
	"github.com/myrteametrics/myrtea-sdk/v5/helpers"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// ConfigPath is the toml configuration file path
var ConfigPath = "config"

// ConfigName is the toml configuration file name
var ConfigName = "engine-api"

// EnvPrefix is the standard environment variable prefix
var EnvPrefix = "MYRTEA"

// AllowedConfigKey list every allowed configuration key
var AllowedConfigKey = [][]helpers.ConfigKey{
	helpers.GetGeneralConfigKeys(),
	helpers.GetHTTPServerConfigKeys(),
	helpers.GetElasticsearchConfigKeys(),
	helpers.GetPostgresqlConfigKeys(),
	{
		{Type: helpers.StringFlag, Name: "POSTGRESQL_CONN_POOL_MAX_OPEN", DefaultValue: "6", Description: "PostgreSQL connection pool max open"},
		{Type: helpers.StringFlag, Name: "POSTGRESQL_CONN_POOL_MAX_IDLE", DefaultValue: "3", Description: "PostgreSQL connection pool max idle"},
		{Type: helpers.StringFlag, Name: "POSTGRESQL_CONN_MAX_LIFETIME", DefaultValue: "0", Description: "PostgreSQL connection max lifetime"},
		{Type: helpers.StringFlag, Name: "POSTGRESQL_MIGRATION_ON_STARTUP", DefaultValue: "true", Description: "Run migrations on startup"},
	},
	// SMTP configuration
	{
		{Type: helpers.StringFlag, Name: "SMTP_USERNAME", DefaultValue: "smtp@example.com", Description: "SMTP Authentication Username"},
		{Type: helpers.StringFlag, Name: "SMTP_PASSWORD", DefaultValue: "", Description: "SMTP Authentication password"},
		{Type: helpers.StringFlag, Name: "SMTP_HOST", DefaultValue: "smtp.example.com", Description: "SMTP Authentication host"},
		{Type: helpers.StringFlag, Name: "SMTP_PORT", DefaultValue: "465", Description: "SMTP Authentication port"},
	},
	// Authentication OIDC configuration
	{
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_CLIENT_ID", DefaultValue: "", Description: "A unique identifier representing the client application seeking access to the server's resources."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_CLIENT_SECRET", DefaultValue: "", Description: "A shared secret between the client application and the authentication server to prove the client's identity."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_REDIRECT_URL", DefaultValue: "https://127.0.0.1:5556/auth/oidc/callback", Description: "The redirection URL to which the user will be redirected after successful authentication."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_ISSUER_URL", DefaultValue: "", Description: "The URL of the OIDC (OpenID Connect) server providing the authentication service."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_FRONT_END_URL", DefaultValue: "https://127.0.0.1:4200", Description: "The URL of the front-end application to which the user will be redirected after successful authentication."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_ENCRYPTION_KEY", DefaultValue: "hisis24characterslongs", Description: "The secret key used for state encryption/decryption in the OpenID Connect authentication process."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_OIDC_SCOPES", DefaultValue: "The scopes of access requested when authenticating with the OIDC server. (Only if AUTHENTICATION_MODE=`OIDC`)"},
	},
	//
	{
		{Type: helpers.StringFlag, Name: "HTTP_SERVER_API_ENABLE_VERBOSE_ERROR", DefaultValue: "false", Description: "Run the API with verbose error"},
		{Type: helpers.StringFlag, Name: "SWAGGER_HOST", DefaultValue: "localhost:9000", Description: "Swagger UI target hostname"},
		{Type: helpers.StringFlag, Name: "SWAGGER_BASEPATH", DefaultValue: "/api/v5", Description: "Swagger UI target basepath"},
		{Type: helpers.StringFlag, Name: "ENABLE_CRONS_ON_START", DefaultValue: "true", Description: "Enable crons on startup"},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_MODE", DefaultValue: "BASIC", Description: "Authentication mode"},
		{Type: helpers.StringFlag, Name: "MAX_EXTERNAL_CONFIG_VERSIONS_TO_KEEP", DefaultValue: 5, Description: "Maximum number of historical versions to keep for external configurations. When a new version is added, versions exceeding this number will be deleted, starting with the oldest."},
		{Type: helpers.StringFlag, Name: "MAX_CONFIG_HISTORY_RECORDS", DefaultValue: 100, Description: "Maximum number of historical versions to keep for configuration history. When a new version is added, versions exceeding this number will be deleted, starting with the oldest."},
		{Type: helpers.StringFlag, Name: "API_KEY_CACHE_DURATION", DefaultValue: "1h", Description: "Specify the duration for how long the API token will be cached."},
		{Type: helpers.StringFlag, Name: "AUTHENTICATION_CREATE_SUPERUSER", DefaultValue: "false", Description: "Create superuser if not exists"},
		{Type: helpers.StringFlag, Name: "JWT_SIGNING_KEY", DefaultValue: "", Description: "JWT signing key for token generation. If not set, a random key will be generated on startup (in production mode only)."},
		{Type: helpers.StringFlag, Name: "JOB_BOOST_LIFETIME", DefaultValue: "5m", Description: "Time-to-live for boost and revert actions in the BoostManager. Actions older than this duration will be automatically cleaned up."},
		{Type: helpers.StringFlag, Name: "AGGREGATEINGESTER_QUEUE_BUFFER_SIZE", DefaultValue: "100", Description: "Aggregate ingester queue buffer size"},
		{Type: helpers.StringFlag, Name: "FACT_EXECUTE_CACHE_TTL", DefaultValue: "10m", Description: "How long the result of POST /engine/facts/execute is cached for identical requests, on each instance (e.g. 1m). 0s disables the cache."},
		{Type: helpers.StringFlag, Name: "FACT_EXECUTE_CACHE_MAX_HITS", DefaultValue: "100", Description: "Results of POST /engine/facts/execute with more hits than this are not cached."},
		{Type: helpers.StringFlag, Name: "FACT_EXECUTE_CACHE_MAX_BYTES", DefaultValue: "262144", Description: "Results of POST /engine/facts/execute larger than this number of bytes once encoded in JSON (hits and aggregations) are not cached. 0 disables the limit."},
		{Type: helpers.StringFlag, Name: "FACT_EXECUTE_CACHE_MAX_ENTRIES", DefaultValue: "50000", Description: "Maximum number of results of POST /engine/facts/execute kept in cache, on each instance."},
		{Type: helpers.StringFlag, Name: "FACT_EXECUTE_MAX_CONCURRENT", DefaultValue: "100", Description: "Maximum number of Elasticsearch executions of POST /engine/facts/execute running at the same time, on each instance. Others are rejected immediately with a 429. 0 disables the limit."},
	},
}

func InitConfiguration() {
	helpers.InitializeConfig(AllowedConfigKey, ConfigName, ConfigPath, EnvPrefix)

	// Custom plugins config
	v := viper.New()
	v.SetConfigName("services")
	v.AddConfigPath("config")
	err := v.ReadInConfig()
	if err != nil {
		zap.L().Warn("No plugins configuration found", zap.Error(err))
		return
	}
	err = viper.MergeConfigMap(v.AllSettings())
	if err != nil {
		zap.L().Warn("No plugins configuration found", zap.Error(err))
	}

}
