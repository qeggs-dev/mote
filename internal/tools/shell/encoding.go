package shell

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// DefaultEncoding is the canonical output encoding used when the optional
// encoding argument is omitted.
const DefaultEncoding = "utf-8"

// outputEncoding is one supported text encoding for captured stdout/stderr.
// Name is the canonical model-visible name; PSEncoding is a Windows
// PowerShell 5.1 (.NET Framework) expression that creates a System.Text.Encoding
// instance without a byte-order mark where the encoding allows suppressing it;
// decode converts captured child-process bytes into UTF-8.
type outputEncoding struct {
	Name       string
	PSEncoding string
	decode     func([]byte) []byte
}

type outputEncodingEntry struct {
	encoding *outputEncoding
	aliases  []string
}

// outputEncodings lists every accepted encoding. Names are normalized by
// lowercasing, trimming whitespace and removing '-', '_' and spaces before
// lookup, so UTF-8, utf8, utf_8 and UTF 8 all resolve to utf-8. gb2312 is an
// alias for GBK (a GB2312 superset, Code Page 936). UTF-16/UTF-32 names without
// an explicit endianness use little-endian by default, but a leading BOM always
// wins when decoding.
var outputEncodings = []outputEncodingEntry{
	{encoding: &outputEncoding{Name: "utf-8", PSEncoding: "[System.Text.UTF8Encoding]::new($false)", decode: decodeUTF8}, aliases: []string{"utf8"}},
	{encoding: &outputEncoding{Name: "utf-16le", PSEncoding: "[System.Text.UnicodeEncoding]::new($false, $false)", decode: func(b []byte) []byte { return decodeUTF16(b, false) }}, aliases: []string{"utf16le", "utf16", "unicode", "ucs2", "ucs2le"}},
	{encoding: &outputEncoding{Name: "utf-16be", PSEncoding: "[System.Text.UnicodeEncoding]::new($true, $false)", decode: func(b []byte) []byte { return decodeUTF16(b, true) }}, aliases: []string{"utf16be", "ucs2be"}},
	{encoding: &outputEncoding{Name: "utf-32le", PSEncoding: "[System.Text.UTF32Encoding]::new($false, $false)", decode: func(b []byte) []byte { return decodeUTF32(b, false) }}, aliases: []string{"utf32le", "utf32", "ucs4", "ucs4le"}},
	{encoding: &outputEncoding{Name: "utf-32be", PSEncoding: "[System.Text.UTF32Encoding]::new($true, $false)", decode: func(b []byte) []byte { return decodeUTF32(b, true) }}, aliases: []string{"utf32be", "ucs4be"}},
	{encoding: &outputEncoding{Name: "us-ascii", PSEncoding: "[System.Text.ASCIIEncoding]::new()", decode: decodeASCII}, aliases: []string{"ascii", "usascii", "cp20127", "20127"}},
	{encoding: &outputEncoding{Name: "iso-8859-1", PSEncoding: "[System.Text.Encoding]::GetEncoding(28591)", decode: decodeLatin1}, aliases: []string{"iso88591", "latin1", "latin", "cp28591", "28591"}},
	{encoding: &outputEncoding{Name: "iso-8859-2", PSEncoding: "[System.Text.Encoding]::GetEncoding(28592)", decode: decodeWith(charmap.ISO8859_2)}, aliases: []string{"iso88592", "latin2", "cp28592", "28592"}},
	{encoding: &outputEncoding{Name: "iso-8859-15", PSEncoding: "[System.Text.Encoding]::GetEncoding(28605)", decode: decodeWith(charmap.ISO8859_15)}, aliases: []string{"iso885915", "latin9", "cp28605", "28605"}},
	{encoding: &outputEncoding{Name: "windows-1250", PSEncoding: "[System.Text.Encoding]::GetEncoding(1250)", decode: decodeWith(charmap.Windows1250)}, aliases: []string{"windows1250", "cp1250", "1250"}},
	{encoding: &outputEncoding{Name: "windows-1251", PSEncoding: "[System.Text.Encoding]::GetEncoding(1251)", decode: decodeWith(charmap.Windows1251)}, aliases: []string{"windows1251", "cp1251", "1251"}},
	{encoding: &outputEncoding{Name: "windows-1252", PSEncoding: "[System.Text.Encoding]::GetEncoding(1252)", decode: decodeWith(charmap.Windows1252)}, aliases: []string{"windows1252", "cp1252", "1252"}},
	{encoding: &outputEncoding{Name: "windows-1253", PSEncoding: "[System.Text.Encoding]::GetEncoding(1253)", decode: decodeWith(charmap.Windows1253)}, aliases: []string{"windows1253", "cp1253", "1253"}},
	{encoding: &outputEncoding{Name: "windows-1254", PSEncoding: "[System.Text.Encoding]::GetEncoding(1254)", decode: decodeWith(charmap.Windows1254)}, aliases: []string{"windows1254", "cp1254", "1254"}},
	{encoding: &outputEncoding{Name: "windows-1255", PSEncoding: "[System.Text.Encoding]::GetEncoding(1255)", decode: decodeWith(charmap.Windows1255)}, aliases: []string{"windows1255", "cp1255", "1255"}},
	{encoding: &outputEncoding{Name: "windows-1256", PSEncoding: "[System.Text.Encoding]::GetEncoding(1256)", decode: decodeWith(charmap.Windows1256)}, aliases: []string{"windows1256", "cp1256", "1256"}},
	{encoding: &outputEncoding{Name: "windows-1257", PSEncoding: "[System.Text.Encoding]::GetEncoding(1257)", decode: decodeWith(charmap.Windows1257)}, aliases: []string{"windows1257", "cp1257", "1257"}},
	{encoding: &outputEncoding{Name: "windows-1258", PSEncoding: "[System.Text.Encoding]::GetEncoding(1258)", decode: decodeWith(charmap.Windows1258)}, aliases: []string{"windows1258", "cp1258", "1258"}},
	{encoding: &outputEncoding{Name: "koi8-r", PSEncoding: "[System.Text.Encoding]::GetEncoding(20866)", decode: decodeWith(charmap.KOI8R)}, aliases: []string{"koi8r", "cp20866", "20866"}},
	{encoding: &outputEncoding{Name: "gbk", PSEncoding: "[System.Text.Encoding]::GetEncoding(936)", decode: decodeWith(simplifiedchinese.GBK)}, aliases: []string{"gb2312", "cp936", "936", "ms936"}},
	{encoding: &outputEncoding{Name: "gb18030", PSEncoding: "[System.Text.Encoding]::GetEncoding(54936)", decode: decodeWith(simplifiedchinese.GB18030)}, aliases: []string{"cp54936", "54936"}},
	{encoding: &outputEncoding{Name: "big5", PSEncoding: "[System.Text.Encoding]::GetEncoding(950)", decode: decodeWith(traditionalchinese.Big5)}, aliases: []string{"cp950", "950", "ms950"}},
	{encoding: &outputEncoding{Name: "shift_jis", PSEncoding: "[System.Text.Encoding]::GetEncoding(932)", decode: decodeWith(japanese.ShiftJIS)}, aliases: []string{"shiftjis", "sjis", "cp932", "932", "ms932", "windows31j"}},
	{encoding: &outputEncoding{Name: "euc-jp", PSEncoding: "[System.Text.Encoding]::GetEncoding(51932)", decode: decodeWith(japanese.EUCJP)}, aliases: []string{"eucjp", "cp51932", "51932"}},
	{encoding: &outputEncoding{Name: "euc-kr", PSEncoding: "[System.Text.Encoding]::GetEncoding(949)", decode: decodeWith(korean.EUCKR)}, aliases: []string{"euckr", "cp949", "949", "cp51949", "51949"}},
}

