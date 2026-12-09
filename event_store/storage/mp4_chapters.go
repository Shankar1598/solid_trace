package storage

import (
	"encoding/binary"
	"strings"
)

// Chapter is one chapter marker of an MP4 Artifact: where it starts, in
// milliseconds from the start of the video, and its title.
type Chapter struct {
	StartMS int64  `json:"start_ms"`
	Title   string `json:"title"`
}

// MP4Chapters reads the chapter markers of an MP4 file from its Nero chpl
// box (moov/udta/chpl), which ffmpeg writes for each chapter. A file with
// no chpl box, or with one that it cannot read, has no chapters.
func MP4Chapters(data []byte) []Chapter {
	chpl, ok := mp4Box(data, "moov", "udta", "chpl")
	// version, flags, and one reserved word in version 1, then the count.
	if !ok || len(chpl) < 5 {
		return nil
	}
	at := 4
	if chpl[0] == 1 {
		at += 4
	}
	if at >= len(chpl) {
		return nil
	}
	count := int(chpl[at])
	at++
	chapters := make([]Chapter, 0, count)
	for range count {
		if at+9 > len(chpl) {
			return nil
		}
		// The start is in units of 100 ns.
		start := int64(binary.BigEndian.Uint64(chpl[at:])) / 10_000
		size := int(chpl[at+8])
		at += 9
		if at+size > len(chpl) || start < 0 {
			return nil
		}
		title := strings.TrimSpace(strings.ToValidUTF8(string(chpl[at:at+size]), "�"))
		at += size
		chapters = append(chapters, Chapter{StartMS: start, Title: title})
	}
	if len(chapters) == 0 {
		return nil
	}
	return chapters
}

// mp4Box finds the body of the box at the path of types, from the top of
// data.
func mp4Box(data []byte, path ...string) ([]byte, bool) {
	for len(path) > 0 {
		found := false
		for len(data) >= 8 {
			size, header := uint64(binary.BigEndian.Uint32(data)), uint64(8)
			switch size {
			case 0:
				size = uint64(len(data))
			case 1:
				if len(data) < 16 {
					return nil, false
				}
				size, header = binary.BigEndian.Uint64(data[8:]), 16
			}
			if size < header || size > uint64(len(data)) {
				return nil, false
			}
			if string(data[4:8]) == path[0] {
				data, path, found = data[header:size], path[1:], true
				break
			}
			data = data[size:]
		}
		if !found {
			return nil, false
		}
	}
	return data, true
}
