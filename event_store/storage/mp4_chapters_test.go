package storage

import (
	"context"
	"database/sql"
	"encoding/binary"
	"reflect"
	"testing"
)

func box(kind string, body ...[]byte) []byte {
	var all []byte
	for _, b := range body {
		all = append(all, b...)
	}
	head := binary.BigEndian.AppendUint32(nil, uint32(8+len(all)))
	return append(append(head, kind...), all...)
}

// chplBody is a version 1 chpl box body, as ffmpeg writes it.
func chplBody(chapters ...Chapter) []byte {
	b := []byte{1, 0, 0, 0, 0, 0, 0, 0, byte(len(chapters))}
	for _, c := range chapters {
		b = binary.BigEndian.AppendUint64(b, uint64(c.StartMS*10_000))
		b = append(append(b, byte(len(c.Title))), c.Title...)
	}
	return b
}

func TestMP4ChaptersReadsTheChplBox(t *testing.T) {
	want := []Chapter{{0, "Intro"}, {21_000, "The new columns"}, {53_666, "Table request"}}
	file := append(box("ftyp", []byte("isom\x00\x00\x02\x00isom")),
		append(box("mdat", make([]byte, 64)),
			box("moov", box("mvhd", make([]byte, 100)), box("udta", box("meta", make([]byte, 20)), box("chpl", chplBody(want...))))...)...)
	if got := MP4Chapters(file); !reflect.DeepEqual(got, want) {
		t.Errorf("expected %v, got %v", want, got)
	}
}

func TestMP4ChaptersOfAFileWithNone(t *testing.T) {
	broken := chplBody(Chapter{0, "Intro"})
	for name, file := range map[string][]byte{
		"no udta":     append(box("ftyp", []byte("isom")), box("moov", box("mvhd", make([]byte, 100)))...),
		"no chapters": box("moov", box("udta", box("chpl", chplBody()))),
		"cut title":   box("moov", box("udta", box("chpl", broken[:len(broken)-2]))),
		"bad size":    append(box("ftyp", []byte("isom")), 0, 0, 0xff, 0xff, 'm', 'o', 'o', 'v'),
		"not MP4":     []byte("# A Markdown file"),
	} {
		if got := MP4Chapters(file); got != nil {
			t.Errorf("%s: expected no chapters, got %v", name, got)
		}
	}
}

// chapteredMP4 is an MP4 file with the chapters Intro at 0 s and Tables at
// 21 s.
func chapteredMP4() []byte {
	return append(box("ftyp", []byte("isom\x00\x00\x02\x00isom")),
		box("moov", box("udta", box("chpl", chplBody(Chapter{0, "Intro"}, Chapter{21_000, "Tables"}))))...)
}

const chapteredMP4Chapters = `[{"start_ms":0,"title":"Intro"},{"start_ms":21000,"title":"Tables"}]`

func storedChapters(t *testing.T, files *Artifacts, file Artifact) sql.NullString {
	t.Helper()
	var chapters sql.NullString
	if err := files.db.QueryRow("SELECT chapters FROM artifacts WHERE id = ?", file.ID.String()).Scan(&chapters); err != nil {
		t.Fatal(err)
	}
	return chapters
}

func TestAnMP4UploadKeepsItsChaptersInItsRow(t *testing.T) {
	files := newTestArtifacts(t, newMemoryStore(), t.TempDir())
	for data, want := range map[string]any{
		string(chapteredMP4()): chapteredMP4Chapters,
		string(append(box("ftyp", []byte("isom\x00\x00\x02\x00isom")), box("moov")...)): nil,
	} {
		file, _, err := files.Add(context.Background(), artifactUpload([]byte(data)))
		if err != nil {
			t.Fatal(err)
		}
		if got := storedChapters(t, files, file); (want == nil && got.Valid) || (want != nil && got.String != want) {
			t.Errorf("expected chapters %v, got %v", want, got)
		}
	}
}
