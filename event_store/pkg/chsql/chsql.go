package chsql

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

var escaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`, "`", "\\`", "\x00", `\0`)

func String(s string) string {
	return "'" + escaper.Replace(s) + "'"
}

func Identifier(name string) string {
	return "`" + escaper.Replace(name) + "`"
}

// ClickHouse 26.8.34 skips a boundary second when one
// is compared with a DateTime or an integer (ClickHouse #123999).
func Time(t time.Time) string {
	return "toDateTime64(" + String(TimeText(t)) + ", 6, 'UTC')"
}

func TimeText(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05.000000")
}

func UUID(id uuid.UUID) string {
	return "toUUID('" + id.String() + "')"
}

func UUIDOrder(x string) string {
	return "toUInt128(" + x + ")"
}
