package gsm7

import (
	"bytes"
	"strings"
	"unicode/utf16"
)

// base gsm7 characters in our normal table
var baseGSM7 = map[rune]byte{
	'@':  0x00,
	'£':  0x01,
	'$':  0x02,
	'¥':  0x03,
	'è':  0x04,
	'é':  0x05,
	'ù':  0x06,
	'ì':  0x07,
	'ò':  0x08,
	'Ç':  0x09,
	'\n': 0x0A,
	'Ø':  0x0B,
	'ø':  0x0C,
	'\r': 0x0D,
	'Å':  0x0E,
	'å':  0x0F,
	'Δ':  0x10,
	'_':  0x11,
	'Φ':  0x12,
	'Γ':  0x13,
	'Λ':  0x14,
	'Ω':  0x15,
	'Π':  0x16,
	'Ψ':  0x17,
	'Σ':  0x18,
	'Θ':  0x19,
	'Ξ':  0x1A,
	// 'ESC':      0x1B, // Escape control
	'Æ':  0x1C,
	'æ':  0x1D,
	'ß':  0x1E,
	'É':  0x1F,
	' ':  0x20,
	'!':  0x21,
	'"':  0x22,
	'#':  0x23,
	'¤':  0x24,
	'%':  0x25,
	'&':  0x26,
	'\'': 0x27,
	'(':  0x28,
	')':  0x29,
	'*':  0x2A,
	'+':  0x2B,
	',':  0x2C,
	'-':  0x2D,
	'.':  0x2E,
	'/':  0x2F,
	'0':  0x30,
	'1':  0x31,
	'2':  0x32,
	'3':  0x33,
	'4':  0x34,
	'5':  0x35,
	'6':  0x36,
	'7':  0x37,
	'8':  0x38,
	'9':  0x39,
	':':  0x3A,
	';':  0x3B,
	'<':  0x3C,
	'=':  0x3D,
	'>':  0x3E,
	'?':  0x3F,
	'¡':  0x40,
	'A':  0x41,
	'B':  0x42,
	'C':  0x43,
	'D':  0x44,
	'E':  0x45,
	'F':  0x46,
	'G':  0x47,
	'H':  0x48,
	'I':  0x49,
	'J':  0x4A,
	'K':  0x4B,
	'L':  0x4C,
	'M':  0x4D,
	'N':  0x4E,
	'O':  0x4F,
	'P':  0x50,
	'Q':  0x51,
	'R':  0x52,
	'S':  0x53,
	'T':  0x54,
	'U':  0x55,
	'V':  0x56,
	'W':  0x57,
	'X':  0x58,
	'Y':  0x59,
	'Z':  0x5A,
	'Ä':  0x5B,
	'Ö':  0x5C,
	'Ñ':  0x5D,
	'Ü':  0x5E,
	'§':  0x5F,
	'¿':  0x60,
	'a':  0x61,
	'b':  0x62,
	'c':  0x63,
	'd':  0x64,
	'e':  0x65,
	'f':  0x66,
	'g':  0x67,
	'h':  0x68,
	'i':  0x69,
	'j':  0x6A,
	'k':  0x6B,
	'l':  0x6C,
	'm':  0x6D,
	'n':  0x6E,
	'o':  0x6F,
	'p':  0x70,
	'q':  0x71,
	'r':  0x72,
	's':  0x73,
	't':  0x74,
	'u':  0x75,
	'v':  0x76,
	'w':  0x77,
	'x':  0x78,
	'y':  0x79,
	'z':  0x7A,
	'ä':  0x7B,
	'ö':  0x7C,
	'ñ':  0x7D,
	'ü':  0x7E,
	'à':  0x7F,
}

// extended gsm7 characters, these my be preceded by our escape
var extendedGSM7 = map[rune]byte{
	'\f': 0x0A,
	'^':  0x14,
	'{':  0x28,
	'}':  0x29,
	'\\': 0x2F,
	'[':  0x3C,
	'~':  0x3D,
	']':  0x3E,
	'|':  0x40,
	'€':  0x65,
}

