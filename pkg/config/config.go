package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/usageestimate"
	"gopkg.in/yaml.v3"
)

const (
	defaultAccessLogRotateMaxSizeMB  = 100
	defaultAccessLogRotateMaxBackups = 14
	defaultAccessLogRotateMaxAgeDays = 14
	DefaultProvidersDir              = "./config/providers"
	DefaultProvidersDSLFile          = "./config/onr.conf"
)

var allowedTrafficDumpSections = []string{
	"meta",
	"origin_request",
	"upstream_request",
	"upstream_response",
	"proxy_response",
	"stream",
}

type AccessLogRotateConfig struct {
	Enabled    bool `yaml:"enabled"`
	MaxSizeMB  int  `yaml:"max_size_mb"`
	MaxBackups int  `yaml:"max_backups"`
	MaxAgeDays int  `yaml:"max_age_days"`
	Compress   bool `yaml:"compress"`

	maxSizeMBSet  bool `yaml:"-"`
	maxBackupsSet bool `yaml:"-"`
	maxAgeDaysSet bool `yaml:"-"`
}

func (c *AccessLogRotateConfig) UnmarshalYAML(value *yaml.Node) error {
	type rawRotate struct {
		Enabled    bool `yaml:"enabled"`
		MaxSizeMB  int  `yaml:"max_size_mb"`
		MaxBackups int  `yaml:"max_backups"`
		MaxAgeDays int  `yaml:"max_age_days"`
		Compress   bool `yaml:"compress"`
	}
	var raw rawRotate
	if err := value.Decode(&raw); err != nil {
		return err
	}
	c.Enabled = raw.Enabled
	c.MaxSizeMB = raw.MaxSizeMB
	c.MaxBackups = raw.MaxBackups
	c.MaxAgeDays = raw.MaxAgeDays
	c.Compress = raw.Compress
	c.maxSizeMBSet = false
	c.maxBackupsSet = false
	c.maxAgeDaysSet = false

	if value.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(value.Content); i += 2 {
		key := strings.TrimSpace(value.Content[i].Value)
		switch key {
		case "max_size_mb":
			c.maxSizeMBSet = true
		case "max_backups":
			c.maxBackupsSet = true
		case "max_age_days":
			c.maxAgeDaysSet = true
		}
	}
	return nil
}

type AppNameInferConfig struct {
	Enabled bool   `yaml:"enabled"`
	Unknown string `yaml:"unknown"`
}

type LoggingConfig struct {
	Level                 string                `yaml:"level"`
	AccessLog             bool                  `yaml:"access_log"`
	AccessLogPath         string                `yaml:"access_log_path"`
	AccessLogFormat       string                `yaml:"access_log_format"`
	AccessLogFormatPreset string                `yaml:"access_log_format_preset"`
	AccessLogRotate       AccessLogRotateConfig `yaml:"access_log_rotate"`
	AppNameInfer          AppNameInferConfig    `yaml:"appname_infer"`
}

type MeterryConfig struct {
	Enabled             bool                 `yaml:"enabled"`
	BaseURL             string               `yaml:"base_url"`
	ProjectID           string               `yaml:"project_id"`
	APIKey              string               `yaml:"api_key"`
	ExtractorRuleSet    string               `yaml:"extractor_rule_set_id"`
	OutboxDir           string               `yaml:"outbox_dir"`
	RequestTimeoutMs    int                  `yaml:"request_timeout_ms"`
	RetryIntervalMs     int                  `yaml:"retry_interval_ms"`
	OnlyBillableSuccess *bool                `yaml:"only_billable_success"`
	SubjectType         string               `yaml:"subject_type"`
	FallbackSubjectID   string               `yaml:"fallback_subject_id"`
	BalanceEnforcement  MeterryBalanceConfig `yaml:"balance_enforcement"`
}

type MeterryBalanceConfig struct {
	Enabled             bool   `yaml:"enabled"`
	Currency            string `yaml:"currency"`
	FailureMode         string `yaml:"failure_mode"`
	RequestTimeoutMs    int    `yaml:"request_timeout_ms"`
	CacheTTLMS          int    `yaml:"cache_ttl_ms"`
	NegativeCacheTTLMS  int    `yaml:"negative_cache_ttl_ms"`
	WebhookPath         string `yaml:"webhook_path"`
	WebhookSecret       string `yaml:"webhook_secret"`
	TimestampToleranceS int    `yaml:"timestamp_tolerance_s"`
}

type RedisConfig struct {
	Enabled              bool   `yaml:"enabled"`
	Addr                 string `yaml:"addr"`
	Username             string `yaml:"username"`
	Password             string `yaml:"password"`
	TLS                  bool   `yaml:"tls"`
	KeyPrefix            string `yaml:"key_prefix"`
	OperationTimeoutMs   int    `yaml:"operation_timeout_ms"`
	AccessKeyMode        string `yaml:"access_key_mode"`
	BillingStream        string `yaml:"billing_stream"`
	BillingConsumerGroup string `yaml:"billing_consumer_group"`
	BillingConsumerName  string `yaml:"billing_consumer_name"`
	BillingMaxAttempts   int    `yaml:"billing_max_attempts"`
	AccessKeyHashSecret  string `yaml:"access_key_hash_secret"`
}

