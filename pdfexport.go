// Rigo — Markdown → PDF export.
//
// A self-contained PDF writer built on the PDF "standard 14" fonts
// (Helvetica family + Courier). No font program is embedded — every viewer
// ships a substitute — so no third-party bytes enter the binary and the
// licensing files (THIRD-PARTY.md, packaging/copyright) stay untouched.
// Text is encoded as WinAnsi (single-byte, covers the Italian accented
// alphabet); runes outside that range (emoji, CJK, ...) are dropped rather
// than mangled into "?".
//
// The supported Markdown subset mirrors what the editor produces through its
// toolbar and welcome document: ATX headings, paragraphs, bullet/ordered/task
// lists (with nesting), block quotes, fenced code, horizontal rules, tables,
// and inline bold/italic/code/link. Layout is left-aligned A4 with page
// numbers on multi-page documents.

package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ------------------------------------------------------------- Page geometry

const (
	pdfPageW  = 595.28 // A4 width, PDF points
	pdfPageH  = 841.89 // A4 height, PDF points
	pdfMargin = 64.0
	pdfBodyW  = pdfPageW - 2*pdfMargin

	pdfBodySize = 11.0
	pdfBodyLead = 16.0
	pdfCodeSize = 9.5
	pdfCodeLead = 14.0
	pdfBaseline = 3.5 // distance from the line-box bottom to the text baseline

	pdfQuoteIndent = 22.0
	pdfListIndent  = 18.0
)

// Font resource names used inside the page content streams.
const (
	fontHelvetica = "F1" // Helvetica
	fontBold      = "F2" // Helvetica-Bold
	fontItalic    = "F3" // Helvetica-Oblique
	fontCourier   = "F4" // Courier
)

var pdfFontOrder = []string{fontHelvetica, fontBold, fontItalic, fontCourier}

var pdfFontBase = map[string]string{
	fontHelvetica: "Helvetica",
	fontBold:      "Helvetica-Bold",
	fontItalic:    "Helvetica-Oblique",
	fontCourier:   "Courier",
}

var (
	pdfBlack = [3]float64{0, 0, 0}
	pdfInk   = [3]float64{0.12, 0.12, 0.12}
	pdfGray  = [3]float64{0.40, 0.40, 0.40}
	pdfLink  = [3]float64{0.05, 0.30, 0.65}
)

// ------------------------------------------------------------- Width metrics
//
// Glyph advance widths (1/1000 em) from the standard Helvetica metrics.
// Bold uses its own table where it differs; unmapped bytes fall back to a
// sane default instead of failing the export. Courier is 600 throughout.

var helveticaWidths = map[byte]int{
	' ': 278, '!': 278, '"': 355, '#': 556, '$': 556, '%': 889, '&': 667, '\'': 191,
	'(': 333, ')': 333, '*': 389, '+': 584, ',': 278, '-': 333, '.': 278, '/': 278,
	'0': 556, '1': 556, '2': 556, '3': 556, '4': 556, '5': 556, '6': 556, '7': 556,
	'8': 556, '9': 556, ':': 278, ';': 278, '<': 584, '=': 584, '>': 584, '?': 556,
	'@': 1015,
	'A': 667, 'B': 667, 'C': 722, 'D': 722, 'E': 667, 'F': 611, 'G': 778, 'H': 722,
	'I': 278, 'J': 500, 'K': 667, 'L': 556, 'M': 833, 'N': 722, 'O': 778, 'P': 667,
	'Q': 778, 'R': 722, 'S': 667, 'T': 611, 'U': 722, 'V': 667, 'W': 944, 'X': 667,
	'Y': 667, 'Z': 611,
	'[': 278, '\\': 278, ']': 278, '^': 469, '_': 556, '`': 333,
	'a': 556, 'b': 556, 'c': 500, 'd': 556, 'e': 556, 'f': 278, 'g': 556, 'h': 556,
	'i': 222, 'j': 222, 'k': 500, 'l': 222, 'm': 833, 'n': 556, 'o': 556, 'p': 556,
	'q': 556, 'r': 333, 's': 500, 't': 278, 'u': 556, 'v': 500, 'w': 722, 'x': 500,
	'y': 500, 'z': 500,
	'{': 334, '|': 260, '}': 334, '~': 584,
}

