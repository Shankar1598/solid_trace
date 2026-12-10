package msgpacker

import (
	"bytes"
	"fmt"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/vmihailenco/msgpack/v5"
)

const (
	DefaultThreshold = 10 * 1024

	markerRaw  byte = 0
	markerZstd byte = 1
)

type CompressionMode int

const (
	ModeRaw CompressionMode = iota
	ModeZstd
)

var (
	ErrEmptyData = fmt.Errorf("msgpacker: empty data")
	ErrUnknown   = fmt.Errorf("msgpacker: unknown marker")
)

type Options struct {
	Threshold int

	ZstdLevel zstd.EncoderLevel
}

type Packer struct {
	mode      CompressionMode
	threshold int
	zstdEnc   *zstd.Encoder
	zstdDec   *zstd.Decoder
	pool      sync.Pool
}

func New(mode CompressionMode, opts ...Options) *Packer {
	config := Options{
		Threshold: DefaultThreshold,
		ZstdLevel: zstd.SpeedDefault,
	}

	if len(opts) > 0 {
		userOpts := opts[0]
		if userOpts.Threshold != 0 {
			config.Threshold = userOpts.Threshold
		}
		if userOpts.ZstdLevel != 0 {
			config.ZstdLevel = userOpts.ZstdLevel
		}
	}

	p := &Packer{
		mode:      mode,
		threshold: config.Threshold,
		pool: sync.Pool{
			New: func() interface{} {
				return bytes.NewBuffer(make([]byte, 0, 4096))
			},
		},
	}

	var err error
	p.zstdEnc, err = zstd.NewWriter(nil, zstd.WithEncoderLevel(config.ZstdLevel))
	if err != nil {
		panic(fmt.Sprintf("msgpacker: zstd init failed: %v", err))
	}
	p.zstdDec, err = zstd.NewReader(nil)
	if err != nil {
		panic(fmt.Sprintf("msgpacker: zstd init failed: %v", err))
	}

	return p
}

func (p *Packer) Pack(v interface{}) ([]byte, error) {
	buf := p.pool.Get().(*bytes.Buffer)
	defer func() {
		if buf.Cap() < 10*1024*1024 {
			buf.Reset()
			p.pool.Put(buf)
		}
	}()
	buf.Reset()

	enc := msgpack.NewEncoder(buf)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("msgpack encode: %w", err)
	}

	rawBytes := buf.Bytes()

	if p.mode == ModeRaw || len(rawBytes) < p.threshold {
		result := make([]byte, 1+len(rawBytes))
		result[0] = markerRaw
		copy(result[1:], rawBytes)
		return result, nil
	}

	result := make([]byte, 1, 1+len(rawBytes))
	result[0] = markerZstd
	return p.zstdEnc.EncodeAll(rawBytes, result), nil
}

func (p *Packer) Unpack(data []byte, v interface{}) error {
	if len(data) == 0 {
		return ErrEmptyData
	}

	marker := data[0]
	payload := data[1:]

	switch marker {
	case markerRaw:
		return msgpack.Unmarshal(payload, v)
	case markerZstd:
		uncompressed, err := p.zstdDec.DecodeAll(payload, nil)
		if err != nil {
			return fmt.Errorf("zstd decompress: %w", err)
		}
		return msgpack.Unmarshal(uncompressed, v)
	default:
		return ErrUnknown
	}
}
