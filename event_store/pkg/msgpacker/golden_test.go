package msgpacker

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

type issueMessage struct {
	IssueIDs []int64 `msgpack:"issue_ids"`
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPackWritesTheFormatThatConsoleReads(t *testing.T) {
	want := readFixture(t, "issue_ids.raw.msgpack")
	got, err := New(ModeRaw).Pack(map[string]any{"issue_ids": []int64{1, 300, 70000}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Pack's bytes changed. Console's MessagePacker::WithCompression (console/lib/message_packer.rb) "+
			"reads them, and console/test/lib/message_packer_test.rb checks the same fixture.\ngot  %x\nwant %x", got, want)
	}
}

func TestUnpackReadsTheSharedFixtures(t *testing.T) {
	for _, name := range []string{"issue_ids.raw.msgpack", "issue_ids.zstd.msgpack"} {
		var got issueMessage
		if err := New(ModeRaw).Unpack(readFixture(t, name), &got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(got.IssueIDs, []int64{1, 300, 70000}) {
			t.Fatalf("%s decodes to %v", name, got.IssueIDs)
		}
	}
}