var helveticaBoldWidths = map[byte]int{
	'"': 474, '\'': 238, '(': 333, ')': 333, '*': 389, '-': 333,
	'0': 556, '1': 556, '2': 556, '3': 556, '4': 556, '5': 556, '6': 556, '7': 556,
	'8': 556, '9': 556,
	'A': 722, 'B': 722, 'C': 722, 'D': 722, 'E': 667, 'F': 611, 'G': 778, 'H': 722,
	'I': 278, 'J': 556, 'K': 722, 'L': 611, 'M': 833, 'N': 722, 'O': 778, 'P': 667,
	'Q': 778, 'R': 722, 'S': 667, 'T': 611, 'U': 722, 'V': 667, 'W': 944, 'X': 667,
	'Y': 667, 'Z': 611,
	'a': 556, 'b': 611, 'c': 556, 'd': 611, 'e': 556, 'f': 333, 'g': 611, 'h': 611,
	'i': 278, 'j': 278, 'k': 556, 'l': 278, 'm': 889, 'n': 611, 'o': 611, 'p': 611,
	'q': 611, 'r': 389, 's': 556, 't': 333, 'u': 611, 'v': 556, 'w': 778, 'x': 556,
	'y': 556, 'z': 500,
}

func glyphWidth(font string, ch byte) int {
	if font == fontCourier {
		return 600
	}
	if font == fontBold {
		if w, ok := helveticaBoldWidths[ch]; ok {
			return w
		}
	}
	if w, ok := helveticaWidths[ch]; ok {
		return w
	}
	if ch >= 0xC0 && ch <= 0xDE && ch != 0xD7 { // accented uppercase
		return 667
	}
	return 556
}

func textWidth(font string, size float64, s string) float64 {
	w := 0.0
	for i := 0; i < len(s); i++ {
		w += float64(glyphWidth(font, s[i]))
	}
	return w * size / 1000.0
}

// ------------------------------------------------------------- WinAnsi text

// winAnsiByte maps one rune to its WinAnsi byte; ok=false means the rune has
// no representation and is dropped.
func winAnsiByte(r rune) (byte, bool) {
	if r < 0x80 {
		return byte(r), true
	}
	switch r {
	case 0x00A0: // nbsp behaves like a space
		return 0xA0, true
	case 0x0192:
		return 0x83, true
	case 0x02C6:
		return 0x88, true
	case 0x0160:
		return 0x8A, true
	case 0x0152:
		return 0x8C, true
	case 0x017D:
		return 0x8E, true
	case 0x2018:
		return 0x91, true
	case 0x2019:
		return 0x92, true
	case 0x201C:
		return 0x93, true
	case 0x201D:
		return 0x94, true
	case 0x2022:
		return 0x95, true
	case 0x2013:
		return 0x96, true
	case 0x2014:
		return 0x97, true
	case 0x02DC:
		return 0x98, true
	case 0x2122:
		return 0x99, true
	case 0x0161:
		return 0x9A, true
	case 0x203A:
		return 0x9B, true
	case 0x0153:
		return 0x9C, true
	case 0x017E:
		return 0x9E, true
	case 0x0178:
		return 0x9F, true
	case 0x20AC:
		return 0x80, true
	case 0x201A:
		return 0x82, true
	case 0x2026:
		return 0x85, true
	case 0x2030:
		return 0x89, true
	case 0x2039:
		return 0x8B, true
	}
	if r >= 0x00A1 && r <= 0x00FF {
		return byte(r), true // Latin-1 supplement is WinAnsi-identical here
	}
	return 0, false
}

// pdfStats counts what the WinAnsi-only export cannot represent: runes
// dropped for lack of a WinAnsi byte (emoji, CJK, ...) and images replaced
// by a "[immagine: ...]" text placeholder. Surfaced to the client as the
// X-Rigo-Pdf-Dropped-Chars / X-Rigo-Pdf-Images response headers.
type pdfStats struct {
	DroppedChars   int
	ReplacedImages int
}

// toWinAnsi encodes s into WinAnsi bytes, dropping runes that have no
// representation (astral-plane symbols such as emoji are skipped outright).
func toWinAnsi(s string) string {
	out, _ := toWinAnsiCounted(s)
	return out
}

// toWinAnsiCounted is toWinAnsi plus the number of dropped runes.
func toWinAnsiCounted(s string) (string, int) {
	var b strings.Builder
	b.Grow(len(s))
	dropped := 0
	for _, r := range s {
		if r >= 0x10000 {
			dropped++
			continue
		}
		if c, ok := winAnsiByte(r); ok {
			b.WriteByte(c)
		} else {
			dropped++
		}
	}
	return b.String(), dropped
}

