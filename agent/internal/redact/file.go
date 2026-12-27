package redact

import "unicode/utf8"

// ApplyFile redacts one whole ClusterMAX file (TS §3.8): invalid UTF-8
// replaced, the job's patterns applied in list order, the cut-off
// private-key rule, then a cut at a UTF-8 boundary to limit bytes. It
// reports whether the file was cut. When the markers would grow the file by
// more than GrowthLimit, the whole file becomes one Marker (fail closed).
//
// It works inside data's own array, up to its capacity, and the result may
// alias it: a second copy of a 64 MiB file does not fit the agent's memory
// limit. With GrowthLimit bytes of spare capacity only a file with much
// invalid UTF-8 needs another buffer.
func (s *Set) ApplyFile(data []byte, limit int) ([]byte, bool) {
	b := validUTF8(data)
	room := len(b) + GrowthLimit
	for _, re := range s.res {
		found := re.FindAllIndex(b, -1)
		size, most := len(b), len(b)
		for _, m := range found {
			size += len(marker) - (m[1] - m[0])
			most = max(most, size)
		}
		if most > room {
			return []byte(Marker), false
		}
		if len(found) == 0 {
			continue
		}
		dst, src := shift(b, most-len(b))
		at := 0
		for _, m := range found {
			dst = append(dst, src[at:m[0]]...)
			dst = append(dst, marker...)
			at = m[1]
		}
		b = append(dst, src[at:]...)
	}
	if start := cutStart(b); start >= 0 {
		b = append(b[:start], marker...) // shorter than the BEGIN line it replaces
	}
	if len(b) <= limit {
		return b, false
	}
	n := limit
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return b[:n], true
}

// shift prepares rewriting b from left to right when the output is never more
// than grow bytes ahead of the input read so far: it moves b's content grow
// bytes to the right in its own array and returns the empty output at the
// front and the moved input. Without the capacity the output is a new buffer.
func shift(b []byte, grow int) (dst, src []byte) {
	if cap(b)-len(b) < grow {
		return make([]byte, 0, len(b)+grow), b
	}
	whole := b[:len(b)+grow]
	copy(whole[grow:], b)
	return whole[:0], whole[grow:]
}

// validUTF8 is bytes.ToValidUTF8 with the replacement character, in place
// when b has the capacity.
func validUTF8(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	grow, most := 0, 0
	for i := 0; i < len(b); {
		n, bad := span(b[i:])
		if bad {
			grow += len(replacement) - n
			most = max(most, grow)
		}
		i += n
	}
	dst, src := shift(b, most)
	for len(src) > 0 {
		n, bad := span(src)
		if bad {
			dst = append(dst, replacement...)
		} else {
			dst = append(dst, src[:n]...)
		}
		src = src[n:]
	}
	return dst
}

// span is the length of the valid character, or of the run of invalid bytes,
// that b starts with.
func span(b []byte) (n int, bad bool) {
	for n < len(b) {
		r, size := utf8.DecodeRune(b[n:])
		if r != utf8.RuneError || size != 1 {
			if n == 0 {
				return size, false
			}
			break
		}
		n++
	}
	return n, true
}