type Config struct {
	Server struct {
		Listen         string `yaml:"listen"`
		ReadTimeoutMs  int    `yaml:"read_timeout_ms"`
		WriteTimeoutMs int    `yaml:"write_timeout_ms"`
		PidFile        string `yaml:"pid_file"`
	} `yaml:"server"`

	Auth struct {
		APIKey string `yaml:"api_key"`
		// TokenKey controls onr:v1 token-key auth behavior.
		TokenKey struct {
			// AllowBYOKWithoutK allows BYOK token keys that only contain uk/uk64 without k/k64.
			// Default false for safety.
			AllowBYOKWithoutK bool `yaml:"allow_byok_without_k"`
		} `yaml:"token_key"`
	} `yaml:"auth"`

	Providers struct {
		Dir string `yaml:"dir"`
		// AutoReload watches the resolved provider DSL source directory and reloads provider DSL files at runtime.
		AutoReload struct {
			Enabled    bool `yaml:"enabled"`
			DebounceMs int  `yaml:"debounce_ms"`
		} `yaml:"auto_reload"`
	} `yaml:"providers"`

	Keys struct {
		File string `yaml:"file"`
	} `yaml:"keys"`

	Models struct {
		// File is an optional models list file. If not set or missing, /v1/models returns an empty list.
		File string `yaml:"file"`
	} `yaml:"models"`

	OAuth struct {
		// TokenPersist controls whether OAuth access tokens should be persisted to disk.
		TokenPersist struct {
			Enabled bool   `yaml:"enabled"`
			Dir     string `yaml:"dir"`
		} `yaml:"token_persist"`
	} `yaml:"oauth"`

	Pricing struct {
		Enabled bool `yaml:"enabled"`
		// File points to base model pricing data.
		File string `yaml:"file"`
		// OverridesFile points to local pricing overrides (channel/provider multipliers and model overrides).
		OverridesFile string `yaml:"overrides_file"`
	} `yaml:"pricing"`

	// UpstreamProxies configures outbound HTTP proxy by provider name.
	// Values are proxy URLs (e.g. "http://127.0.0.1:7890").
	UpstreamProxies struct {
		ByProvider map[string]string `yaml:"by_provider"`
	} `yaml:"upstream_proxies"`

	UsageEstimation usageestimate.Config `yaml:"usage_estimation"`
	Meterry         MeterryConfig        `yaml:"meterry"`
	Redis           RedisConfig          `yaml:"redis"`

	TrafficDump struct {
		Enabled     bool     `yaml:"enabled"`
		Dir         string   `yaml:"dir"`
		FilePath    string   `yaml:"file_path"`
		MaxBytes    int      `yaml:"max_bytes"`
		MaskSecrets bool     `yaml:"mask_secrets"`
		Sections    []string `yaml:"sections"`
	} `yaml:"traffic_dump"`

	Logging LoggingConfig `yaml:"logging"`
}

// Load reads the YAML config file at path, applies defaults and environment overrides,
// validates the result, and returns a non-nil *Config.
// path is used verbatim (not TrimSpace'd); returns an error when the file cannot be read,
// is not valid YAML, or fails validation.
func Load(path string) (*Config, error) {
	// #nosec G304 -- path is provided by trusted config/flag.
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	applyDefaults(&cfg)
	applyEnvOverrides(&cfg)
	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ResolveProviderDSLSource returns the effective provider DSL path and whether it looks like a file.
// cfg may be nil (falls back to DefaultProvidersDSLFile / DefaultProvidersDir).
func ResolveProviderDSLSource(cfg *Config) (string, bool) {
	if cfg != nil && strings.TrimSpace(cfg.Providers.Dir) != "" {
		p := strings.TrimSpace(cfg.Providers.Dir)
		return p, providerDSLSourceLooksLikeFile(p)
	}
	if _, err := os.Stat(DefaultProvidersDSLFile); err == nil {
		return DefaultProvidersDSLFile, true
	}
	return DefaultProvidersDir, false
}

// ResolveProviderDSLWatchDir returns the directory to watch for provider DSL file changes.
// cfg may be nil (falls back to DefaultProvidersDSLFile's parent / DefaultProvidersDir).
// When the resolved path points to a file, the directory containing it is returned.
func ResolveProviderDSLWatchDir(cfg *Config) string {
	if cfg != nil && strings.TrimSpace(cfg.Providers.Dir) != "" {
		return normalizeProviderDSLWatchDir(strings.TrimSpace(cfg.Providers.Dir))
	}
	if _, err := os.Stat(DefaultProvidersDSLFile); err == nil {
		return filepath.Dir(DefaultProvidersDSLFile)
	}
	return DefaultProvidersDir
}

// normalizeProviderDSLWatchDir returns the directory to watch for a given provider DSL path.
// When path points to an existing non-directory file (or has a .conf extension), its parent directory is returned.
// path is TrimSpace'd; returns "" when empty.
func normalizeProviderDSLWatchDir(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return ""
	}
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return filepath.Dir(p)
	}
	if filepath.Ext(p) == ".conf" {
		return filepath.Dir(p)
	}
	return p
}