// escapePDF escapes a WinAnsi string for a PDF literal and keeps the file
// ASCII-clean (bytes >= 0x80 travel as octal escapes).
func escapePDF(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' || c == '(' || c == ')':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString("\\n")
		case c == '\r':
			b.WriteString("\\r")
		case c == '\t':
			b.WriteString("\\t")
		case c >= 0x20 && c <= 0x7E:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	return b.String()
}

// ------------------------------------------------------------- Inline runs

type pdfRun struct {
	font  string
	size  float64
	color [3]float64
	text  string // WinAnsi-encoded
}

func plainRun(text string, font string, size float64, color [3]float64) pdfRun {
	return plainRunCounted(text, font, size, color, nil)
}

// plainRunCounted is plainRun that also records dropped runes in stats
// (when non-nil).
func plainRunCounted(text string, font string, size float64, color [3]float64, stats *pdfStats) pdfRun {
	encoded, dropped := toWinAnsiCounted(text)
	if stats != nil {
		stats.DroppedChars += dropped
	}
	return pdfRun{font: font, size: size, color: color, text: encoded}
}

func isWordChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// inlineRuns parses the inline Markdown subset into styled runs:
// **bold**, *italic*, `code`, [text](url) → "text (url)",
// ![alt](url) → "[immagine: alt]", and drops other <html> tags.
// Intraword underscores (snake_case) are literal, per CommonMark.
func inlineRuns(src string, font string, size float64, color [3]float64) []pdfRun {
	return inlineRunsCounted(src, font, size, color, nil)
}

// inlineRunsCounted is inlineRuns that also records dropped runes and
// replaced images in stats (when non-nil).
func inlineRunsCounted(src string, font string, size float64, color [3]float64, stats *pdfStats) []pdfRun {
	var runs []pdfRun
	add := func(text string, f string) {
		if text != "" {
			runs = append(runs, plainRunCounted(text, f, size, color, stats))
		}
	}

	i := 0
	for i < len(src) {
		rest := src[i:]
		c := rest[0]

		// Marker candidates. An underscore only opens emphasis at a word
		// boundary; otherwise it is plain text.
		if c == '_' && i > 0 && isWordChar(src[i-1]) {
			j := i + 1
			for j < len(src) && src[j] != '*' && src[j] != '`' && src[j] != '<' && src[j] != '[' {
				j++
			}
			add(src[i:j], font)
			i = j
			continue
		}

		if strings.HasPrefix(rest, "**") || strings.HasPrefix(rest, "__") {
			if end := strings.Index(rest[2:], rest[:2]); end >= 0 {
				add(src[i+2:i+2+end], boldFontFor(font))
				i += 2 + end + 2
				continue
			}
		}
		if (c == '*' || c == '_') && len(rest) > 1 {
			if end := indexUnescaped(rest[1:], c); end >= 0 {
				add(src[i+1:i+1+end], italicFontFor(font))
				i += 1 + end + 1
				continue
			}
		}
		if c == '`' {
			if end := strings.IndexByte(rest[1:], '`'); end >= 0 {
				runs = append(runs, plainRunCounted(src[i+1:i+1+end], fontCourier, size-1.5, pdfInk, stats))
				i += 1 + end + 1
				continue
			}
		}
		if c == '<' {
			if end := strings.IndexByte(rest, '>'); end > 0 {
				i += end + 1
				continue
			}
		}
		if c == '!' && len(rest) > 1 && rest[1] == '[' {
			if alt, _, next, ok := parseLink(rest[1:]); ok {
				if stats != nil {
					stats.ReplacedImages++
				}
				add("[immagine: "+alt+"]", font)
				i += 1 + next // consumed count is relative to rest[1:] (the '!')
				continue
			}
		}
		if c == '[' {
			if text, url, next, ok := parseLink(rest); ok {
				add(text, font)
				if u := strings.TrimSpace(url); u != "" {
					add(" ("+u+")", font)
				}
				i += next
				continue
			}
		}

		// Plain text up to the next inline marker.
		j := i + 1
		for j < len(src) {
			m := src[j]
			if m == '*' || m == '`' || m == '<' || m == '[' {
				break
			}
			if m == '!' && j+1 < len(src) && src[j+1] == '[' {
				break // let the image branch above claim "![alt](url)"
			}
			if m == '_' && !(j > 0 && isWordChar(src[j-1])) {
				break
			}
			j++
		}
		add(src[i:j], font)
		i = j
	}

	// Merge adjacent runs with identical styling to keep streams small.
	merged := runs[:0]
	for _, r := range runs {
		if n := len(merged); n > 0 && merged[n-1].font == r.font && merged[n-1].size == r.size && merged[n-1].color == r.color {
			merged[n-1].text += r.text
			continue
		}
		merged = append(merged, r)
	}
	return merged
}