var outputEncodingLookup = func() map[string]*outputEncoding {
	m := make(map[string]*outputEncoding)
	for i := range outputEncodings {
		e := &outputEncodings[i]
		m[normalizeEncodingName(e.encoding.Name)] = e.encoding
		for _, a := range e.aliases {
			m[normalizeEncodingName(a)] = e.encoding
		}
	}
	return m
}()

func normalizeEncodingName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch r {
		case '-', '_', ' ', '\t', '\r', '\n':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// supportedEncodingNames returns the canonical encoding names in table order.
func supportedEncodingNames() []string {
	names := make([]string, 0, len(outputEncodings))
	for i := range outputEncodings {
		names = append(names, outputEncodings[i].encoding.Name)
	}
	return names
}

// lookupOutputEncoding resolves the optional encoding argument. An empty
// string selects the utf-8 default. Case, dashes, underscores and spaces are
// ignored while matching names and aliases. Unsupported names return a clear
// error before any command/process is started.
func lookupOutputEncoding(name string) (*outputEncoding, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return outputEncodingLookup[normalizeEncodingName(DefaultEncoding)], nil
	}
	if enc, ok := outputEncodingLookup[normalizeEncodingName(trimmed)]; ok {
		return enc, nil
	}
	return nil, fmt.Errorf("unsupported encoding %q; supported encodings: %s", trimmed, strings.Join(supportedEncodingNames(), ", "))
}

