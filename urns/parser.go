package urns

import (
	"fmt"
	"strings"
)

// Simple URN parser loosely based on RFC2141 (https://www.ietf.org/rfc/rfc2141.txt)

// each replacer makes a single pass, so an escaped % can't be unescaped again as the start of another sequence
var (
	// '/' isn't escaped as `%2F` until we fix our URNs with slashes
	escaper   = strings.NewReplacer(`#`, `%23`, `%`, `%25`, `?`, `%3F`)
	unescaper = strings.NewReplacer(`%23`, `#`, `%25`, `%`, `%3F`, `?`)
)

type parsedURN struct {
	scheme   string
	path     string
	query    string
	fragment string
}

func (u *parsedURN) String() string {
	s := escape(u.scheme) + ":" + escape(u.path)
	if u.query != "" {
		s += "?" + escape(u.query)
	}
	if u.fragment != "" {
		s += "#" + escape(u.fragment)
	}
	return s
}

const (
	stateScheme = iota
	statePath
	stateQuery
	stateFragment
)

func parseURN(urn string) (*parsedURN, error) {
	state := stateScheme

	var buffers [4]strings.Builder

	for _, c := range urn {
		switch {
		case c == ':' && state == stateScheme:
			state = statePath
			continue
		case c == '?':
			if state != statePath {
				return nil, fmt.Errorf("query component can only come after path component")
			}
			state = stateQuery
			continue
		case c == '#':
			if state != statePath && state != stateQuery {
				return nil, fmt.Errorf("fragment component can only come after path or query components")
			}
			state = stateFragment
			continue
		}

		buffers[state].WriteRune(c)
	}

	if buffers[stateScheme].Len() == 0 {
		return nil, fmt.Errorf("scheme cannot be empty")
	}
	if buffers[statePath].Len() == 0 {
		return nil, fmt.Errorf("path cannot be empty")
	}

	return &parsedURN{
		scheme:   unescape(buffers[stateScheme].String()),
		path:     unescape(buffers[statePath].String()),
		query:    unescape(buffers[stateQuery].String()),
		fragment: unescape(buffers[stateFragment].String()),
	}, nil
}

func escape(s string) string {
	return escaper.Replace(s)
}

func unescape(s string) string {
	return unescaper.Replace(s)
}