func indexUnescaped(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == c {
			return i
		}
	}
	return -1
}

// parseLink parses "[text](url)" at the start of s and returns the consumed
// byte count.
func parseLink(s string) (text, url string, consumed int, ok bool) {
	if len(s) == 0 || s[0] != '[' {
		return "", "", 0, false
	}
	depth := 0
	i := 0
	for ; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '[' {
			depth++
		} else if s[i] == ']' {
			depth--
			if depth == 0 {
				break
			}
		}
	}
	if i >= len(s) || i+1 >= len(s) || s[i+1] != '(' {
		return "", "", 0, false
	}
	end := strings.IndexByte(s[i+2:], ')')
	if end < 0 {
		return "", "", 0, false
	}
	return s[1:i], s[i+2 : i+2+end], i + 2 + end + 1, true
}

func boldFontFor(font string) string {
	switch font {
	case fontItalic:
		return fontBold // bold wins; no bold-italic face is needed
	case fontCourier:
		return fontCourier
	default:
		return fontBold
	}
}

func italicFontFor(font string) string {
	switch font {
	case fontBold:
		return fontItalic
	case fontCourier:
		return fontCourier
	default:
		return fontItalic
	}
}

// ------------------------------------------------------------- Word wrapping

// wrapRuns breaks styled runs into lines that fit maxWidth. A word keeps its
// runs (a word can be half bold); words wider than the line are hard-broken.
func wrapRuns(runs []pdfRun, maxWidth float64) [][]pdfRun {
	type word struct {
		runs  []pdfRun
		width float64
	}
	var words []word
	var cur []pdfRun
	var curW float64
	flush := func() {
		if len(cur) > 0 {
			words = append(words, word{runs: cur, width: curW})
			cur = nil
			curW = 0
		}
	}
	for _, r := range runs {
		for k, seg := range strings.Split(r.text, " ") {
			if k > 0 {
				flush()
			}
			if seg == "" {
				continue
			}
			nr := r
			nr.text = seg
			cur = append(cur, nr)
			curW += textWidth(r.font, r.size, seg)
		}
	}
	flush()

	spaceW := textWidth(fontHelvetica, pdfBodySize, " ")
	var lines [][]pdfRun
	var line []pdfRun
	var lw float64

	hardBreak := func(w word) {
		remaining := append([]pdfRun(nil), w.runs...)
		for len(remaining) > 0 {
			var chunk []pdfRun
			var cw float64
			for len(remaining) > 0 && cw < maxWidth {
				r := remaining[0]
				take := 0
				var segW float64
				for take < len(r.text) && (cw == 0 || cw+segW <= maxWidth) {
					segW += float64(glyphWidth(r.font, r.text[take])) * r.size / 1000.0
					take++
				}
				if take == 0 {
					take = 1
				}
				chunk = append(chunk, pdfRun{font: r.font, size: r.size, color: r.color, text: r.text[:take]})
				cw += segW
				remaining[0].text = r.text[take:]
				if len(remaining[0].text) == 0 {
					remaining = remaining[1:]
				}
			}
			if len(chunk) > 0 {
				lines = append(lines, chunk)
			}
		}
	}

	for _, w := range words {
		sep := 0.0
		if len(line) > 0 {
			sep = spaceW
		}
		if lw+sep+w.width <= maxWidth {
			if len(line) > 0 {
				line = append(line, pdfRun{font: fontHelvetica, size: pdfBodySize, color: pdfBlack, text: " "})
				lw += spaceW
			}
			line = append(line, w.runs...)
			lw += w.width
			continue
		}
		if w.width <= maxWidth {
			lines = append(lines, line)
			line = append([]pdfRun(nil), w.runs...)
			lw = w.width
			continue
		}
		if len(line) > 0 {
			lines = append(lines, line)
			line = nil
			lw = 0
		}
		hardBreak(w)
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	return lines
}

// ------------------------------------------------------------- Markdown blocks

type mdKind int

const (
	mdPara mdKind = iota
	mdHeading
	mdCode
	mdQuote
	mdListItem
	mdHR
	mdTable
)

type mdBlock struct {
	kind   mdKind
	level  int // heading 1..6, list nesting 0..2
	marker string
	text   string
	code   []string
	rows   [][]string
}

var (
	reHeading   = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)\s*#*\s*$`)
	reHR        = regexp.MustCompile(`^\s{0,3}((-\s*){3,}|(\*\s*){3,}|(_\s*){3,})$`)
	reULItem    = regexp.MustCompile(`^(\s*)([-*+])\s+(.*)$`)
	reOLItem    = regexp.MustCompile(`^(\s*)(\d+)[.)]\s+(.*)$`)
	reTask      = regexp.MustCompile(`^\[([ xX])\]\s*(.*)$`)
	reFenceOpen = regexp.MustCompile(`^\s{0,3}(` + "```" + `|~~~)[^\x60]*$`)
)

