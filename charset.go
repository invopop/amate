package merino

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// decodeHTML returns the document as UTF-8, decoded by its own encoding
// the way HTML's sniffing says: a byte-order mark, else a meta charset
// in the first 1024 bytes, else UTF-8 when the bytes are valid UTF-8 and
// windows-1252 otherwise. The single-byte encodings and UTF-16 are
// decoded; the legacy multi-byte ones (Shift_JIS, GBK, Big5, EUC-KR)
// would add 0.8 MB of tables to the binary for documents gobl.html never
// produces, so their labels are unknown and such a document falls to
// the sniffing (it should be UTF-8 instead).
func decodeHTML(src []byte) []byte {
	if bytes.HasPrefix(src, []byte("\xEF\xBB\xBF")) {
		return src[3:]
	}
	enc := sniffCharset(src)
	if enc == encoding.Nop {
		return src
	}
	out, err := enc.NewDecoder().Bytes(src)
	if err != nil {
		return src
	}
	return out
}

// sniffCharset picks the document's encoding; encoding.Nop is UTF-8.
func sniffCharset(src []byte) encoding.Encoding {
	switch {
	case bytes.HasPrefix(src, []byte("\xFE\xFF")):
		return unicode.UTF16(unicode.BigEndian, unicode.UseBOM)
	case bytes.HasPrefix(src, []byte("\xFF\xFE")):
		return unicode.UTF16(unicode.LittleEndian, unicode.UseBOM)
	}
	if enc := metaCharset(src[:min(len(src), 1024)]); enc != nil {
		return enc
	}
	if utf8.Valid(src) {
		return encoding.Nop
	}
	return charmap.Windows1252
}

// metaCharset finds the first <meta charset> or <meta http-equiv=
// "content-type" content="...; charset=..."> naming a known encoding in
// the document's head bytes.
func metaCharset(head []byte) encoding.Encoding {
	z := html.NewTokenizer(bytes.NewReader(head))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return nil
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		if string(name) != "meta" {
			continue
		}
		var label, content string
		pragma := false
		for hasAttr {
			var k, v []byte
			k, v, hasAttr = z.TagAttr()
			switch string(k) {
			case "charset":
				if label == "" {
					label = string(v)
				}
			case "http-equiv":
				pragma = pragma || strings.EqualFold(string(v), "content-type")
			case "content":
				if content == "" {
					content = string(v)
				}
			}
		}
		if label == "" && pragma {
			label = charsetParam(content)
		}
		if enc := lookupCharset(label); enc != nil {
			return enc
		}
	}
}

// charsetParam extracts the charset of a content-type value as the HTML
// "algorithm for extracting a character encoding from a meta element"
// does: the first "charset" followed by "=" and a quoted or bare value.
func charsetParam(content string) string {
	s := strings.ToLower(content)
	for s != "" {
		i := strings.Index(s, "charset")
		if i < 0 {
			return ""
		}
		s = strings.TrimLeft(s[i+len("charset"):], " \t\n\f\r")
		if !strings.HasPrefix(s, "=") {
			continue
		}
		s = strings.TrimLeft(s[1:], " \t\n\f\r")
		if s == "" {
			return ""
		}
		if q := s[0]; q == '"' || q == '\'' {
			end := strings.IndexByte(s[1:], q)
			if end < 0 {
				return ""
			}
			return s[1 : 1+end]
		}
		end := strings.IndexAny(s, "; \t\n\f\r")
		if end < 0 {
			end = len(s)
		}
		return s[:end]
	}
	return ""
}

// charsetLabels lists the encodings decoded, under the labels the
// WHATWG Encoding standard gives them (with its aliases, such as
// latin1 meaning windows-1252); encoding.Nop stands for UTF-8, which a
// meta "utf-16" also means.
var charsetLabels = []struct {
	enc    encoding.Encoding
	labels string
}{
	{encoding.Nop, "utf-8 utf8 unicode-1-1-utf-8 unicode11utf8 unicode20utf8 x-unicode20utf8 utf-16 utf-16le utf-16be"},
	{charmap.Windows1252, "windows-1252 cp1252 x-cp1252 iso-8859-1 iso8859-1 iso_8859-1 iso-ir-100 latin1 l1 cp819 ibm819 ascii us-ascii ansi_x3.4-1968"},
	{charmap.ISO8859_2, "iso-8859-2 iso8859-2 iso_8859-2 latin2 l2"},
	{charmap.ISO8859_3, "iso-8859-3 iso8859-3 iso_8859-3 latin3 l3"},
	{charmap.ISO8859_4, "iso-8859-4 iso8859-4 iso_8859-4 latin4 l4"},
	{charmap.ISO8859_5, "iso-8859-5 iso8859-5 iso_8859-5 cyrillic"},
	{charmap.ISO8859_6, "iso-8859-6 iso8859-6 iso_8859-6 arabic"},
	{charmap.ISO8859_7, "iso-8859-7 iso8859-7 iso_8859-7 greek greek8"},
	{charmap.ISO8859_8, "iso-8859-8 iso8859-8 iso_8859-8 hebrew visual"},
	{charmap.ISO8859_8I, "iso-8859-8-i logical"},
	{charmap.Windows1254, "windows-1254 cp1254 x-cp1254 iso-8859-9 iso8859-9 iso_8859-9 latin5 l5"},
	{charmap.ISO8859_10, "iso-8859-10 iso8859-10 iso_8859-10 latin6 l6"},
	{charmap.Windows874, "windows-874 iso-8859-11 iso8859-11 iso_8859-11 tis-620 dos-874"},
	{charmap.ISO8859_13, "iso-8859-13 iso8859-13 iso_8859-13"},
	{charmap.ISO8859_14, "iso-8859-14 iso8859-14 iso_8859-14"},
	{charmap.ISO8859_15, "iso-8859-15 iso8859-15 iso_8859-15 latin9 l9"},
	{charmap.ISO8859_16, "iso-8859-16"},
	{charmap.Windows1250, "windows-1250 cp1250 x-cp1250"},
	{charmap.Windows1251, "windows-1251 cp1251 x-cp1251"},
	{charmap.Windows1253, "windows-1253 cp1253 x-cp1253"},
	{charmap.Windows1255, "windows-1255 cp1255 x-cp1255"},
	{charmap.Windows1256, "windows-1256 cp1256 x-cp1256"},
	{charmap.Windows1257, "windows-1257 cp1257 x-cp1257"},
	{charmap.Windows1258, "windows-1258 cp1258 x-cp1258"},
	{charmap.KOI8R, "koi8-r koi8 koi koi8_r cskoi8r"},
	{charmap.KOI8U, "koi8-u koi8-ru"},
	{charmap.Macintosh, "macintosh mac x-mac-roman csmacintosh"},
	{charmap.MacintoshCyrillic, "x-mac-cyrillic x-mac-ukrainian"},
	{charmap.CodePage866, "ibm866 866 cp866 csibm866"},
}

var charsetByLabel = func() map[string]encoding.Encoding {
	m := map[string]encoding.Encoding{}
	for _, c := range charsetLabels {
		for _, l := range strings.Fields(c.labels) {
			m[l] = c.enc
		}
	}
	return m
}()

// lookupCharset resolves an encoding label, or nil for an unknown one.
func lookupCharset(label string) encoding.Encoding {
	return charsetByLabel[strings.ToLower(strings.Trim(label, " \t\n\f\r"))]
}
