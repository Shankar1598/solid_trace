package storage

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/pkg/logger"
)

const ClickHouseStoragePolicy = "solidtrace"

const ClickHouseBucketVolume = "bucket"

const clickHouseStorageFile = "solidtrace-storage.xml"

const clickHouseBucketCacheSize = "10Gi"

func ClickHouseStorageConfig(bucket *config.ObjectStore) []byte {
	type fromEnv struct {
		Var string `xml:"from_env,attr"`
	}
	type disk struct {
		Type     string   `xml:"type"`
		Endpoint string   `xml:"endpoint,omitempty"`
		Region   string   `xml:"region,omitempty"`
		KeyID    *fromEnv `xml:"access_key_id"`
		Secret   *fromEnv `xml:"secret_access_key"`
		// GCS's S3 API has no DeleteObjects.
		SupportBatchDelete *bool  `xml:"support_batch_delete"`
		Disk               string `xml:"disk,omitempty"`
		Path               string `xml:"path,omitempty"`
		MaxSize            string `xml:"max_size,omitempty"`
	}
	type volume struct {
		Disk     string `xml:"disk"`
		Priority int    `xml:"volume_priority"`
	}
	type disks struct {
		Bucket      disk `xml:"bucket"`
		BucketCache disk `xml:"bucket_cache"`
	}
	type root struct {
		XMLName xml.Name `xml:"clickhouse"`
		Disks   *disks   `xml:"storage_configuration>disks"`
		Volume  *volume  `xml:"storage_configuration>policies>solidtrace>volumes>bucket"`
		// The share of the local disk left free below which ClickHouse
		// moves the largest parts to the bucket, whatever their age.
		MoveFactor string `xml:"storage_configuration>policies>solidtrace>move_factor,omitempty"`
	}

	out := root{}
	if bucket != nil {
		s3 := disk{
			Type:     "s3",
			Endpoint: clickHouseBucketEndpoint(bucket),
			Region:   bucket.Region,
			KeyID:    &fromEnv{"SOLIDTRACE_OBJECT_STORE_KEY_ID"},
			Secret:   &fromEnv{"SOLIDTRACE_OBJECT_STORE_SECRET"},
		}
		if bucket.Kind == config.ObjectStoreGCS {
			no := false
			s3.SupportBatchDelete = &no
		}
		out.Disks = &disks{
			Bucket: s3,
			// The path is under ClickHouse's caches directory.
			BucketCache: disk{Type: "cache", Disk: "bucket", Path: "bucket/", MaxSize: clickHouseBucketCacheSize},
		}
		out.Volume = &volume{Disk: "bucket_cache", Priority: 2}
		out.MoveFactor = "0.1"
	}
	body, err := xml.MarshalIndent(out, "", "  ")
	if err != nil {
		panic(err)
	}
	return append([]byte("<!-- Written by EventStore from event_store.yml's object_store. -->\n"), append(body, '\n')...)
}

func clickHouseBucketEndpoint(bucket *config.ObjectStore) string {
	key := bucket.Prefix + "clickhouse/"
	if bucket.Endpoint == "" {
		return fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s", bucket.Bucket, bucket.Region, key)
	}
	return bucket.Endpoint + "/" + bucket.Bucket + "/" + key
}

// Written as ClickHouse writes it back in system.tables.
func bucketTTL(timeColumn string, localCacheHours int) string {
	return fmt.Sprintf("toDateTime(%s) + toIntervalHour(%d) TO VOLUME '%s'", timeColumn, localCacheHours, ClickHouseBucketVolume)
}

type localCache struct {
	mu    sync.Mutex
	set   int
	hours atomic.Int64
}

var countsTTLs = map[string]string{
	"log_ingest_counts": bucketTTL("second", CountsLocalDays*24),
	"log_source_counts": bucketTTL("day", CountsLocalDays*24),
}

