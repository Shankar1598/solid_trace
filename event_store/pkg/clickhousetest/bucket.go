package clickhousetest

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/solidtrace/event_store/config"
)

const BucketPolicy = "solidtrace_test_bucket"

const bucketPolicyFile = "solidtrace-test-bucket.xml"

func Bucket(t testing.TB) *config.ObjectStore {
	t.Helper()
	bucket := s3StandIn(t)
	dir, err := devConfDir()
	if err != nil {
		t.Fatalf("Finding the dev ClickHouse's conf.d: %v", err)
	}
	path := filepath.Join(dir, bucketPolicyFile)
	want := bucketPolicyConfig(bucket)
	if have, err := os.ReadFile(path); err != nil || !bytes.Equal(have, want) {
		if err := os.WriteFile(path, want, 0o600); err != nil {
			t.Fatalf("Writing the bucket's storage policy: %v", err)
		}
	}
	if err := waitForBucketPolicy(); err != nil {
		t.Fatalf("%v (is %s the dev ClickHouse's conf.d? its log says why it didn't load %s)", err, dir, bucketPolicyFile)
	}
	return bucket
}

func S3StandIn(t testing.TB) *config.ObjectStore {
	t.Helper()
	return s3StandIn(t)
}

func UserFiles(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("SOLIDTRACE_TEST_CLICKHOUSE_USER_FILES")
	if dir == "" {
		devDir, err := devDir()
		if err != nil {
			t.Skipf("can't find the dev ClickHouse's user files: %v", err)
		}
		dir = filepath.Join(filepath.Dir(devDir), "duckdb", "development", "logs_parquet")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("the dev ClickHouse's user files aren't on this machine: %v", err)
	}
	return dir
}

func s3StandIn(t testing.TB) *config.ObjectStore {
	t.Helper()
	bucket := &config.ObjectStore{
		Kind:     config.ObjectStoreS3,
		Bucket:   os.Getenv("SOLIDTRACE_TEST_S3_BUCKET"),
		Region:   "us-east-1",
		Endpoint: os.Getenv("SOLIDTRACE_TEST_S3_ENDPOINT"),
		KeyID:    os.Getenv("SOLIDTRACE_OBJECT_STORE_KEY_ID"),
		Secret:   os.Getenv("SOLIDTRACE_OBJECT_STORE_SECRET"),
	}
	if bucket.Bucket == "" {
		bucket.Bucket = "solidtrace-test"
	}
	if bucket.Endpoint != "" {
		return bucket
	}
	bucket.Endpoint = devMinIOEndpoint
	bucket.KeyID = "solidtrace"
	bucket.Secret = "solidtrace-dev"
	if !reachable(devMinIOEndpoint + "/minio/health/live") {
		t.Skip("no S3 stand-in: set SOLIDTRACE_TEST_S3_ENDPOINT, or run the dev MinIO (bin/clickhouse-dev)")
	}
	return bucket
}

const devMinIOEndpoint = "http://127.0.0.1:9000"

func reachable(url string) bool {
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func devConfDir() (string, error) {
	if dir := os.Getenv("SOLIDTRACE_TEST_CLICKHOUSE_CONF_D"); dir != "" {
		return dir, nil
	}
	dir, err := devDir()
	return filepath.Join(dir, "conf.d"), err
}

func DataDir(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("SOLIDTRACE_TEST_CLICKHOUSE_DATA")
	if dir == "" {
		devDir, err := devDir()
		if err != nil {
			t.Skipf("can't find the dev ClickHouse's data: %v", err)
		}
		dir = filepath.Join(devDir, "data")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("the dev ClickHouse's data isn't on this machine: %v", err)
	}
	return dir
}

func devDir() (string, error) {
	_, self, _, _ := runtime.Caller(0)
	checkout := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(self))))
	out, err := exec.Command("git", "-C", checkout, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return "", err
	}
	main := filepath.Dir(strings.TrimSpace(string(out)))
	return filepath.Join(main, "storage", "clickhouse"), nil
}

func bucketPolicyConfig(bucket *config.ObjectStore) []byte {
	text := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	return fmt.Appendf(nil, `<!-- Written by EventStore's tests (pkg/clickhousetest): a storage policy with a bucket on the S3 stand-in. -->
<clickhouse>
  <storage_configuration>
    <disks>
      <%[1]s>
        <type>s3</type>
        <endpoint>%[2]s</endpoint>
        <region>%[3]s</region>
        <access_key_id>%[4]s</access_key_id>
        <secret_access_key>%[5]s</secret_access_key>
      </%[1]s>
      <%[1]s_cache>
        <type>cache</type>
        <disk>%[1]s</disk>
        <path>%[1]s/</path>
        <max_size>1Gi</max_size>
      </%[1]s_cache>
    </disks>
    <policies>
      <%[1]s>
        <volumes>
          <local>
            <disk>default</disk>
            <volume_priority>1</volume_priority>
          </local>
          <bucket>
            <disk>%[1]s_cache</disk>
            <volume_priority>2</volume_priority>
          </bucket>
        </volumes>
        <move_factor>0</move_factor>
      </%[1]s>
    </policies>
  </storage_configuration>
</clickhouse>
`, BucketPolicy, text(bucket.Endpoint+"/"+bucket.Bucket+"/clickhouse-test/"), text(bucket.Region), text(bucket.KeyID), text(bucket.Secret))
}

func waitForBucketPolicy() error {
	conn, err := clickhouse.Open(&clickhouse.Options{
		Addr:        []string{devAddress},
		Auth:        clickhouse.Auth{Username: devUser, Password: os.Getenv("SOLIDTRACE_CLICKHOUSE_PASSWORD")},
		DialTimeout: 5 * time.Second,
	})
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for {
		var volumes uint64
		if err := conn.QueryRow(ctx, "SELECT count() FROM system.storage_policies WHERE policy_name = ? AND volume_name = 'bucket'",
			BucketPolicy).Scan(&volumes); err != nil {
			return fmt.Errorf("reading the dev ClickHouse's storage policies: %w", err)
		}
		if volumes == 1 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the dev ClickHouse has no %s storage policy 30 s after %s was written", BucketPolicy, bucketPolicyFile)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
