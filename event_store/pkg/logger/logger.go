package logger

import (
	"os"
	"time"

	"github.com/zerodha/logf"
)

var L logf.Logger

func Init() {
	L = New(os.Stderr)
}

func New(out *os.File) logf.Logger {
	opts := logf.Opts{
		Writer:          out,
		EnableColor:     isTerminal(out),
		EnableCaller:    true,
		TimestampFormat: time.RFC3339Nano,
	}
	if os.Getenv("DEBUG") == "true" {
		opts.Level = logf.DebugLevel
	} else {
		opts.Level = logf.InfoLevel
	}
	return logf.New(opts)
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