// isFenceClose reports whether the line is a bare closing fence made of the
// same character as the opening one.
func isFenceClose(line string, fenceChar byte) bool {
	t := strings.TrimSpace(line)
	if len(t) < 3 {
		return false
	}
	for i := 0; i < len(t); i++ {
		if t[i] != fenceChar {
			return false
		}
	}
	return true
}

func isTableLine(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "|") && strings.HasSuffix(t, "|") && strings.Count(t, "|") >= 2
}

func splitTableRow(s string) []string {
	t := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(s), "|"), "|")
	cells := strings.Split(t, "|")
	for i := range cells {
		cells[i] = strings.TrimSpace(cells[i])
	}
	return cells
}

func isTableSeparator(s string) bool {
	cells := splitTableRow(s)
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		c := strings.ReplaceAll(cell, " ", "")
		c = strings.Trim(c, ":")
		if c == "" || strings.Trim(c, "-") != "" {
			return false
		}
	}
	return true
}

// parseMarkdown reduces the source to layout blocks. Intentionally line-based:
// the editor's documents are plain, well-formed Markdown and the export must
// stay predictable.
func parseMarkdown(src string) []mdBlock {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	var blocks []mdBlock

	i := 0
	for i < len(lines) {
		line := strings.TrimRight(lines[i], " \t")
		trimmed := strings.TrimSpace(line)

		if trimmed == "" {
			i++
			continue
		}

		if m := reFenceOpen.FindStringSubmatch(line); m != nil {
			fenceChar := byte('`')
			if strings.HasPrefix(strings.TrimSpace(line), "~") {
				fenceChar = '~'
			}
			i++
			var code []string
			for i < len(lines) && !isFenceClose(lines[i], fenceChar) {
				code = append(code, strings.TrimRight(lines[i], " \t"))
				i++
			}
			i++ // closing fence (or end of input)
			if len(code) == 0 {
				code = []string{""}
			}
			blocks = append(blocks, mdBlock{kind: mdCode, code: code})
			continue
		}

		if m := reHeading.FindStringSubmatch(line); m != nil {
			blocks = append(blocks, mdBlock{kind: mdHeading, level: len(m[1]), text: m[2]})
			i++
			continue
		}

		if reHR.MatchString(line) {
			blocks = append(blocks, mdBlock{kind: mdHR})
			i++
			continue
		}

		if isTableLine(line) && i+1 < len(lines) && isTableLine(lines[i+1]) && isTableSeparator(lines[i+1]) {
			var rows [][]string
			rows = append(rows, splitTableRow(line))
			i += 2
			for i < len(lines) && isTableLine(lines[i]) {
				rows = append(rows, splitTableRow(lines[i]))
				i++
			}
			blocks = append(blocks, mdBlock{kind: mdTable, rows: rows})
			continue
		}

		if m := reULItem.FindStringSubmatch(line); m != nil {
			level := listLevel(m[1])
			item := m[3]
			if t := reTask.FindStringSubmatch(item); t != nil {
				checked := t[1] != " "
				sep := "[ ] "
				if checked {
					sep = "[x] "
				}
				item = sep + t[2]
			}
			item, i = absorbContinuation(lines, i+1, item)
			blocks = append(blocks, mdBlock{kind: mdListItem, level: level, marker: "bullet", text: item})
			continue
		}

		if m := reOLItem.FindStringSubmatch(line); m != nil {
			item, next := absorbContinuation(lines, i+1, m[3])
			blocks = append(blocks, mdBlock{kind: mdListItem, level: listLevel(m[1]), marker: m[2] + ".", text: item})
			i = next
			continue
		}

		if strings.HasPrefix(trimmed, ">") {
			var quote []string
			for i < len(lines) {
				t := strings.TrimSpace(lines[i])
				if !strings.HasPrefix(t, ">") {
					break
				}
				quote = append(quote, strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t, ">"), " ")))
				i++
			}
			blocks = append(blocks, mdBlock{kind: mdQuote, text: strings.Join(quote, " ")})
			continue
		}

		// Paragraph: consecutive plain lines join with spaces (Markdown
		// soft-wrap semantics).
		var para []string
		for i < len(lines) {
			t := strings.TrimSpace(lines[i])
			if t == "" || reHeading.MatchString(lines[i]) || strings.HasPrefix(t, ">") ||
				reFenceOpen.MatchString(lines[i]) || reULItem.MatchString(lines[i]) || reOLItem.MatchString(lines[i]) ||
				reHR.MatchString(lines[i]) || (isTableLine(lines[i]) && i+1 < len(lines) &&
				isTableLine(lines[i+1]) && isTableSeparator(lines[i+1])) {
				break
			}
			para = append(para, t)
			i++
		}
		if len(para) == 0 {
			// A block marker may match after trailing-space trimming; preserve it.
			blocks = append(blocks, mdBlock{kind: mdPara, text: strings.TrimSpace(lines[i])})
			i++
			continue
		}
		blocks = append(blocks, mdBlock{kind: mdPara, text: strings.Join(para, " ")})
	}
	return blocks
}

