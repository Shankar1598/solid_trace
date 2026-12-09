package config

import (
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Port               string
	QueryPort          string
	PebblePath         string
	LogsDuckDBPath     string
	LogsParquetPath    string
	LogsDiskLimitBytes int64
	LogsBinCacheBytes  int64
	LogsHeavyReadSlots int
	SQLitePath         string // Rails SQLite for project key auth and issues
	MessageQueuePath   string // Separate SQLite for event_store_messages
	// ArtifactPath is the folder that keeps the bytes of Artifacts when
	// there is no ObjectStore, and the temporary files of their uploads.
	ArtifactPath string

	IngestMaxWaiting          int
	IngestIdleTimeout         time.Duration
	IngestRefuseForwardedHTTP bool

	StorageTiers []StorageTier

	ObjectStore *ObjectStore

	ClickHouse ClickHouse

	CPUProfileDir string

	Debug bool

	Warnings []string
}

const DefaultIngestIdleTimeoutSeconds = 10

const DefaultLogsBinCacheMB = 64

func DefaultLogsHeavyReadSlots(cpus int) int {
	return min(2, max(1, cpus/4))
}

const (
	ObjectStoreS3  = "s3"
	ObjectStoreGCS = "gcs"
)

const GCSEndpoint = "https://storage.googleapis.com"

type ObjectStore struct {
	Kind     string
	Bucket   string
	Prefix   string
	Region   string
	Endpoint string
	KeyID    string
	Secret   string
}

type ClickHouse struct {
	Address       string
	Database      string
	User          string
	Password      string
	ConfigDir     string
	StoragePolicy string
}

type clickHouseFile struct {
	Address   *string `yaml:"address"`
	Database  *string `yaml:"database"`
	User      *string `yaml:"user"`
	ConfigDir *string `yaml:"config_dir"`
}

type objectStoreFile struct {
	Kind            string    `yaml:"kind"`
	Bucket          string    `yaml:"bucket"`
	Prefix          *string   `yaml:"prefix"`
	Region          string    `yaml:"region"`
	Endpoint        string    `yaml:"endpoint"`
	LocalCacheHours yaml.Node `yaml:"local_cache_hours"`
}

type fileConfig struct {
	IngestPort                *string        `yaml:"ingest_port"`
	QueryPort                 *string        `yaml:"query_port"`
	PebblePath                *string        `yaml:"pebble_path"`
	LogsParquetPath           *string        `yaml:"logs_parquet_path"`
	LogsDiskLimitGB           *int64         `yaml:"logs_disk_limit_gb"`
	LogsBinCacheMB            *int64         `yaml:"logs_bin_cache_mb"`
	LogsHeavyReadSlots        *int           `yaml:"logs_heavy_read_slots"`
	SQLitePath                *string        `yaml:"sqlite_path"`
	MessageQueuePath          *string        `yaml:"message_queue_path"`
	ArtifactPath              *string        `yaml:"artifact_path"`
	IngestMaxWaiting          *int           `yaml:"ingest_max_waiting"`
	IngestIdleTimeoutSeconds  *int           `yaml:"ingest_idle_timeout_seconds"`
	IngestRefuseForwardedHTTP *bool          `yaml:"ingest_refuse_forwarded_http"`
	StorageTiers              *[]StorageTier `yaml:"storage_tiers"`
	ObjectStore               yaml.Node      `yaml:"object_store"`
	ClickHouse                yaml.Node      `yaml:"clickhouse"`
	CPUProfileDir             *string        `yaml:"cpu_profile_dir"`
	Debug                     *bool          `yaml:"debug"`

	LogsTextMatchBudgetMB yaml.Node `yaml:"logs_text_match_budget_mb"`

	DuckDBPath          *string `yaml:"duckdb_path"`
	LogsDuckDBPath      *string `yaml:"logs_duckdb_path"`
	ParquetStoragePath  *string `yaml:"parquet_storage_path"`
	DuckDBTempDirectory *string `yaml:"duckdb_temp_directory"`
	DuckDBMemoryLimit   *string `yaml:"duckdb_memory_limit"`
	DuckDBExtensionDir  *string `yaml:"duckdb_extension_directory"`

	// artifact_path's old name, which the v0.24.3 upgrade notes wrote. It
	// loads with a warning, and artifact_path wins when both are set.
	EvidencePath *string `yaml:"evidence_path"`
}