// Characters we replace in GSM7 with versions that can actually be encoded
var gsm7Replacements = map[rune]rune{
	'á': 'a',
	'ê': 'e',
	'ã': 'a',
	'â': 'a',
	'ç': 'c',
	'í': 'i',
	'î': 'i',
	'ú': 'u',
	'û': 'u',
	'õ': 'o',
	'ô': 'o',
	'ó': 'o',

	'Á': 'A',
	'Â': 'A',
	'Ã': 'A',
	'À': 'A',
	'Ç': 'C',
	'È': 'E',
	'Ê': 'E',
	'Í': 'I',
	'Î': 'I',
	'Ì': 'I',
	'Ó': 'O',
	'Ô': 'O',
	'Ò': 'O',
	'Õ': 'O',
	'Ú': 'U',
	'Ù': 'U',
	'Û': 'U',

	// shit Word likes replacing automatically
	'’':    '\'',
	'‘':    '\'',
	'“':    '"',
	'”':    '"',
	'–':    '-',
	'\xa0': ' ',
	'\x09': ' ',
}

// esc is our escape byte for the extended charset
const esc byte = 0x1B

// unknown is the rune we replace invalid characters with
const unknown byte = '?'

// max GSM7 value
const max byte = 0x7F

// our reverse mapping from GSM7 byte to rune
var gsm7ToBase = make(map[byte]rune)
var gsm7ToExtended = make(map[byte]rune)

// we create our reverse mappings in our init
func init() {
	for r, b := range baseGSM7 {
		gsm7ToBase[b] = r
	}

	for r, b := range extendedGSM7 {
		gsm7ToExtended[b] = r
	}
}

// IsValid returns whether the passed in string is made up of entirely GSM7 characters
func IsValid(text string) bool {
	for _, r := range text {
		if _, ok := baseGSM7[r]; ok {
			continue
		}
		if _, ok := extendedGSM7[r]; !ok {
			return false
		}
	}
	return true
}

// ReplaceSubstitutions replaces all the non-GSM7 characters that have valid substitutions
// with their GSM7 versions
func ReplaceSubstitutions(text string) string {
	return strings.Map(func(r rune) rune {
		if replacement, ok := gsm7Replacements[r]; ok {
			return replacement
		}
		return r
	}, text)
}

// Encode encodes the given UTF-8 text into a string composed of GSM7 bytes. Each 7 bit
// GSM7 char is encoded in a single byte
func Encode(str string) []byte {
	buffer := bytes.Buffer{}
	buffer.Grow(len(str))
	for _, r := range str {
		i, found := baseGSM7[r]

		// valid GSM7 base set, output it plainly
		if found {
			buffer.WriteByte(i)
			continue
		}

		// extended character, output escape then our index
		i, found = extendedGSM7[r]
		if found {
			buffer.WriteByte(esc)
			buffer.WriteByte(i)
			continue
		}

		// hrmm, this isn't valid GSM7, output ?
		buffer.WriteByte(unknown)
	}
	return buffer.Bytes()
}

// Decode decodes the passed in bytes as GSM7 encodings. Each byte is expected to
// be a single 7 bit GSM7 character.
func Decode(gsm7 []byte) string {
	var escaped bool
	var found bool
	var r rune

	// each byte decodes to at most one rune, so len(gsm7) is a safe upper bound to preallocate
	var sb strings.Builder
	sb.Grow(len(gsm7))

	for _, b := range gsm7 {
		if b > max {
			r = '?'
		} else if escaped {
			r, found = gsm7ToExtended[b]
			if !found {
				r = '?'
			}
			escaped = false
		} else if b == esc {
			escaped = true
			continue
		} else {
			r = gsm7ToBase[b]
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// Segments calculates the number of SMS segments it will take to send the passed in text.
// This automatically figures out if the text is GSM7 or UCS2 and then calculates how many segments it
// will break up into.
//
// UCS2 messages can be 70 characters per segnment max, if more, each segment is 67
// GSM7 messages can be 160 characters per segmend max, if more, each segment is 153
//
// TODO: likely some optimizations could be made here by comparing ranges instead of map lookups
func Segments(text string) int {
	// are we ucs2?
	isGSM7 := IsValid(text)

	single, multi := 70, 67
	if isGSM7 {
		single, multi = 160, 153
	}

	// count the total size, and the segments as if we're multipart - we can't do simple division because a two unit
	// char (extended GSM7 or UTF-16 surrogate pair) can't be split, so one landing on a boundary starts a new segment
	total, size, segments := 0, 0, 1
	for _, c := range text {
		n := 1
		if isGSM7 {
			if _, isExtended := extendedGSM7[c]; isExtended {
				n = 2
			}
		} else {
			n = utf16.RuneLen(c)
		}
		total += n
		size += n

		if size > multi {
			size = n
			segments++
		}
	}

	if total <= single {
		return 1
	}
	return segments
}