func listLevel(indent string) int {
	switch n := len(indent); {
	case n >= 8:
		return 2
	case n >= 4:
		return 1
	default:
		return 0
	}
}

// absorbContinuation appends indented continuation lines of a list item and
// returns the index of the next unparsed line.
func absorbContinuation(lines []string, i int, item string) (string, int) {
	for i < len(lines) {
		t := lines[i]
		if strings.TrimSpace(t) == "" {
			break
		}
		if len(t) >= 2 && (t[0] == ' ' || t[0] == '\t') && !reULItem.MatchString(t) && !reOLItem.MatchString(t) {
			item += " " + strings.TrimSpace(t)
			i++
			continue
		}
		break
	}
	return item, i
}

// ------------------------------------------------------------- Layout

type pdfBuilder struct {
	pages [][]string
	cur   []string
	y     float64
	stats *pdfStats
}

func (b *pdfBuilder) newPage() {
	if len(b.cur) > 0 {
		b.pages = append(b.pages, b.cur)
	}
	b.cur = nil
	b.y = pdfPageH - pdfMargin
}

func (b *pdfBuilder) ensureRoom(h float64) {
	if b.y-h < pdfMargin {
		b.newPage()
	}
}

func (b *pdfBuilder) emit(x, baseline float64, line []pdfRun) {
	var sb strings.Builder
	sb.WriteString("BT\n")
	fmt.Fprintf(&sb, "1 0 0 1 %.2f %.2f Tm\n", x, baseline)
	for _, r := range line {
		fmt.Fprintf(&sb, "/%s %.2f Tf\n%.3f %.3f %.3f rg\n(%s) Tj\n",
			r.font, r.size, r.color[0], r.color[1], r.color[2], escapePDF(r.text))
		fmt.Fprintf(&sb, "%.2f 0 Td\n", textWidth(r.font, r.size, r.text))
	}
	sb.WriteString("ET\n")
	b.cur = append(b.cur, sb.String())
}

func (b *pdfBuilder) drawBody(lines [][]pdfRun, x float64, lead float64) {
	for _, line := range lines {
		b.ensureRoom(lead)
		b.emit(x, b.y-lead+pdfBaseline, line)
		b.y -= lead
	}
}

func headingMetrics(level int) (size, before, after float64, font string) {
	switch level {
	case 1:
		return 24, 24, 11, fontBold
	case 2:
		return 19, 18, 9, fontBold
	case 3:
		return 15.5, 15, 7, fontBold
	case 4:
		return 13, 13, 6, fontBold
	case 5:
		return 12, 11, 5, fontBold
	default:
		return 11, 10, 4, fontBold
	}
}