// providerDSLSourceLooksLikeFile reports whether path refers to a single DSL file.
// path is TrimSpace'd; returns false for empty input.
// Checks the filesystem when available; falls back to the .conf extension.
func providerDSLSourceLooksLikeFile(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	if info, err := os.Stat(p); err == nil {
		return !info.IsDir()
	}
	return strings.EqualFold(filepath.Ext(p), ".conf")
}

// applyDefaults fills unset fields in cfg with their default values.
// cfg must be non-nil.
func applyDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.Server.Listen) == "" {
		cfg.Server.Listen = ":3300"
	}
	if cfg.Server.ReadTimeoutMs <= 0 {
		cfg.Server.ReadTimeoutMs = 60000
	}
	if cfg.Server.WriteTimeoutMs <= 0 {
		cfg.Server.WriteTimeoutMs = 60000
	}
	if strings.TrimSpace(cfg.Server.PidFile) == "" {
		cfg.Server.PidFile = "/var/run/onr.pid"
	}
	if cfg.Providers.AutoReload.DebounceMs <= 0 {
		cfg.Providers.AutoReload.DebounceMs = 300
	}
	if strings.TrimSpace(cfg.Keys.File) == "" {
		cfg.Keys.File = "./keys.yaml"
	}
	if strings.TrimSpace(cfg.Models.File) == "" {
		cfg.Models.File = "./models.yaml"
	}
	if strings.TrimSpace(cfg.OAuth.TokenPersist.Dir) == "" {
		cfg.OAuth.TokenPersist.Dir = "./run/oauth"
	}
	if strings.TrimSpace(cfg.Pricing.File) == "" {
		cfg.Pricing.File = "./price.yaml"
	}
	if strings.TrimSpace(cfg.Pricing.OverridesFile) == "" {
		cfg.Pricing.OverridesFile = "./price_overrides.yaml"
	}

	if cfg.UpstreamProxies.ByProvider == nil {
		cfg.UpstreamProxies.ByProvider = map[string]string{}
	}
	cfg.UpstreamProxies.ByProvider = normalizeProviderStringMap(cfg.UpstreamProxies.ByProvider)

	usageestimate.ApplyDefaults(&cfg.UsageEstimation)
	applyMeterryDefaults(&cfg.Meterry)
	applyRedisDefaults(&cfg.Redis)
	applyTrafficDumpDefaults(cfg)
	applyLoggingDefaults(&cfg.Logging)
}

// applyRedisDefaults fills unset Redis config fields with their default values. cfg must be non-nil.
func applyRedisDefaults(cfg *RedisConfig) {
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = "redis://127.0.0.1:6379/0"
	}
	if strings.TrimSpace(cfg.KeyPrefix) == "" {
		cfg.KeyPrefix = "onr"
	}
	if cfg.OperationTimeoutMs <= 0 {
		cfg.OperationTimeoutMs = 500
	}
	if strings.TrimSpace(cfg.AccessKeyMode) == "" {
		cfg.AccessKeyMode = "redis_preferred"
	}
	if strings.TrimSpace(cfg.BillingStream) == "" {
		cfg.BillingStream = "meterry:events"
	}
	if strings.TrimSpace(cfg.BillingConsumerGroup) == "" {
		cfg.BillingConsumerGroup = "onr-billing"
	}
	if cfg.BillingMaxAttempts <= 0 {
		cfg.BillingMaxAttempts = 10
	}
}

// applyMeterryDefaults fills unset Meterry config fields with their default values. cfg must be non-nil.
func applyMeterryDefaults(cfg *MeterryConfig) {
	if strings.TrimSpace(cfg.OutboxDir) == "" {
		cfg.OutboxDir = "./run/meterry"
	}
	if cfg.RequestTimeoutMs <= 0 {
		cfg.RequestTimeoutMs = 3000
	}
	if cfg.RetryIntervalMs <= 0 {
		cfg.RetryIntervalMs = 1000
	}
	if strings.TrimSpace(cfg.SubjectType) == "" {
		cfg.SubjectType = "api_key"
	}
	if cfg.OnlyBillableSuccess == nil {
		v := true
		cfg.OnlyBillableSuccess = &v
	}
	if strings.TrimSpace(cfg.BalanceEnforcement.Currency) == "" {
		cfg.BalanceEnforcement.Currency = "USD"
	}
	if strings.TrimSpace(cfg.BalanceEnforcement.FailureMode) == "" {
		cfg.BalanceEnforcement.FailureMode = "closed"
	}
	if cfg.BalanceEnforcement.RequestTimeoutMs <= 0 {
		cfg.BalanceEnforcement.RequestTimeoutMs = 1000
	}
	if cfg.BalanceEnforcement.CacheTTLMS <= 0 {
		cfg.BalanceEnforcement.CacheTTLMS = 3000
	}
	if cfg.BalanceEnforcement.NegativeCacheTTLMS <= 0 {
		cfg.BalanceEnforcement.NegativeCacheTTLMS = 1000
	}
	if strings.TrimSpace(cfg.BalanceEnforcement.WebhookPath) == "" {
		cfg.BalanceEnforcement.WebhookPath = "/internal/meterry/webhook"
	}
	if cfg.BalanceEnforcement.TimestampToleranceS <= 0 {
		cfg.BalanceEnforcement.TimestampToleranceS = 300
	}
}

