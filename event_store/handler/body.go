package handler

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/gofiber/fiber/v2"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zlib"
	"github.com/klauspost/compress/zstd"
	"github.com/solidtrace/event_store/ingest"
)

const (
	eventBodyLimit   = 4 << 20
	logBodyLimit     = 10 << 20
	decodedBodyLimit = 50 << 20
)

var (
	errBodyTooLarge        = errors.New("request body too large")
	errUnsupportedEncoding = errors.New("unsupported Content-Encoding")
	errUndecodableBody     = errors.New("request body does not decode as its Content-Encoding")
)

// Fiber's c.Body() is not used: it inflates gzip, deflate and br with no cap
// and passes zstd through undecoded.
func requestBody(c *fiber.Ctx, limit int) (ingest.Body, error) {
	raw := c.Request().Body()
	if len(raw) > limit {
		return ingest.Body{}, errBodyTooLarge
	}
	coding, err := contentCoding(c.Get(fiber.HeaderContentEncoding))
	if err != nil {
		return ingest.Body{}, err
	}
	return ingest.EncodedBody(len(raw), func() ([]byte, error) { return decodeBody(raw, coding) }), nil
}

func decodeBody(raw []byte, coding string) ([]byte, error) {
	var decoder io.Reader
	switch coding {
	case "":
		return raw, nil
	case "gzip", "x-gzip":
		r, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, errUndecodableBody
		}
		decoder = r
	case "deflate":
		// HTTP's deflate is the zlib format (RFC 9110 section 8.4.1.2).
		r, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, errUndecodableBody
		}
		decoder = r
	case "br":
		decoder = brotli.NewReader(bytes.NewReader(raw))
	case "zstd":
		r, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(decodedBodyLimit))
		if err != nil {
			return nil, errUndecodableBody
		}
		defer r.Close()
		decoder = r
	}
	return readDecoded(decoder)
}

func contentCoding(header string) (string, error) {
	var coding string
	for _, name := range strings.Split(header, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		switch name {
		case "", "identity":
			continue
		case "gzip", "x-gzip", "deflate", "br", "zstd":
		default:
			return "", errUnsupportedEncoding
		}
		if coding != "" {
			return "", errUnsupportedEncoding
		}
		coding = name
	}
	return coding, nil
}

func readDecoded(decoder io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(decoder, decodedBodyLimit+1))
	switch {
	case errors.Is(err, zstd.ErrDecoderSizeExceeded):
		return nil, errBodyTooLarge
	case err != nil:
		return nil, errUndecodableBody
	case len(body) > decodedBodyLimit:
		return nil, errBodyTooLarge
	}
	return body, nil
}

func isBodyError(err error) bool {
	return errors.Is(err, errBodyTooLarge) || errors.Is(err, errUnsupportedEncoding) || errors.Is(err, errUndecodableBody)
}

func renderBodyError(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, errBodyTooLarge):
		return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{"error": "Request body too large"})
	case errors.Is(err, errUnsupportedEncoding):
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{"error": "Unsupported Content-Encoding"})
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Request body does not decode as its Content-Encoding"})
	}
}
