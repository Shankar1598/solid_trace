package handler_test

import (
	"os"
	"testing"

	"github.com/solidtrace/event_store/pkg/clickhousetest"
)

func TestMain(m *testing.M) {
	os.Exit(clickhousetest.Main(m))
}