// applyTrafficDumpDefaults fills unset traffic-dump config fields with their default values. cfg must be non-nil.
func applyTrafficDumpDefaults(cfg *Config) {
	if strings.TrimSpace(cfg.TrafficDump.Dir) == "" {
		cfg.TrafficDump.Dir = "./dumps"
	}
	if strings.TrimSpace(cfg.TrafficDump.FilePath) == "" {
		cfg.TrafficDump.FilePath = "{{.request_id}}.log"
	}
	if cfg.TrafficDump.MaxBytes == 0 {
		cfg.TrafficDump.MaxBytes = 1 * 1024 * 1024
	}
	// default true
	if !cfg.TrafficDump.MaskSecrets {
		cfg.TrafficDump.MaskSecrets = true
	}
}

// applyLoggingDefaults fills unset logging config fields with their default values. cfg must be non-nil.
func applyLoggingDefaults(cfg *LoggingConfig) {
	if strings.TrimSpace(cfg.Level) == "" {
		cfg.Level = "info"
	}
	// default true for local debugging
	if !cfg.AccessLog {
		cfg.AccessLog = true
	}
	if !cfg.AccessLogRotate.maxSizeMBSet {
		cfg.AccessLogRotate.MaxSizeMB = defaultAccessLogRotateMaxSizeMB
	}
	if !cfg.AccessLogRotate.maxBackupsSet {
		cfg.AccessLogRotate.MaxBackups = defaultAccessLogRotateMaxBackups
	}
	if !cfg.AccessLogRotate.maxAgeDaysSet {
		cfg.AccessLogRotate.MaxAgeDays = defaultAccessLogRotateMaxAgeDays
	}
}

// applyEnvOverrides applies environment variable overrides to cfg. cfg must be non-nil.
func applyEnvOverrides(cfg *Config) {
	applyEnvServerAuthOverrides(cfg)
	applyEnvProviderAndDataOverrides(cfg)
	applyProviderProxyEnvOverrides(cfg)
	applyEnvMeterryOverrides(cfg)
	applyEnvRedisOverrides(cfg)
	applyEnvTrafficDumpOverrides(cfg)
	applyEnvLoggingOverrides(cfg)
}

// applyEnvRedisOverrides applies ONR_REDIS_* environment variable overrides to cfg.Redis. cfg must be non-nil.
func applyEnvRedisOverrides(cfg *Config) {
	cfg.Redis.Enabled = envBool("ONR_REDIS_ENABLED", cfg.Redis.Enabled)
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_ADDR")); v != "" {
		cfg.Redis.Addr = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_USERNAME")); v != "" {
		cfg.Redis.Username = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_PASSWORD")); v != "" {
		cfg.Redis.Password = v
	}
	cfg.Redis.TLS = envBool("ONR_REDIS_TLS", cfg.Redis.TLS)
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_KEY_PREFIX")); v != "" {
		cfg.Redis.KeyPrefix = v
	}
	if n, ok := envInt("ONR_REDIS_OPERATION_TIMEOUT_MS"); ok && n > 0 {
		cfg.Redis.OperationTimeoutMs = n
	}
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_ACCESS_KEY_MODE")); v != "" {
		cfg.Redis.AccessKeyMode = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_BILLING_STREAM")); v != "" {
		cfg.Redis.BillingStream = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_BILLING_CONSUMER_GROUP")); v != "" {
		cfg.Redis.BillingConsumerGroup = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_REDIS_BILLING_CONSUMER_NAME")); v != "" {
		cfg.Redis.BillingConsumerName = v
	}
	if n, ok := envInt("ONR_REDIS_BILLING_MAX_ATTEMPTS"); ok && n > 0 {
		cfg.Redis.BillingMaxAttempts = n
	}
	if v := strings.TrimSpace(os.Getenv("ONR_ACCESS_KEY_HASH_SECRET")); v != "" {
		cfg.Redis.AccessKeyHashSecret = v
	}
}

