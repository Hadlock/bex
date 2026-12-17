package main

import (
	"strings"
	"time"
	"unicode/utf8"
)

const maxCapturePayload = 960 << 10

type captureBlob struct {
	id      uint64
	text    string
	expires time.Time
}

// Cut on a rune boundary using the size Go's JSON encoder will emit for the
// string contents. Control sequences and HTML escapes count toward the budget.
func captureChunk(text string, budget int) string {
	remaining := budget
	for index, r := range text {
		cost := utf8.RuneLen(r)
		switch r {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			cost = 2
		case '<', '>', '&', '\u2028', '\u2029':
			cost = 6
		default:
			if r < 0x20 {
				cost = 6
			}
		}
		if remaining < cost {
			return text[:index]
		}
		remaining -= cost
	}
	return text
}

func (t *terminal) capture(maxBytes int) (object, object) {
	if maxBytes < 0 {
		return nil, failure(400, "bad_request", "max_bytes must be nonnegative")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	text := strings.ToValidUTF8(string(t.history), "\ufffd")
	if maxBytes == 0 {
		if len(captureChunk(text, maxCapturePayload)) != len(text) {
			return nil, failure(413, "too_large", "capture exceeds one reply; set max_bytes")
		}
		return object{"content": text}, nil
	}
	chunk := captureChunk(text, min(maxBytes, maxCapturePayload))
	result := object{"content": chunk, "total": len(text), "eof": len(chunk) == len(text)}
	if len(chunk) < len(text) {
		now := time.Now()
		t.pruneCaptures(now)
		// Retained copies share the terminal's bounded scrollback budget.
		if len(t.captures) >= 4 {
			t.captures = t.captures[1:]
		}
		t.captureID++
		t.captures = append(t.captures, captureBlob{t.captureID, text, now.Add(5 * time.Minute)})
		result["id"] = t.captureID
	}
	return result, nil
}

func (t *terminal) pruneCaptures(now time.Time) {
	i := 0
	for i < len(t.captures) && !now.Before(t.captures[i].expires) {
		t.captures[i] = captureBlob{}
		i++
	}
	t.captures = t.captures[i:]
}

func (t *terminal) readCapture(id uint64, offset, maxBytes int) (object, object) {
	if offset < 0 || maxBytes < 0 {
		return nil, failure(400, "bad_request", "offset and max_bytes must be nonnegative")
	}
	if maxBytes == 0 {
		maxBytes = 48 << 10
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneCaptures(time.Now())
	for i := len(t.captures) - 1; i >= 0; i-- {
		blob := t.captures[i]
		if id != 0 && blob.id != id {
			continue
		}
		if offset > len(blob.text) || (offset < len(blob.text) && !utf8.RuneStart(blob.text[offset])) {
			return nil, failure(400, "bad_request", "invalid capture offset")
		}
		chunk := captureChunk(blob.text[offset:], min(maxBytes, maxCapturePayload))
		if chunk == "" && offset < len(blob.text) {
			return nil, failure(400, "bad_request", "max_bytes is too small for the next character")
		}
		return object{"id": blob.id, "data": chunk, "total": len(blob.text), "eof": offset+len(chunk) == len(blob.text)}, nil
	}
	return nil, failure(404, "not_found", "capture result not found")
}
