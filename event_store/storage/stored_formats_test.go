package storage

import (
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/models"
	"github.com/vmihailenco/msgpack/v5"
)

var storedAt = time.Date(2026, 3, 4, 5, 6, 7, 800, time.UTC)

func assertStoredBytes(t *testing.T, what string, got []byte, wantHex string) {
	t.Helper()
	if hex.EncodeToString(got) != wantHex {
		t.Fatalf("the stored format of %s changed: Pebble keeps values that an older EventStore wrote, so keep the "+
			"msgpack tags and the flag values. To change the format on purpose, add a new format and read the old one.\n"+
			"got  %x\nwant %s", what, got, wantHex)
	}
}

func storedBytes(t *testing.T, wantHex string) []byte {
	t.Helper()
	b, err := hex.DecodeString(wantHex)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func assertDecoded(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the stored bytes of %s decode to\n%#v\nwant\n%#v", what, got, want)
	}
}

func TestALogBatchKeepsItsStoredFormat(t *testing.T) {
	logs := []models.Log{{
		ID: uuid.MustParse("0195a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"), Time: storedAt, Level: "error", Message: "boom",
		Service: "shop", Environment: "production", TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7",
		Attributes: models.Attributes{
			String: map[string]string{"user": "ada"}, Number: map[string]float64{"took": 1.5},
			Bool: map[string]bool{"cached": true}, JSON: map[string]string{"tags": `["a"]`},
		},
	}}
	const wantHex = "019189a26964c4100195a1b2c3d47e5f8a9b0c1d2e3f4a5ba174d7ff00000c8069a7bdbfa16ca56572726f72a16da4626f6f" +
		"6da173a473686f70a165aa70726f64756374696f6ea27469d920346266393266333537376233346461366133636539323964" +
		"3065306534373336a27369b030306630363761613062613930326237a16184a17381a475736572a3616461a16e81a4746f6f" +
		"6bcb3ff8000000000000a16281a6636163686564c3a16a81a474616773a55b2261225d"

	got, err := encodeLogBatch(logs)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredBytes(t, "a Log batch", got, wantHex)
	decoded, err := decodeLogBatch(storedBytes(t, wantHex))
	if err != nil {
		t.Fatal(err)
	}
	assertDecoded(t, "a Log batch", decoded, logs)
}

func TestATransactionKeepsItsStoredFormat(t *testing.T) {
	transactions := []models.Transaction{{SampleRate: 0.25, Payload: []byte(`{"type":"transaction"}`)}}
	const wantHex = "9182a172cb3fd0000000000000a170c4167b2274797065223a227472616e73616374696f6e227d"

	got, err := msgpack.Marshal(transactions)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredBytes(t, "a Transaction batch", got, wantHex)
	var decoded []models.Transaction
	if err := msgpack.Unmarshal(storedBytes(t, wantHex), &decoded); err != nil {
		t.Fatal(err)
	}
	assertDecoded(t, "a Transaction batch", decoded, transactions)
}

func TestAnAgentFileUnitAndItsAgentSessionKeepTheirStoredFormat(t *testing.T) {
	unit := AgentFileUnit{
		SessionID: uuid.MustParse("0195a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5c"), Path: "transcript.jsonl", Version: 2,
		Offset: 4096, ContentHash: "sha256:ab", Bytes: []byte("{}\n"), StoredAt: storedAt,
		Session: AgentSession{UserID: 7, Harness: "claude-code", Repository: "github.com/acme/shop", Folder: "web",
			RunID: "run1", Project: "shop", ParentSessionID: "0195a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5d",
			Flags: AgentFlagCut | AgentFlagTrimmed},
		Size: 40 << 20, Flags: AgentFlagCut,
	}
	const wantHex = "8aaa73657373696f6e5f6964c4100195a1b2c3d47e5f8a9b0c1d2e3f4a5ca470617468b07472616e7363726970742e6a736f" +
		"6e6ca776657273696f6ece00000002a66f6666736574cf0000000000001000ac636f6e74656e745f68617368a97368613235" +
		"363a6162a56279746573c4037b7d0aa973746f7265645f6174d7ff00000c8069a7bdbfa773657373696f6e88a7757365725f" +
		"6964d30000000000000007a76861726e657373ab636c617564652d636f6465aa7265706f7369746f7279b46769746875622e" +
		"636f6d2f61636d652f73686f70a6666f6c646572a3776562a672756e5f6964a472756e31a770726f6a656374a473686f70b1" +
		"706172656e745f73657373696f6e5f6964d92430313935613162322d633364342d376535662d386139622d30633164326533" +
		"6634613564a5666c616773cc03a473697a65cf0000000002800000a5666c616773cc01"

	got, err := msgpack.Marshal(unit)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredBytes(t, "an Agent file unit", got, wantHex)
	var decoded AgentFileUnit
	if err := msgpack.Unmarshal(storedBytes(t, wantHex), &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.StoredAt = decoded.StoredAt.UTC()
	assertDecoded(t, "an Agent file unit", decoded, unit)
}

func TestAnAgentFileStateKeepsItsStoredFormat(t *testing.T) {
	state := AgentFileState{Path: "transcript.jsonl", Version: 2, EndOffset: 4099, ContentHash: "sha256:ab",
		Batch: uuid.MustParse("0195a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5e")}
	const wantHex = "84a776657273696f6ece00000002aa656e645f6f6666736574cf0000000000001003ac636f6e74656e745f68617368a97368" +
		"613235363a6162a56261746368c4100195a1b2c3d47e5f8a9b0c1d2e3f4a5e"

	got, err := msgpack.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	assertStoredBytes(t, "an Agent file state", got, wantHex)
	var decoded AgentFileState
	if err := msgpack.Unmarshal(storedBytes(t, wantHex), &decoded); err != nil {
		t.Fatal(err)
	}
	state.Path = ""
	assertDecoded(t, "an Agent file state", decoded, state)
}