// applyEnvMeterryOverrides applies ONR_METERRY_* environment variable overrides to cfg.Meterry. cfg must be non-nil.
func applyEnvMeterryOverrides(cfg *Config) {
	cfg.Meterry.Enabled = envBool("ONR_METERRY_ENABLED", cfg.Meterry.Enabled)
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_BASE_URL")); v != "" {
		cfg.Meterry.BaseURL = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_PROJECT_ID")); v != "" {
		cfg.Meterry.ProjectID = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_API_KEY")); v != "" {
		cfg.Meterry.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_EXTRACTOR_RULE_SET_ID")); v != "" {
		cfg.Meterry.ExtractorRuleSet = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_OUTBOX_DIR")); v != "" {
		cfg.Meterry.OutboxDir = v
	}
	if n, ok := envInt("ONR_METERRY_REQUEST_TIMEOUT_MS"); ok && n > 0 {
		cfg.Meterry.RequestTimeoutMs = n
	}
	if n, ok := envInt("ONR_METERRY_RETRY_INTERVAL_MS"); ok && n > 0 {
		cfg.Meterry.RetryIntervalMs = n
	}
	cfg.Meterry.BalanceEnforcement.Enabled = envBool("ONR_METERRY_BALANCE_ENABLED", cfg.Meterry.BalanceEnforcement.Enabled)
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_BALANCE_CURRENCY")); v != "" {
		cfg.Meterry.BalanceEnforcement.Currency = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_BALANCE_FAILURE_MODE")); v != "" {
		cfg.Meterry.BalanceEnforcement.FailureMode = v
	}
	if n, ok := envInt("ONR_METERRY_BALANCE_REQUEST_TIMEOUT_MS"); ok && n > 0 {
		cfg.Meterry.BalanceEnforcement.RequestTimeoutMs = n
	}
	if n, ok := envInt("ONR_METERRY_BALANCE_CACHE_TTL_MS"); ok && n > 0 {
		cfg.Meterry.BalanceEnforcement.CacheTTLMS = n
	}
	if n, ok := envInt("ONR_METERRY_BALANCE_NEGATIVE_CACHE_TTL_MS"); ok && n > 0 {
		cfg.Meterry.BalanceEnforcement.NegativeCacheTTLMS = n
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_WEBHOOK_PATH")); v != "" {
		cfg.Meterry.BalanceEnforcement.WebhookPath = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_METERRY_WEBHOOK_SECRET")); v != "" {
		cfg.Meterry.BalanceEnforcement.WebhookSecret = v
	}
	if n, ok := envInt("ONR_METERRY_WEBHOOK_TIMESTAMP_TOLERANCE_S"); ok && n > 0 {
		cfg.Meterry.BalanceEnforcement.TimestampToleranceS = n
	}
}

// applyEnvServerAuthOverrides applies ONR_LISTEN, ONR_API_KEY, and related env vars to cfg. cfg must be non-nil.
func applyEnvServerAuthOverrides(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("ONR_LISTEN")); v != "" {
		cfg.Server.Listen = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_API_KEY")); v != "" {
		cfg.Auth.APIKey = v
	}
	cfg.Auth.TokenKey.AllowBYOKWithoutK = envBool("ONR_TOKEN_KEY_ALLOW_BYOK_WITHOUT_K", cfg.Auth.TokenKey.AllowBYOKWithoutK)
	if n, ok := envInt("ONR_READ_TIMEOUT_MS"); ok && n > 0 {
		cfg.Server.ReadTimeoutMs = n
	}
	if n, ok := envInt("ONR_WRITE_TIMEOUT_MS"); ok && n > 0 {
		cfg.Server.WriteTimeoutMs = n
	}
	if v := strings.TrimSpace(os.Getenv("ONR_PID_FILE")); v != "" {
		cfg.Server.PidFile = v
	}
}

// applyEnvProviderAndDataOverrides applies ONR_PROVIDERS_*, ONR_KEYS_*, ONR_MODELS_*, and related env vars. cfg must be non-nil.
func applyEnvProviderAndDataOverrides(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("ONR_PROVIDERS_DIR")); v != "" {
		cfg.Providers.Dir = v
	}
	cfg.Providers.AutoReload.Enabled = envBool("ONR_PROVIDERS_AUTO_RELOAD_ENABLED", cfg.Providers.AutoReload.Enabled)
	if n, ok := envInt("ONR_PROVIDERS_AUTO_RELOAD_DEBOUNCE_MS"); ok {
		cfg.Providers.AutoReload.DebounceMs = n
	}
	if v := strings.TrimSpace(os.Getenv("ONR_KEYS_FILE")); v != "" {
		cfg.Keys.File = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_MODELS_FILE")); v != "" {
		cfg.Models.File = v
	}
	cfg.OAuth.TokenPersist.Enabled = envBool("ONR_OAUTH_TOKEN_PERSIST_ENABLED", cfg.OAuth.TokenPersist.Enabled)
	if v := strings.TrimSpace(os.Getenv("ONR_OAUTH_TOKEN_PERSIST_DIR")); v != "" {
		cfg.OAuth.TokenPersist.Dir = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_PRICE_FILE")); v != "" {
		cfg.Pricing.File = v
	}
	cfg.Pricing.Enabled = envBool("ONR_PRICING_ENABLED", cfg.Pricing.Enabled)
	if v := strings.TrimSpace(os.Getenv("ONR_PRICE_OVERRIDES_FILE")); v != "" {
		cfg.Pricing.OverridesFile = v
	}

	cfg.UsageEstimation.Enabled = envBool("ONR_USAGE_ESTIMATION_ENABLED", cfg.UsageEstimation.Enabled)
}