const duckDBDir = "../storage/duckdb/development"

func Load() *Config {
	configPath := "event_store.yml"
	if v := os.Getenv("EVENT_STORE_CONFIG"); v != "" {
		configPath = v
	}
	cfg, err := LoadFile(configPath)
	if err != nil {
		log.Fatalf("Failed to load %s: %v", configPath, err)
	}
	return cfg
}

func LoadFile(path string) (*Config, error) {
	cfg := Defaults()
	if err := applyFileConfig(cfg, path); err != nil {
		return nil, err
	}
	return cfg, nil
}

func Defaults() *Config {
	return &Config{
		Port:             "4000",
		QueryPort:        "4100",
		PebblePath:       "../storage/pebble/development/events",
		LogsDuckDBPath:   duckDBDir + "/logs.duckdb",
		LogsParquetPath:  duckDBDir + "/logs_parquet",
		SQLitePath:       "../storage/sqlite/development/solid_trace.sqlite3",
		MessageQueuePath: "../storage/sqlite/development/message_queue.sqlite3",
		// The name from before the rename of Evidence files, so that an
		// install that never set artifact_path keeps its files.
		ArtifactPath: "../storage/evidence/development",

		IngestMaxWaiting:   10000,
		IngestIdleTimeout:  DefaultIngestIdleTimeoutSeconds * time.Second,
		LogsBinCacheBytes:  DefaultLogsBinCacheMB << 20,
		LogsHeavyReadSlots: DefaultLogsHeavyReadSlots(runtime.NumCPU()),

		ClickHouse: ClickHouse{
			Address:   "127.0.0.1:4200",
			Database:  "solidtrace",
			User:      "solidtrace",
			Password:  os.Getenv("SOLIDTRACE_CLICKHOUSE_PASSWORD"),
			ConfigDir: "../storage/clickhouse/conf.d",
		},

		Debug: false,
	}
}

