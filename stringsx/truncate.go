package stringsx

import "unicode/utf8"

// Truncate truncates the given string to ensure it's less than limit characters
func Truncate(s string, limit int) string {
	return truncate(s, limit, "")
}

// TruncateEllipsis truncates the given string and adds ellipsis where the input is cut
func TruncateEllipsis(s string, limit int) string {
	return truncate(s, limit, "...")
}

func truncate(s string, limit int, ending string) string {
	limit = max(limit, 0)

	// avoid converting the whole string to runes as it may be far longer than the limit
	if len(s) <= limit || utf8.RuneCountInString(s) <= limit {
		return s
	}
	// not enough room to fit the ending, so just hard-truncate to the limit
	if limit <= len(ending) {
		ending = ""
	} else {
		limit -= len(ending)
	}

	// find the byte offset of the cut, then convert only what we keep
	cut := len(s)
	n := 0
	for i := range s {
		if n == limit {
			cut = i
			break
		}
		n++
	}
	return string([]rune(s[:cut])) + ending
}