// applyEnvTrafficDumpOverrides applies ONR_TRAFFIC_DUMP_* environment variable overrides to cfg. cfg must be non-nil.
func applyEnvTrafficDumpOverrides(cfg *Config) {
	cfg.TrafficDump.Enabled = envBool("ONR_TRAFFIC_DUMP_ENABLED", cfg.TrafficDump.Enabled)
	if v := strings.TrimSpace(os.Getenv("ONR_TRAFFIC_DUMP_DIR")); v != "" {
		cfg.TrafficDump.Dir = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_TRAFFIC_DUMP_FILE_PATH")); v != "" {
		cfg.TrafficDump.FilePath = v
	}
	if n, ok := envInt("ONR_TRAFFIC_DUMP_MAX_BYTES"); ok {
		cfg.TrafficDump.MaxBytes = n
	}
	cfg.TrafficDump.MaskSecrets = envBool("ONR_TRAFFIC_DUMP_MASK_SECRETS", cfg.TrafficDump.MaskSecrets)
	if v := strings.TrimSpace(os.Getenv("ONR_TRAFFIC_DUMP_SECTIONS")); v != "" {
		cfg.TrafficDump.Sections = splitCommaTrim(v)
	}
}

// applyEnvLoggingOverrides applies ONR_LOG_* and ONR_ACCESS_LOG_* environment variable overrides. cfg must be non-nil.
func applyEnvLoggingOverrides(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv("ONR_LOG_LEVEL")); v != "" {
		cfg.Logging.Level = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_ACCESS_LOG_PATH")); v != "" {
		cfg.Logging.AccessLogPath = v
	}
	if v := os.Getenv("ONR_ACCESS_LOG_FORMAT"); strings.TrimSpace(v) != "" {
		cfg.Logging.AccessLogFormat = v
	}
	if v := strings.TrimSpace(os.Getenv("ONR_ACCESS_LOG_FORMAT_PRESET")); v != "" {
		cfg.Logging.AccessLogFormatPreset = v
	}
	cfg.Logging.AccessLogRotate.Enabled = envBool("ONR_ACCESS_LOG_ROTATE_ENABLED", cfg.Logging.AccessLogRotate.Enabled)
	if n, ok := envInt("ONR_ACCESS_LOG_ROTATE_MAX_SIZE_MB"); ok {
		cfg.Logging.AccessLogRotate.MaxSizeMB = n
		cfg.Logging.AccessLogRotate.maxSizeMBSet = true
	}
	if n, ok := envInt("ONR_ACCESS_LOG_ROTATE_MAX_BACKUPS"); ok {
		cfg.Logging.AccessLogRotate.MaxBackups = n
		cfg.Logging.AccessLogRotate.maxBackupsSet = true
	}
	if n, ok := envInt("ONR_ACCESS_LOG_ROTATE_MAX_AGE_DAYS"); ok {
		cfg.Logging.AccessLogRotate.MaxAgeDays = n
		cfg.Logging.AccessLogRotate.maxAgeDaysSet = true
	}
	cfg.Logging.AccessLogRotate.Compress = envBool("ONR_ACCESS_LOG_ROTATE_COMPRESS", cfg.Logging.AccessLogRotate.Compress)
}

// envInt reads environment variable name, TrimSpaces it, and parses it as an int.
// Returns (0, false) when the variable is unset or not a valid integer.
func envInt(name string) (int, bool) {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, false
	}
	return n, true
}

// validate checks cfg for semantic errors after defaults and env overrides have been applied.
// cfg must be non-nil.
func validate(cfg *Config) error {
	if normalized, err := normalizeLogLevel(cfg.Logging.Level); err != nil {
		return err
	} else {
		cfg.Logging.Level = normalized
	}

	for prov, raw := range cfg.UpstreamProxies.ByProvider {
		p := strings.ToLower(strings.TrimSpace(prov))
		v := strings.TrimSpace(raw)
		if p == "" || v == "" {
			continue
		}
		// Keep this validation lightweight; deeper checks are done where the proxy URL is parsed.
		if !strings.Contains(v, "://") {
			return errors.New("upstream_proxies.by_provider must be a URL (e.g. http://127.0.0.1:7890)")
		}
	}
	if err := usageestimate.Validate(&cfg.UsageEstimation); err != nil {
		return err
	}
	if cfg.Providers.AutoReload.Enabled && cfg.Providers.AutoReload.DebounceMs <= 0 {
		return errors.New("providers.auto_reload.debounce_ms must be > 0 when providers.auto_reload.enabled=true")
	}
	if err := validateRuntime(cfg); err != nil {
		return err
	}
	if err := validateMeterry(&cfg.Meterry); err != nil {
		return err
	}
	if err := validateRedis(&cfg.Redis); err != nil {
		return err
	}
	return nil
}