func (b *pdfBuilder) drawHR() {
	b.ensureRoom(26)
	b.y -= 9
	b.cur = append(b.cur, fmt.Sprintf("0.62 0.62 0.62 rg %.2f %.2f %.2f 0.8 re f 0 0 0 rg\n",
		pdfMargin, b.y, pdfBodyW))
	b.y -= 17
}

func (b *pdfBuilder) drawTable(rows [][]string) {
	if len(rows) == 0 {
		return
	}
	nCols := 0
	for _, r := range rows {
		if len(r) > nCols {
			nCols = len(r)
		}
	}
	const cellGap = "   "
	for ri, row := range rows {
		var runs []pdfRun
		for ci := 0; ci < nCols; ci++ {
			if ci > 0 {
				runs = append(runs, plainRunCounted(cellGap, fontHelvetica, pdfBodySize-1, pdfGray, b.stats))
			}
			if ci >= len(row) || row[ci] == "" {
				continue
			}
			font := fontHelvetica
			if ri == 0 {
				font = fontBold
			}
			runs = append(runs, inlineRunsCounted(row[ci], font, pdfBodySize, pdfBlack, b.stats)...)
		}
		b.drawBody(wrapRuns(runs, pdfBodyW), pdfMargin, pdfBodyLead)
		if ri == 0 {
			b.cur = append(b.cur, fmt.Sprintf("0.70 0.70 0.70 rg %.2f %.2f %.2f 0.7 re f 0 0 0 rg\n",
				pdfMargin, b.y+3.5, pdfBodyW))
			b.y -= 5
		} else {
			b.y -= 2
		}
	}
}

func markdownToPDF(src string, title string) ([]byte, error) {
	pdf, _, err := markdownToPDFWithStats(src, title)
	return pdf, err
}

// markdownToPDFWithStats is markdownToPDF plus the loss counters (dropped
// runes and replaced images) for the rendered content and the title.
func markdownToPDFWithStats(src string, title string) ([]byte, pdfStats, error) {
	var stats pdfStats
	b := &pdfBuilder{stats: &stats}
	b.newPage()

	for _, blk := range parseMarkdown(src) {
		switch blk.kind {
		case mdHeading:
			size, before, after, font := headingMetrics(blk.level)
			lead := size * 1.3
			b.ensureRoom(before + lead)
			b.y -= before
			for _, line := range wrapRuns(inlineRunsCounted(blk.text, font, size, pdfBlack, b.stats), pdfBodyW) {
				b.ensureRoom(lead)
				b.emit(pdfMargin, b.y-lead+size*0.25, line)
				b.y -= lead
			}
			b.y -= after

		case mdPara:
			lines := wrapRuns(inlineRunsCounted(blk.text, fontHelvetica, pdfBodySize, pdfBlack, b.stats), pdfBodyW)
			b.drawBody(lines, pdfMargin, pdfBodyLead)
			b.y -= 7

		case mdQuote:
			lines := wrapRuns(inlineRunsCounted(blk.text, fontItalic, pdfBodySize, pdfGray, b.stats), pdfBodyW-pdfQuoteIndent)
			for _, line := range lines {
				b.ensureRoom(pdfBodyLead)
				b.cur = append(b.cur, fmt.Sprintf("0.50 0.50 0.92 rg %.2f %.2f 2.4 %.2f re f 0 0 0 rg\n",
					pdfMargin+5, b.y-pdfBodyLead+4, pdfBodyLead-5))
				b.emit(pdfMargin+pdfQuoteIndent, b.y-pdfBodyLead+pdfBaseline, line)
				b.y -= pdfBodyLead
			}
			b.y -= 7

		case mdCode:
			b.ensureRoom(pdfCodeLead + 6)
			b.y -= 5
			for _, raw := range blk.code {
				text, dropped := toWinAnsiCounted(raw)
				b.stats.DroppedChars += dropped
				if strings.TrimSpace(text) == "" {
					b.y -= 6
					continue
				}
				run := pdfRun{font: fontCourier, size: pdfCodeSize, color: pdfInk, text: text}
				for _, line := range wrapRuns([]pdfRun{run}, pdfBodyW-14) {
					b.ensureRoom(pdfCodeLead)
					b.emit(pdfMargin+14, b.y-pdfCodeLead+pdfBaseline, line)
					b.y -= pdfCodeLead
				}
			}
			b.y -= 10

		case mdListItem:
			indent := float64(blk.level) * pdfListIndent
			marker := blk.marker
			if marker == "bullet" {
				marker = "•"
			}
			markerRun := plainRunCounted(marker+" ", fontHelvetica, pdfBodySize, pdfBlack, b.stats)
			markerW := textWidth(markerRun.font, markerRun.size, markerRun.text)
			runs := append([]pdfRun{markerRun}, inlineRunsCounted(blk.text, fontHelvetica, pdfBodySize, pdfBlack, b.stats)...)
			lines := wrapRuns(runs, pdfBodyW-indent)
			for li, line := range lines {
				b.ensureRoom(pdfBodyLead)
				x := pdfMargin + indent
				if li > 0 {
					x += markerW
				}
				b.emit(x, b.y-pdfBodyLead+pdfBaseline, line)
				b.y -= pdfBodyLead
			}
			b.y -= 3

		case mdHR:
			b.drawHR()

		case mdTable:
			b.ensureRoom(3 * pdfBodyLead)
			b.drawTable(blk.rows)
			b.y -= 6
		}
	}

	if len(b.cur) > 0 {
		b.pages = append(b.pages, b.cur)
	}
	for pi := range b.pages {
		b.pages[pi] = append(b.pages[pi], pageFooter(pi+1, len(b.pages)))
	}

	// The title travels in the PDF metadata through the same WinAnsi
	// encoding; count its dropped runes as well.
	_, titleDropped := toWinAnsiCounted(title)
	stats.DroppedChars += titleDropped

	pdf, err := assemblePDF(b.pages, title)
	return pdf, stats, err
}

