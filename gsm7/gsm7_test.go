package gsm7_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/nyaruka/gocommon/gsm7"

	"github.com/stretchr/testify/assert"
)

func TestEncodeDecode(t *testing.T) {
	tcs := []struct {
		encoded string
		decoded string
	}{
		{"basic", "basic"},
		{"\x00\x0Fspecial", "@åspecial"},
		{"\x1B\x28extended\x1B\x29", "{extended}"},
		{"\x20space", " space"},
	}
	for _, tc := range tcs {
		assert.Equal(t, tc.decoded, gsm7.Decode([]byte(tc.encoded)))
		assert.Equal(t, []byte(tc.encoded), gsm7.Encode(tc.decoded))
	}

	assert.Equal(t, "?invalid?", gsm7.Decode([]byte("\x1B\x50invalid\x1B\x50")))
	assert.Equal(t, "?toobig", gsm7.Decode([]byte("\x81toobig")))

	assert.Equal(t, []byte("hi!\x20\x3F"), gsm7.Encode("hi! ☺"))
}

// decoding a large payload must stay linear - a quadratic implementation would blow up on memory/time here
func TestDecodeLargeInput(t *testing.T) {
	input := bytes.Repeat([]byte{0x61}, 1<<20) // 1MB of 'a'

	done := make(chan string, 1)
	go func() { done <- gsm7.Decode(input) }()

	select {
	case out := <-done:
		assert.Equal(t, len(input), len(out))
		assert.Equal(t, strings.Repeat("a", len(input)), out)
	case <-time.After(5 * time.Second):
		t.Fatal("gsm7.Decode of 1MB did not complete within 5s - likely quadratic")
	}
}

func TestValid(t *testing.T) {
	tcs := []struct {
		str   string
		valid bool
	}{
		{" basic", true},
		{"@åspecial", true},
		{"{extended}", true},
		{"hi! ☺", false},
	}
	for _, tc := range tcs {
		assert.Equal(t, tc.valid, gsm7.IsValid(tc.str), tc.str)
	}
}

func TestSubstitutions(t *testing.T) {
	tcs := []struct {
		str string
		exp string
	}{
		{" basic", " basic"},
		{"êxtended", "extended"},
		{"“quoted”", `"quoted"`},
		{"\x09tab", " tab"},
	}
	for _, tc := range tcs {
		assert.Equal(t, tc.exp, gsm7.ReplaceSubstitutions(tc.str), tc.str)
	}
}

func TestSegments(t *testing.T) {
	// utility pads
	tenChars := "0123456789"
	unicodeTenChars := "☺123456789"
	extendedTenChars := "[123456789"
	fiftyChars := tenChars + tenChars + tenChars + tenChars + tenChars
	hundredChars := fiftyChars + fiftyChars
	unicode := "☺"

	tcs := []struct {
		Text     string
		Segments int
	}{
		{"", 1},
		{strings.Repeat(" ", 160), 1},
		{strings.Repeat(" ", 161), 2},
		{strings.Repeat("\f", 80), 1},
		{strings.Repeat("\f", 81), 2},
		{"hello", 1},
		{"“word”", 1},
		{hundredChars + fiftyChars + tenChars, 1},
		{hundredChars + fiftyChars + tenChars + "Z", 2},
		{hundredChars + fiftyChars + extendedTenChars, 2},
		{hundredChars + hundredChars + hundredChars + "123456", 2},
		{hundredChars + hundredChars + hundredChars + "1234567", 3},
		{fiftyChars + "zZ" + unicode, 1},
		{fiftyChars + tenChars + unicodeTenChars, 1},
		{fiftyChars + tenChars + unicodeTenChars + "z", 2},
		{strings.Repeat("a", 152) + "{" + strings.Repeat("a", 152), 3}, // { can't be split so starts segment 2
		{strings.Repeat("😀", 35), 1},                                   // 70 UTF-16 units
		{strings.Repeat("😀", 36), 2},                                   // 72 UTF-16 units
		{"a" + strings.Repeat("😀", 35), 2},                             // 71 UTF-16 units
		{strings.Repeat("a", 66) + strings.Repeat("😀", 34), 3},         // pair at boundary goes to next segment
	}

	for _, tc := range tcs {
		assert.Equal(t, tc.Segments, gsm7.Segments(tc.Text), "unexpected num of segments for: %s", tc.Text)
	}
}