// validateRedis validates the Redis config section. cfg must be non-nil.
func validateRedis(cfg *RedisConfig) error {
	if !cfg.Enabled {
		return nil
	}
	if strings.TrimSpace(cfg.Addr) == "" {
		return errors.New("redis.addr is required when redis.enabled=true")
	}
	if cfg.OperationTimeoutMs <= 0 {
		return errors.New("redis.operation_timeout_ms must be > 0")
	}
	if strings.TrimSpace(cfg.KeyPrefix) == "" {
		return errors.New("redis.key_prefix is required")
	}
	switch strings.ToLower(strings.TrimSpace(cfg.AccessKeyMode)) {
	case "redis_preferred", "file_only", "redis_only":
		cfg.AccessKeyMode = strings.ToLower(strings.TrimSpace(cfg.AccessKeyMode))
	default:
		return errors.New("redis.access_key_mode must be redis_preferred, redis_only, or file_only")
	}
	if cfg.AccessKeyMode != "file_only" && strings.TrimSpace(cfg.AccessKeyHashSecret) == "" {
		return errors.New("redis.access_key_hash_secret is required when Redis access keys are enabled")
	}
	if strings.TrimSpace(cfg.BillingStream) == "" || strings.TrimSpace(cfg.BillingConsumerGroup) == "" {
		return errors.New("redis billing stream and consumer group are required")
	}
	if cfg.BillingMaxAttempts <= 0 {
		return errors.New("redis.billing_max_attempts must be > 0")
	}
	return nil
}

// validateRuntime validates the traffic-dump, OAuth, and logging-rotation sections of cfg.
// cfg must be non-nil.
func validateRuntime(cfg *Config) error {
	if cfg.TrafficDump.MaxBytes < 0 {
		return errors.New("traffic_dump.max_bytes must be non-negative")
	}
	normalizedSections, err := normalizeTrafficDumpSections(cfg.TrafficDump.Sections)
	if err != nil {
		return err
	}
	cfg.TrafficDump.Sections = normalizedSections
	if cfg.OAuth.TokenPersist.Enabled && strings.TrimSpace(cfg.OAuth.TokenPersist.Dir) == "" {
		return errors.New("oauth.token_persist.dir is required when oauth.token_persist.enabled=true")
	}
	if cfg.Logging.AccessLogRotate.Enabled {
		if !cfg.Logging.AccessLog {
			return errors.New("logging.access_log must be true when logging.access_log_rotate.enabled=true")
		}
		if strings.TrimSpace(cfg.Logging.AccessLogPath) == "" {
			return errors.New("logging.access_log_path is required when logging.access_log_rotate.enabled=true")
		}
	}
	if cfg.Logging.AccessLogRotate.MaxSizeMB <= 0 {
		return errors.New("logging.access_log_rotate.max_size_mb must be > 0")
	}
	if cfg.Logging.AccessLogRotate.MaxBackups <= 0 {
		return errors.New("logging.access_log_rotate.max_backups must be > 0")
	}
	if cfg.Logging.AccessLogRotate.MaxAgeDays < 0 {
		return errors.New("logging.access_log_rotate.max_age_days must be >= 0")
	}
	return nil
}

// validateMeterry validates the Meterry config section. cfg must be non-nil.
func validateMeterry(cfg *MeterryConfig) error {
	if cfg.Enabled {
		if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.ProjectID) == "" || strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.ExtractorRuleSet) == "" {
			return errors.New("meterry requires base_url, project_id, api_key, and extractor_rule_set_id when enabled")
		}
		if cfg.RequestTimeoutMs <= 0 || cfg.RetryIntervalMs <= 0 {
			return errors.New("meterry request_timeout_ms and retry_interval_ms must be > 0")
		}
	}
	if !cfg.BalanceEnforcement.Enabled {
		return nil
	}
	if !cfg.Enabled {
		return errors.New("meterry.balance_enforcement.enabled requires meterry.enabled=true")
	}
	if strings.TrimSpace(cfg.BalanceEnforcement.Currency) == "" {
		return errors.New("meterry.balance_enforcement.currency is required")
	}
	switch strings.ToLower(strings.TrimSpace(cfg.BalanceEnforcement.FailureMode)) {
	case "open", "closed":
		cfg.BalanceEnforcement.FailureMode = strings.ToLower(strings.TrimSpace(cfg.BalanceEnforcement.FailureMode))
	default:
		return errors.New("meterry.balance_enforcement.failure_mode must be open or closed")
	}
	if cfg.BalanceEnforcement.RequestTimeoutMs <= 0 {
		return errors.New("meterry.balance_enforcement.request_timeout_ms must be > 0")
	}
	if cfg.BalanceEnforcement.CacheTTLMS <= 0 {
		return errors.New("meterry.balance_enforcement.cache_ttl_ms must be > 0")
	}
	if cfg.BalanceEnforcement.NegativeCacheTTLMS <= 0 {
		return errors.New("meterry.balance_enforcement.negative_cache_ttl_ms must be > 0")
	}
	if !strings.HasPrefix(strings.TrimSpace(cfg.BalanceEnforcement.WebhookPath), "/") {
		return errors.New("meterry.balance_enforcement.webhook_path must start with /")
	}
	if strings.TrimSpace(cfg.BalanceEnforcement.WebhookSecret) == "" {
		return errors.New("meterry.balance_enforcement.webhook_secret is required when balance enforcement is enabled")
	}
	if cfg.BalanceEnforcement.TimestampToleranceS <= 0 {
		return errors.New("meterry.balance_enforcement.timestamp_tolerance_s must be > 0")
	}
	return nil
}