// useBucket, at start, sets the TTL of each family's main table
// (dayFamilies) with no bucket: none, so parts stay on local disk. With a
// bucket it leaves each TTL as it is, for UseLocalCacheHours to set from
// Console's setting, and takes the hours the logs table's TTL has for
// LocalCacheHours until then.
func (ch *ClickHouse) useBucket(ctx context.Context, bucket *config.ObjectStore) error {
	ch.localCache.set = -1
	ch.localCache.hours.Store(DefaultLocalCacheHours)
	for _, table := range CountDays.Tables {
		ttl, ok := countsTTLs[table]
		if !ok {
			return fmt.Errorf("no TTL in countsTTLs for the %s table", table)
		}
		if bucket == nil {
			ttl = ""
		}
		if err := ch.setTTL(ctx, table, ttl); err != nil {
			return err
		}
	}
	if bucket == nil {
		for _, f := range dayFamilies {
			if err := ch.setTTL(ctx, f.Tables[0], ""); err != nil {
				return err
			}
		}
		return nil
	}
	have, err := ch.tableTTL(ctx, LogDays.Tables[0])
	if err != nil {
		return err
	}
	if m := ttlHours.FindStringSubmatch(have); m != nil {
		hours, _ := strconv.Atoi(m[1])
		ch.localCache.hours.Store(int64(hours))
	}
	return nil
}

var ttlHours = regexp.MustCompile(`toIntervalHour\((\d+)\)`)

func (ch *ClickHouse) LocalCacheHours() int {
	if !ch.bucket {
		return 0
	}
	return int(ch.localCache.hours.Load())
}

func (ch *ClickHouse) UseLocalCacheHours(ctx context.Context, hours int) error {
	if !ch.bucket {
		return nil
	}
	ch.localCache.mu.Lock()
	defer ch.localCache.mu.Unlock()
	if ch.localCache.set == hours {
		return nil
	}
	for _, f := range dayFamilies {
		if err := ch.setTTL(ctx, f.Tables[0], bucketTTL(f.TimeColumn, hours)); err != nil {
			return err
		}
	}
	ch.localCache.set = hours
	ch.localCache.hours.Store(int64(hours))
	return nil
}

func (ch *ClickHouse) tableTTL(ctx context.Context, table string) (string, error) {
	var engine string
	if err := ch.conn.QueryRow(ctx,
		"SELECT engine_full FROM system.tables WHERE database = currentDatabase() AND name = ?", table).Scan(&engine); err != nil {
		return "", fmt.Errorf("reading the %s table's TTL: %w", table, err)
	}
	var have string
	if _, rest, ok := strings.Cut(engine, " TTL "); ok {
		have, _, _ = strings.Cut(rest, " SETTINGS ")
	}
	return have, nil
}

// After an ALTER of the TTL, ClickHouse works out every part's move time
// again in the background, a mutation that reads each part's time column,
// from the bucket too, and that can take minutes.
func (ch *ClickHouse) setTTL(ctx context.Context, table, want string) error {
	have, err := ch.tableTTL(ctx, table)
	if err != nil {
		return err
	}
	if have == want {
		return nil
	}
	alter := fmt.Sprintf("ALTER TABLE %s MODIFY TTL %s", table, want)
	if want == "" {
		alter = fmt.Sprintf("ALTER TABLE %s REMOVE TTL", table)
	}
	// alter_sync 1, the default, would wait for the mutation.
	ctx = clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{"alter_sync": 0}))
	if err := ch.conn.Exec(ctx, alter); err != nil {
		return fmt.Errorf("setting when the %s table's parts move to the bucket: %w", table, err)
	}
	logger.L.Info("Set when a table's parts move to the bucket", "table", table, "was", have, "now", want)
	return nil
}

func (ch *ClickHouse) useStoragePolicy(ctx context.Context, dir string, bucket *config.ObjectStore) error {
	path := filepath.Join(dir, clickHouseStorageFile)
	want := ClickHouseStorageConfig(bucket)
	if have, err := os.ReadFile(path); err != nil || !bytes.Equal(have, want) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		tmp := filepath.Join(dir, "."+clickHouseStorageFile+".tmp")
		if err := os.WriteFile(tmp, want, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	}
	if bucket == nil {
		return nil
	}

	deadline := time.Now().Add(30 * time.Second)
	for {
		var volumes uint64
		err := ch.conn.QueryRow(ctx,
			"SELECT count() FROM system.storage_policies WHERE policy_name = ? AND volume_name = ?",
			ClickHouseStoragePolicy, ClickHouseBucketVolume).Scan(&volumes)
		if err != nil {
			return fmt.Errorf("reading ClickHouse's storage policies: %w", err)
		}
		if volumes == 1 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("ClickHouse's %s storage policy has no %s volume 30 s after %s was written: is config_dir ClickHouse's conf.d? ClickHouse's log says why it didn't load the bucket", ClickHouseStoragePolicy, ClickHouseBucketVolume, path)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