// defaultOutputEncoding returns the utf-8 entry; the table is static and
// always contains it.
func defaultOutputEncoding() *outputEncoding {
	return outputEncodingLookup[normalizeEncodingName(DefaultEncoding)]
}

// decodeCaptured converts raw captured stdout/stderr bytes into UTF-8 text
// using enc. The utf-8 decoder is the identity, so default POSIX output is
// unchanged byte for byte. Invalid sequences in multi-byte legacy encodings
// are replaced with U+FFFD rather than failing the whole shell call.
func decodeCaptured(raw []byte, enc *outputEncoding) []byte {
	if len(raw) == 0 {
		return raw
	}
	if enc == nil || enc.decode == nil {
		return raw
	}
	out := enc.decode(raw)
	if out == nil {
		return []byte{}
	}
	return out
}

func decodeUTF8(b []byte) []byte { return b }

func decodeASCII(b []byte) []byte {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c < 0x80 {
			sb.WriteByte(c)
		} else {
			sb.WriteRune(utf8.RuneError)
		}
	}
	return []byte(sb.String())
}

// decodeLatin1 maps every ISO-8859-1 byte to the code point with the same value.
func decodeLatin1(b []byte) []byte {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return []byte(sb.String())
}

// decodeUTF16 decodes UTF-16 into UTF-8. A leading BOM selects the byte order;
// otherwise bigEndian is used. A trailing odd byte is ignored because the
// 4 MiB capture limit may cut a code unit in half.
func decodeUTF16(b []byte, bigEndian bool) []byte {
	if len(b) >= 2 {
		switch {
		case b[0] == 0xFE && b[1] == 0xFF:
			bigEndian = true
			b = b[2:]
		case b[0] == 0xFF && b[1] == 0xFE:
			bigEndian = false
			b = b[2:]
		}
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if bigEndian {
			u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
	}
	if len(b)%2 != 0 {
		// The capture limit can cut a code unit in half; surface a replacement
		// rune rather than silently dropping the trailing byte.
		u = append(u, 0xFFFD)
	}
	return []byte(string(utf16.Decode(u)))
}

// decodeUTF32 decodes UTF-32 into UTF-8, honouring a leading BOM when present.
func decodeUTF32(b []byte, bigEndian bool) []byte {
	if len(b) >= 4 {
		switch {
		case b[0] == 0x00 && b[1] == 0x00 && b[2] == 0xFE && b[3] == 0xFF:
			bigEndian = true
			b = b[4:]
		case b[0] == 0xFF && b[1] == 0xFE && b[2] == 0x00 && b[3] == 0x00:
			bigEndian = false
			b = b[4:]
		}
	}
	var sb strings.Builder
	for i := 0; i+3 < len(b); i += 4 {
		var v uint32
		if bigEndian {
			v = uint32(b[i])<<24 | uint32(b[i+1])<<16 | uint32(b[i+2])<<8 | uint32(b[i+3])
		} else {
			v = uint32(b[i]) | uint32(b[i+1])<<8 | uint32(b[i+2])<<16 | uint32(b[i+3])<<24
		}
		if v > utf8.MaxRune || (v >= 0xD800 && v <= 0xDFFF) {
			sb.WriteRune(utf8.RuneError)
			continue
		}
		sb.WriteRune(rune(v))
	}
	if len(b)%4 != 0 {
		sb.WriteRune(utf8.RuneError)
	}
	return []byte(sb.String())
}

func decodeWith(enc encoding.Encoding) func([]byte) []byte {
	return func(b []byte) []byte {
		out, _, err := transform.Bytes(enc.NewDecoder(), b)
		if err != nil {
			return bytes.ToValidUTF8(out, []byte("\uFFFD"))
		}
		return out
	}
}

// utf8Prefix returns data truncated to at most limit bytes without splitting a
// UTF-8 rune. Preview truncation is therefore always valid UTF-8.
func utf8Prefix(data []byte, limit int) []byte {
	if limit <= 0 || len(data) <= limit {
		return data
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(data[cut]) {
		cut--
	}
	return data[:cut]
}