func pageFooter(page, total int) string {
	if total < 2 {
		return "" // a single page carries no numbering
	}
	label := fmt.Sprintf("%d / %d", page, total)
	x := (pdfPageW - textWidth(fontHelvetica, 9, label)) / 2
	return fmt.Sprintf("BT\n1 0 0 1 %.2f 30 Tm\n/F1 9 Tf\n0.45 0.45 0.45 rg\n(%s) Tj\nET\n0 0 0 rg\n",
		x, escapePDF(label))
}

// ------------------------------------------------------------- PDF assembly

func assemblePDF(pages [][]string, title string) ([]byte, error) {
	type object struct {
		num  int
		body string
	}
	var objects []object
	addObject := func(body string) int {
		n := len(objects) + 1
		objects = append(objects, object{num: n, body: body})
		return n
	}

	// 1: catalog, 2: page tree (bodies filled in at the end).
	_ = addObject("")
	pagesNum := addObject("")

	fontNums := make(map[string]int)
	for _, name := range pdfFontOrder {
		fontNums[name] = addObject(fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding >>",
			pdfFontBase[name]))
	}

	var kids []string
	for _, ops := range pages {
		stream := strings.Join(ops, "")
		contentsNum := addObject(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
		res := "<< /Font << "
		for _, name := range pdfFontOrder {
			res += fmt.Sprintf("/%s %d 0 R ", name, fontNums[name])
		}
		res += ">> >>"
		pageNum := addObject(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Resources %s /Contents %d 0 R >>",
			pagesNum, pdfPageW, pdfPageH, res, contentsNum))
		kids = append(kids, fmt.Sprintf("%d 0 R", pageNum))
	}

	objects[0].body = fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesNum)
	objects[1].body = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))

	infoNum := addObject(fmt.Sprintf("<< /Title (%s) /Producer (Rigo) /CreationDate (D:%s) >>",
		escapePDF(toWinAnsi(title)), time.Now().UTC().Format("20060102150405'00'")))

	var out strings.Builder
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, len(objects)+1)
	for _, obj := range objects {
		offsets[obj.num] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", obj.num, obj.body)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for n := 1; n <= len(objects); n++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[n])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, infoNum, xref)

	return []byte(out.String()), nil
}

// suggestedPDFName derives a clean download name: strips any directory the
// client may have sent, drops the markdown extension, keeps it readable.
func suggestedPDFName(filename string) string {
	name := filename
	if i := strings.LastIndexAny(name, "/\\"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune("\"'*/:<>?|\\", r) {
			return -1
		}
		return r
	}, name)
	if d := strings.LastIndex(name, "."); d > 0 && strings.EqualFold(name[d:], ".md") {
		name = name[:d]
	}
	if d := strings.LastIndex(name, "."); d > 0 && strings.EqualFold(name[d:], ".markdown") {
		name = name[:d]
	}
	if name == "" {
		name = "documento"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".pdf") {
		name += ".pdf"
	}
	return name
}
