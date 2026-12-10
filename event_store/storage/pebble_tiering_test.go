package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/solidtrace/event_store/config"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/pkg/logger"
)

func TestPebbleTieringLocal(t *testing.T) {
	ctx := context.Background()
	logger.Init()

	tmpDir := t.TempDir()
	hotDir := filepath.Join(tmpDir, "hot")
	coldDir := filepath.Join(tmpDir, "cold")
	if err := os.MkdirAll(coldDir, 0755); err != nil {
		t.Fatalf("failed to create cold dir: %v", err)
	}

	cfg := &config.Config{
		PebblePath: hotDir,
		StorageTiers: []config.StorageTier{
			{
				Kind:    "local",
				Locator: "local-cold",
				Bucket:  coldDir,
				Level:   1,
			},
		},
	}

	writer, err := NewPebbleWriter(cfg)
	if err != nil {
		t.Fatalf("failed to create PebbleWriter: %v", err)
	}
	defer writer.Close()

	event := models.Event{
		RawJSON: []byte(`{"message": "hello local tiering"}`),
	}

	err = writer.WriteEvent(&event)
	if err != nil {
		t.Fatalf("failed to write event: %v", err)
	}

	if err := writer.db.Flush(); err != nil {
		t.Fatalf("failed to flush: %v", err)
	}

	if err := writer.db.Compact(ctx, []byte{0x00}, []byte{0xff}, false); err != nil {
		t.Fatalf("failed to compact: %v", err)
	}

	data, err := writer.GetEvent(KeyForEvent(event.ProjectID, event.EventUUID))
	if err != nil {
		t.Fatalf("failed to get event: %v", err)
	}
	if string(data) != string(event.RawJSON) {
		t.Errorf("expected %s, got %s", string(event.RawJSON), string(data))
	}

	files, err := os.ReadDir(coldDir)
	if err != nil {
		t.Fatalf("failed to read cold dir: %v", err)
	}

	foundSST := false
	for _, f := range files {
		if filepath.Ext(f.Name()) == ".sst" {
			foundSST = true
			break
		}
	}
	if !foundSST {
		t.Error("expected SSTable files in cold (HDD) directory, but found none")
	}
}
