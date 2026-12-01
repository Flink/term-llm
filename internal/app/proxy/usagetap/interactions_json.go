package usagetap

import (
	"unicode/utf16"
	"unicode/utf8"
)

const (
	interactionJSONLimit  = 128 << 10
	interactionDepthLimit = 32
	// Even with every byte represented as a Unicode escape, a permitted
	// identity (128 ASCII bytes) fits here. Longer strings need only a length.
	interactionStringLimit  = 1024
	interactionElisionLimit = 1024
)

// interactionJSON holds a bounded JSON skeleton. Large string values are
// replaced with empty strings and tracked out of band by their exact offset.
// Keys cannot be elided. The consumer uses jsontext to validate the skeleton's
// structure and duplicate keys; this scanner validates all string bytes, even
// those dropped from the skeleton. Nothing aliases the forwarding buffer.
type interactionJSON struct {
	buf           []byte
	elided        map[int64]int64
	depth         int
	bad, inString bool
	afterElision  bool
	str           interactionJSONString
}

func (s *interactionJSON) feed(data []byte) {
	for i := 0; i < len(data) && !s.bad; {
		if s.inString && s.str.n == len(s.str.raw) && s.str.initial() {
			// Ordinary ASCII (notably base64) is overwhelmingly the common
			// case. Skip whole runs without retaining or copying their bytes.
			start := i
			for i < len(data) && data[i] >= 0x20 && data[i] < utf8.RuneSelf && data[i] != '"' && data[i] != '\\' {
				i++
			}
			s.str.length += int64(i - start)
			if i == len(data) {
				return
			}
		}
		b := data[i]
		i++
		if s.inString {
			s.stringByte(b)
		} else {
			s.jsonByte(b)
		}
	}
}

func (s *interactionJSON) add(data ...byte) {
	if len(data) > interactionJSONLimit-len(s.buf) {
		s.bad = true
		return
	}
	s.buf = append(s.buf, data...)
}

func (s *interactionJSON) jsonByte(b byte) {
	switch b {
	case ' ', '\t', '\r', '\n':
		// Keep a separator so invalid adjacent literals can never join into
		// valid JSON, but do not retain whole runs of whitespace.
		if len(s.buf) != 0 && s.buf[len(s.buf)-1] != ' ' {
			s.add(' ')
		}
		return
	case ':':
		if s.afterElision {
			s.bad = true
			return
		}
	case '{', '[':
		s.depth++
		if s.depth > interactionDepthLimit {
			s.bad = true
			return
		}
	case '}', ']':
		s.depth--
		if s.depth < 0 {
			s.bad = true
			return
		}
	case '"':
		s.inString = true
		s.str.n, s.str.length = 1, 0
		s.str.raw[0] = '"'
		s.afterElision = false
		return
	}
	s.afterElision = false
	s.add(b)
}

func (s *interactionJSON) stringByte(b byte) {
	if s.str.initial() && b == '"' {
		s.inString = false
		if s.str.n < len(s.str.raw) {
			s.add(s.str.raw[:s.str.n]...)
			s.add('"')
			return
		}
		if len(s.elided) == interactionElisionLimit {
			s.bad = true
			return
		}
		if s.elided == nil {
			s.elided = make(map[int64]int64)
		}
		s.elided[int64(len(s.buf))] = s.str.length
		s.afterElision = true
		s.add('"', '"')
		return
	}
	if s.str.n < len(s.str.raw) {
		s.str.raw[s.str.n] = b
		s.str.n++
	}
	s.bad = !s.str.consume(b)
}

type interactionJSONString struct {
	raw        [interactionStringLimit]byte
	n          int
	length     int64 // UTF-8 bytes after JSON unescaping
	utf        [utf8.UTFMax]byte
	utfN       int
	escaped    bool
	hexN       int
	code, high rune // current Unicode escape and any pending high surrogate
}

func (s *interactionJSONString) initial() bool {
	return s.utfN == 0 && !s.escaped && s.hexN == 0 && s.high == 0
}

func (s *interactionJSONString) consume(b byte) bool {
	switch {
	case s.utfN != 0 || b >= utf8.RuneSelf && s.initial():
		s.utf[s.utfN] = b
		s.utfN++
		if utf8.FullRune(s.utf[:s.utfN]) {
			_, n := utf8.DecodeRune(s.utf[:s.utfN])
			if n == 1 {
				return false
			}
			s.length += int64(n)
			s.utfN = 0
		}
	case s.hexN != 0:
		return s.hexByte(b)
	case s.escaped:
		s.escaped = false
		if b == 'u' {
			s.hexN, s.code = 4, 0
			return true
		}
		if s.high != 0 {
			return false
		}
		switch b {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			s.length++
		default:
			return false
		}
	case b == '\\':
		s.escaped = true
	case b < 0x20 || s.high != 0:
		return false
	default:
		s.length++
	}
	return true
}

func (s *interactionJSONString) hexByte(b byte) bool {
	s.code <<= 4
	switch {
	case '0' <= b && b <= '9':
		s.code += rune(b - '0')
	case 'a' <= b && b <= 'f':
		s.code += rune(b - 'a' + 10)
	case 'A' <= b && b <= 'F':
		s.code += rune(b - 'A' + 10)
	default:
		return false
	}
	s.hexN--
	if s.hexN != 0 {
		return true
	}
	switch {
	case s.high != 0:
		r := utf16.DecodeRune(s.high, s.code)
		if r == utf8.RuneError {
			return false
		}
		s.high = 0
		s.length += int64(utf8.RuneLen(r))
	case s.code >= 0xD800 && s.code <= 0xDBFF:
		s.high = s.code
	case utf16.IsSurrogate(s.code):
		return false
	default:
		s.length += int64(utf8.RuneLen(s.code))
	}
	return true
}
