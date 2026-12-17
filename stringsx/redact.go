package stringsx

import "strings"

// Redactor is a function which can redact the given string
type Redactor func(s string) string

// NewRedactor creates a new redaction function which replaces the given values
func NewRedactor(mask string, values ...string) Redactor {
	// convert list of redaction values to list of replacements with mask, skipping empty values which would match
	// between every character
	replacements := make([]string, 0, len(values)*2)
	for _, v := range values {
		if v != "" {
			replacements = append(replacements, v, mask)
		}
	}
	return strings.NewReplacer(replacements...).Replace
}