// RequestTimeout converts RequestTimeoutMs to a time.Duration.
func (c MeterryConfig) RequestTimeout() time.Duration {
	return time.Duration(c.RequestTimeoutMs) * time.Millisecond
}

// RetryInterval converts RetryIntervalMs to a time.Duration.
func (c MeterryConfig) RetryInterval() time.Duration {
	return time.Duration(c.RetryIntervalMs) * time.Millisecond
}

// BalanceRequestTimeout converts BalanceEnforcement.RequestTimeoutMs to a time.Duration.
func (c MeterryConfig) BalanceRequestTimeout() time.Duration {
	return time.Duration(c.BalanceEnforcement.RequestTimeoutMs) * time.Millisecond
}

// BalanceCacheTTL converts BalanceEnforcement.CacheTTLMS to a time.Duration.
func (c MeterryConfig) BalanceCacheTTL() time.Duration {
	return time.Duration(c.BalanceEnforcement.CacheTTLMS) * time.Millisecond
}

// BalanceNegativeCacheTTL converts BalanceEnforcement.NegativeCacheTTLMS to a time.Duration.
func (c MeterryConfig) BalanceNegativeCacheTTL() time.Duration {
	return time.Duration(c.BalanceEnforcement.NegativeCacheTTLMS) * time.Millisecond
}

// normalizeLogLevel returns the canonical lowercase log level name or an error.
// level is TrimSpace'd and lowercased; empty string maps to "info".
func normalizeLogLevel(level string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "", "info":
		return "info", nil
	case "debug":
		return "debug", nil
	case "warn":
		return "warn", nil
	case "error":
		return "error", nil
	default:
		return "", errors.New("logging.level must be one of: debug, info, warn, error")
	}
}

// envBool reads environment variable name and parses it as a boolean (1/true/yes/y/on = true; 0/false/no/n/off = false).
// Returns def when the variable is unset or has an unrecognized value.
func envBool(name string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "y", "on":
		return true
	case "0", "false", "no", "n", "off":
		return false
	default:
		return def
	}
}

// normalizeTrafficDumpSections validates and deduplicates traffic-dump section names.
// sections are TrimSpace'd and lowercased; unknown names return an error. May return nil for empty input.
func normalizeTrafficDumpSections(sections []string) ([]string, error) {
	if len(sections) == 0 {
		return nil, nil
	}
	normalized := make([]string, 0, len(sections))
	seen := make(map[string]struct{}, len(sections))
	for _, raw := range sections {
		sec := strings.ToLower(strings.TrimSpace(raw))
		if sec == "" {
			continue
		}
		if !slices.Contains(allowedTrafficDumpSections, sec) {
			return nil, fmt.Errorf("traffic_dump.sections contains unsupported section %q (allowed: %s)", raw, strings.Join(allowedTrafficDumpSections, ","))
		}
		if _, ok := seen[sec]; ok {
			continue
		}
		seen[sec] = struct{}{}
		normalized = append(normalized, sec)
	}
	if len(normalized) == 0 {
		return nil, nil
	}
	return normalized, nil
}

// splitCommaTrim splits v on commas, TrimSpaces each part, and drops empty parts.
// v is used verbatim (not pre-trimmed).
func splitCommaTrim(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

var envProviderProxyPattern = regexp.MustCompile(`^ONR_UPSTREAM_PROXY_([A-Z0-9_]+)$`)

// applyProviderProxyEnvOverrides requires a non-nil config loaded by Load.
func applyProviderProxyEnvOverrides(cfg *Config) {
	if cfg.UpstreamProxies.ByProvider == nil {
		cfg.UpstreamProxies.ByProvider = map[string]string{}
	}
	for _, kv := range os.Environ() {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		m := envProviderProxyPattern.FindStringSubmatch(k)
		if m == nil {
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(m[1]))
		if provider == "" {
			continue
		}
		// Allow unsetting by providing empty string.
		if v == "" {
			delete(cfg.UpstreamProxies.ByProvider, provider)
			continue
		}
		cfg.UpstreamProxies.ByProvider[provider] = v
	}
}

// normalizeProviderStringMap returns a new map with keys lowercased/TrimSpace'd and empty-value entries removed.
// in may be nil (returns empty map).
func normalizeProviderStringMap(in map[string]string) map[string]string {
	if in == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		if key == "" {
			continue
		}
		if val == "" {
			delete(out, key)
			continue
		}
		out[key] = val
	}
	return out
}