func applyFileConfig(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var config fileConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return err
	}
	if config.IngestPort != nil && *config.IngestPort != "" {
		cfg.Port = *config.IngestPort
	}
	if config.QueryPort != nil && *config.QueryPort != "" {
		cfg.QueryPort = *config.QueryPort
	}
	if config.PebblePath != nil && *config.PebblePath != "" {
		cfg.PebblePath = *config.PebblePath
	}
	duckDBReleasesLogs(cfg, &config)
	if config.LogsDiskLimitGB != nil {
		if *config.LogsDiskLimitGB <= 0 {
			return fmt.Errorf("logs_disk_limit_gb must be positive, got %d", *config.LogsDiskLimitGB)
		}
		cfg.LogsDiskLimitBytes = *config.LogsDiskLimitGB * 1_000_000_000
	}
	if config.LogsBinCacheMB != nil {
		if *config.LogsBinCacheMB < 0 {
			return fmt.Errorf("logs_bin_cache_mb can't be negative, got %d; 0 turns the bin cache off", *config.LogsBinCacheMB)
		}
		cfg.LogsBinCacheBytes = *config.LogsBinCacheMB << 20
	}
	if config.LogsTextMatchBudgetMB.Kind != 0 {
		cfg.Warnings = append(cfg.Warnings, "logs_text_match_budget_mb is ignored: the budget of a Query that matches text "+
			"is set on Console's Settings → Instance now, and applies with no restart. Remove it from the config")
	}
	if config.LogsHeavyReadSlots != nil {
		if *config.LogsHeavyReadSlots < 0 {
			return fmt.Errorf("logs_heavy_read_slots can't be negative, got %d; 0 caps no heavy read", *config.LogsHeavyReadSlots)
		}
		cfg.LogsHeavyReadSlots = *config.LogsHeavyReadSlots
	}
	if config.SQLitePath != nil && *config.SQLitePath != "" {
		cfg.SQLitePath = *config.SQLitePath
	}
	if config.MessageQueuePath != nil && *config.MessageQueuePath != "" {
		cfg.MessageQueuePath = *config.MessageQueuePath
	}
	if config.EvidencePath != nil {
		cfg.Warnings = append(cfg.Warnings, "evidence_path is the old name of artifact_path: rename it to artifact_path. "+
			"Until then EventStore uses it, unless artifact_path is also set")
		if *config.EvidencePath != "" {
			cfg.ArtifactPath = *config.EvidencePath
		}
	}
	if config.ArtifactPath != nil && *config.ArtifactPath != "" {
		cfg.ArtifactPath = *config.ArtifactPath
	}
	if config.IngestMaxWaiting != nil {
		if *config.IngestMaxWaiting <= 0 {
			return fmt.Errorf("ingest_max_waiting must be positive, got %d", *config.IngestMaxWaiting)
		}
		cfg.IngestMaxWaiting = *config.IngestMaxWaiting
	}
	if config.IngestIdleTimeoutSeconds != nil {
		if *config.IngestIdleTimeoutSeconds <= 0 {
			return fmt.Errorf("ingest_idle_timeout_seconds must be positive, got %d", *config.IngestIdleTimeoutSeconds)
		}
		cfg.IngestIdleTimeout = time.Duration(*config.IngestIdleTimeoutSeconds) * time.Second
	}
	if config.IngestRefuseForwardedHTTP != nil {
		cfg.IngestRefuseForwardedHTTP = *config.IngestRefuseForwardedHTTP
	}
	if config.StorageTiers != nil {
		cfg.StorageTiers = *config.StorageTiers
	}
	if config.ObjectStore.Kind != 0 {
		store, err := objectStore(&config.ObjectStore)
		if err != nil {
			return fmt.Errorf("object_store: %w", err)
		}
		cfg.ObjectStore = store
		if hasKey(&config.ObjectStore, "local_cache_hours") {
			cfg.Warnings = append(cfg.Warnings, "object_store.local_cache_hours is ignored: how long Logs stay on local disk "+
				"is set on Console's Settings → Instance now, and applies with no restart. Remove it from the config")
		}
	}
	if config.ClickHouse.Kind != 0 {
		if err := clickHouse(&cfg.ClickHouse, &config.ClickHouse); err != nil {
			return fmt.Errorf("clickhouse: %w", err)
		}
	}
	if config.CPUProfileDir != nil {
		cfg.CPUProfileDir = *config.CPUProfileDir
	}
	if config.Debug != nil {
		cfg.Debug = *config.Debug
	}

	return nil
}

func duckDBReleasesLogs(cfg *Config, file *fileConfig) {
	given := func(value *string) bool { return value != nil && *value != "" }
	dir := duckDBDir
	if given(file.DuckDBPath) {
		dir = filepath.Dir(*file.DuckDBPath)
	}
	cfg.LogsParquetPath = filepath.Join(dir, "logs_parquet")
	if given(file.LogsParquetPath) {
		cfg.LogsParquetPath = *file.LogsParquetPath
		if !given(file.DuckDBPath) {
			dir = filepath.Dir(cfg.LogsParquetPath)
		}
	}
	cfg.LogsDuckDBPath = filepath.Join(dir, "logs.duckdb")
	if given(file.LogsDuckDBPath) {
		cfg.LogsDuckDBPath = *file.LogsDuckDBPath
	}

	const locates = " is used only to find a DuckDB release's logs.duckdb, which EventStore won't start on until prepare-clickhouse has prepared it, and its Log files, which are read until Retention deletes them: Logs and Events are in ClickHouse now"
	const ignored = " is ignored: EventStore no longer uses DuckDB, and Logs and Events are in ClickHouse. Remove it from the config"
	for _, key := range []struct {
		name  string
		value *string
		why   string
	}{
		{"duckdb_path", file.DuckDBPath, locates},
		{"logs_duckdb_path", file.LogsDuckDBPath, locates},
		{"parquet_storage_path", file.ParquetStoragePath, ignored},
		{"duckdb_temp_directory", file.DuckDBTempDirectory, ignored},
		{"duckdb_memory_limit", file.DuckDBMemoryLimit, ignored},
		{"duckdb_extension_directory", file.DuckDBExtensionDir, ignored},
	} {
		if key.value != nil {
			cfg.Warnings = append(cfg.Warnings, key.name+key.why)
		}
	}
}

var plainName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func clickHouse(ch *ClickHouse, node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil
	}
	if err := onlyKnownKeys(node, clickHouseFile{}); err != nil {
		return err
	}
	var file clickHouseFile
	if err := node.Decode(&file); err != nil {
		return err
	}
	if file.Address != nil {
		ch.Address = *file.Address
	}
	if file.Database != nil {
		ch.Database = *file.Database
	}
	if file.User != nil {
		ch.User = *file.User
	}
	if file.ConfigDir != nil {
		ch.ConfigDir = *file.ConfigDir
	}
	if _, port, err := net.SplitHostPort(ch.Address); err != nil || port == "" {
		return fmt.Errorf("address must be a host and port, such as 127.0.0.1:4200, got %q", ch.Address)
	}
	if !plainName.MatchString(ch.Database) {
		return fmt.Errorf("database must be letters, digits and _, not starting with a digit, got %q", ch.Database)
	}
	if ch.User == "" {
		return fmt.Errorf("user can't be empty")
	}
	return nil
}

func objectStore(node *yaml.Node) (*ObjectStore, error) {
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil, fmt.Errorf("the block is empty; remove it to keep everything on local disk")
	}
	if err := onlyKnownKeys(node, objectStoreFile{}); err != nil {
		return nil, err
	}
	var file objectStoreFile
	if err := node.Decode(&file); err != nil {
		return nil, err
	}

	store := &ObjectStore{
		Kind:     file.Kind,
		Bucket:   file.Bucket,
		Prefix:   "solidtrace/",
		Region:   file.Region,
		Endpoint: strings.TrimSuffix(file.Endpoint, "/"),
		KeyID:    os.Getenv("SOLIDTRACE_OBJECT_STORE_KEY_ID"),
		Secret:   os.Getenv("SOLIDTRACE_OBJECT_STORE_SECRET"),
	}
	switch store.Kind {
	case ObjectStoreS3:
	case ObjectStoreGCS:
		if store.Endpoint == "" {
			store.Endpoint = GCSEndpoint
		}
		if store.Region == "" {
			store.Region = "auto"
		}
	default:
		return nil, fmt.Errorf("kind must be s3 or gcs, got %q", store.Kind)
	}
	if store.Bucket == "" {
		return nil, fmt.Errorf("bucket is required")
	}
	if strings.ContainsAny(store.Bucket, "/ ") {
		return nil, fmt.Errorf("bucket must be a bucket's name, with no / or spaces, got %q", store.Bucket)
	}
	if file.Prefix != nil {
		store.Prefix = strings.TrimLeft(*file.Prefix, "/")
		if store.Prefix != "" && !strings.HasSuffix(store.Prefix, "/") {
			store.Prefix += "/"
		}
	}
	if store.Endpoint != "" {
		u, err := url.Parse(store.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") {
			return nil, fmt.Errorf("endpoint must be a URL such as https://s3.example.com or http://127.0.0.1:9000, got %q", file.Endpoint)
		}
		if store.Region == "" {
			// MinIO and most S3-compatible stores accept any region.
			store.Region = "us-east-1"
		}
	}
	if store.Region == "" {
		return nil, fmt.Errorf("region is required for AWS S3, such as us-east-1")
	}
	if store.KeyID == "" || store.Secret == "" {
		return nil, fmt.Errorf("set the bucket's key in SOLIDTRACE_OBJECT_STORE_KEY_ID and SOLIDTRACE_OBJECT_STORE_SECRET")
	}
	return store, nil
}

func onlyKnownKeys(node *yaml.Node, fields any) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: must be a block of keys", node.Line)
	}
	known := map[string]bool{}
	t := reflect.TypeOf(fields)
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		known[name] = true
	}
	for i := 0; i < len(node.Content); i += 2 {
		if key := node.Content[i]; !known[key.Value] {
			return fmt.Errorf("line %d: field %s not found", key.Line, key.Value)
		}
	}
	return nil
}

func hasKey(node *yaml.Node, key string) bool {
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return true
		}
	}
	return false
}
