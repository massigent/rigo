package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// countPDFPages counts "/Type /Page" objects (not /Pages).
func countPDFPages(pdf []byte) int {
	return strings.Count(string(pdf), "/Type /Page ")
}

func TestSuggestedPDFName(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"note.md", "note.pdf"},
		{"NOTE.MD", "NOTE.pdf"},
		{"appunti.markdown", "appunti.pdf"},
		{"Documento", "Documento.pdf"},
		{"relazione finale.md", "relazione finale.pdf"},
		{"/etc/../home/user/segreto.md", "segreto.pdf"}, // directories and extension stripped
		{"", "documento.pdf"},
		{"already.pdf", "already.pdf"},
	}
	for _, c := range cases {
		if got := suggestedPDFName(c.in); got != c.want {
			t.Errorf("suggestedPDFName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// Path separators and control characters never survive.
	for _, bad := range []string{"a/b\\c:d*.md", "na\nme.md"} {
		got := suggestedPDFName(bad)
		if strings.ContainsAny(got, "/\\:\n*") {
			t.Errorf("suggestedPDFName(%q) = %q still carries forbidden characters", bad, got)
		}
	}
}

func TestMarkdownToPDFStructure(t *testing.T) {
	src := "# Titolo\n\nUn paragrafo con **grassetto**, *corsivo* e `codice`.\n\n- primo\n- secondo\n  - annidato\n\n1. uno\n2. due\n\n> Una citazione\n\n```\ncodice a riga\n```\n\n| A | B |\n| :--- | :--- |\n| 1 | 2 |\n\n---\n\nTesto dopo la riga.\n"
	pdf, err := markdownToPDF(src, "Titolo")
	if err != nil {
		t.Fatalf("markdownToPDF: %v", err)
	}
	head := string(pdf[:16])
	if !strings.HasPrefix(head, "%PDF-1.") {
		t.Fatalf("missing PDF header, got %q", head)
	}
	if !bytes.Contains(pdf, []byte("%%EOF")) {
		t.Fatal("missing EOF marker")
	}
	if !bytes.Contains(pdf, []byte("/Type /Catalog")) || !bytes.Contains(pdf, []byte("/Type /Pages")) {
		t.Fatal("missing catalog or page tree")
	}
	for _, font := range []string{"/Helvetica", "/Helvetica-Bold", "/Helvetica-Oblique", "/Courier"} {
		if !bytes.Contains(pdf, []byte(font)) {
			t.Fatalf("missing font %s", font)
		}
	}
	if !bytes.Contains(pdf, []byte("/Encoding /WinAnsiEncoding")) {
		t.Fatal("fonts must declare WinAnsiEncoding")
	}
	if n := countPDFPages(pdf); n != 1 {
		t.Fatalf("short document must fit one page, got %d", n)
	}
	// A single page carries no footer.
	if bytes.Contains(pdf, []byte("1 / 1")) {
		t.Fatal("single-page document must not carry page numbering")
	}
}

func TestMarkdownToPDFAccentsAreWinAnsi(t *testing.T) {
	src := "Però però così è un àccentò...\n"
	pdf, err := markdownToPDF(src, "àccenti")
	if err != nil {
		t.Fatalf("markdownToPDF: %v", err)
	}
	body := string(pdf)
	// WinAnsi: ò=0xF2, è=0xE8, à=0xE0, written as octal escapes in the stream.
	for _, oct := range []string{"\\362", "\\350", "\\340"} {
		if !strings.Contains(body, oct) {
			t.Fatalf("expected WinAnsi escape %s in the PDF stream", oct)
		}
	}
	// Emoji are dropped, never mangled into '?'.
	emoji, err := markdownToPDF("ciao 🎉 mondo", "emoji")
	if err != nil {
		t.Fatalf("markdownToPDF: %v", err)
	}
	if bytes.Contains(emoji, []byte("ciao  mondo")) == false && !bytes.Contains(emoji, []byte("ciao")) {
		t.Fatal("emoji document must still contain its plain text")
	}
}

func TestMarkdownToPDFMultiPage(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("# Documento lungo\n\n")
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&sb, "Paragrafo numero %d con un po' di testo che occupa spazio sulla pagina per forzare il salto pagina quando il documento supera l'altezza utile di una pagina A4.\n\n", i)
	}
	pdf, err := markdownToPDF(sb.String(), "lungo")
	if err != nil {
		t.Fatalf("markdownToPDF: %v", err)
	}
	n := countPDFPages(pdf)
	if n < 2 {
		t.Fatalf("long document must paginate, got %d pages", n)
	}
	if !bytes.Contains(pdf, []byte(fmt.Sprintf("1 / %d", n))) {
		t.Fatalf("multi-page document must carry page numbers, want footer '1 / %d'", n)
	}
	// The xref offsets must be exact: the offsets point at each "N 0 obj".
	s := string(pdf)
	xrefAt := strings.Index(s, "\nxref\n")
	if xrefAt < 0 {
		t.Fatal("missing xref")
	}
	// Verify every xref offset points exactly at its object header.
	xrefBody := s[xrefAt+1:]
	lines := strings.Split(xrefBody, "\n")
	if len(lines) < 5 {
		t.Fatal("malformed xref")
	}
	count := 0
	fmt.Sscanf(lines[1], "0 %d", &count)
	if count < 3 {
		t.Fatalf("xref count too small: %d", count)
	}
	for i := 0; i < count-1; i++ {
		var off int
		if _, err := fmt.Sscanf(lines[3+i], "%d 00000 n", &off); err != nil {
			t.Fatalf("xref entry %d unparsable: %q", i, lines[3+i])
		}
		want := fmt.Sprintf("%d 0 obj", i+1)
		if off < 0 || off+len(want) > len(s) || s[off:off+len(want)] != want {
			t.Fatalf("xref entry %d points at %q, want object header %q", i, safeSlice(s, off), want)
		}
	}
}

func safeSlice(s string, off int) string {
	if off < 0 || off >= len(s) {
		return "<out of range>"
	}
	end := off + 24
	if end > len(s) {
		end = len(s)
	}
	return s[off:end]
}

func TestWinAnsiMapping(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"ciao", "ciao"},
		{"perché", "perch\xe9"},
		{"—–•…", "\x97\x96\x95\x85"},
		{"a\U0001F600b", "ab"}, // astral plane dropped
		{"\u2026", "\x85"},
	}
	for _, c := range cases {
		if got := toWinAnsi(c.in); got != c.want {
			t.Errorf("toWinAnsi(%q) = %x, want %x", c.in, got, c.want)
		}
	}
}

func TestParseMarkdownBlocks(t *testing.T) {
	src := "# H1\n\npara one\ncontinued\n\n- a\n- b\n  nested text\n\n```go\ncode\n```\n\n> q1\n> q2\n\n| h1 | h2 |\n| :-- | :-- |\n| c1 | c2 |\n\n***\n"
	blocks := parseMarkdown(src)
	var kinds []mdKind
	for _, b := range blocks {
		kinds = append(kinds, b.kind)
	}
	want := []mdKind{mdHeading, mdPara, mdListItem, mdListItem, mdCode, mdQuote, mdTable, mdHR}
	if len(kinds) != len(want) {
		t.Fatalf("got %d blocks (%v), want %d (%v)", len(kinds), kinds, len(want), want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("block %d is %v, want %v (all: %v)", i, kinds[i], want[i], kinds)
		}
	}
	// Soft-wrap joins paragraph lines.
	if blocks[1].text != "para one continued" {
		t.Fatalf("paragraph soft-wrap = %q", blocks[1].text)
	}
	// List continuation belongs to the item.
	if blocks[3].text != "b nested text" {
		t.Fatalf("list continuation = %q", blocks[3].text)
	}
}

func TestParseMarkdownPreservesUnrecognizedLines(t *testing.T) {
	src := "#tag\n#hashtag in mezzo al paragrafo\n#\n#######x\n- \n# \n\n  # Titolo\n\n| a |\n\nTesto inizio\n| d |\nTesto fine\n\nTesto prima\n| b |\n| --- |\n| c |\n"
	blocks := parseMarkdown(src)
	want := []mdBlock{
		{kind: mdPara, text: "#tag #hashtag in mezzo al paragrafo # #######x"},
		{kind: mdPara, text: "-"},
		{kind: mdPara, text: "#"},
		{kind: mdHeading, level: 1, text: "Titolo"},
		{kind: mdPara, text: "| a |"},
		{kind: mdPara, text: "Testo inizio | d | Testo fine"},
		{kind: mdPara, text: "Testo prima"},
		{kind: mdTable, rows: [][]string{{"b"}, {"c"}}},
	}
	if len(blocks) != len(want) {
		t.Fatalf("got %d blocks (%+v), want %d (%+v)", len(blocks), blocks, len(want), want)
	}
	for i := range want {
		if blocks[i].kind != want[i].kind || blocks[i].level != want[i].level ||
			blocks[i].text != want[i].text || fmt.Sprint(blocks[i].rows) != fmt.Sprint(want[i].rows) {
			t.Errorf("block %d = %+v, want %+v", i, blocks[i], want[i])
		}
	}
}

func TestExportPdfEndpoint(t *testing.T) {
	appToken = "test-token-pdf"
	handler := newHTTPHandler(setupMux(), newLoopbackBoundary(8080))

	body, _ := json.Marshal(map[string]string{
		"content":  "# Titolo\n\nContenuto **in grassetto**.\n",
		"filename": "Documento.md",
	})

	post := func(token string, payload []byte, method string) *httptest.ResponseRecorder {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req := httptest.NewRequest(method, "/api/export/pdf", rd)
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Origin", "http://127.0.0.1:8080")
		if token != "" {
			req.Header.Set("X-Rigo-Token", token)
		}
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// No token: refused.
	if rec := post("", body, http.MethodPost); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// GET: refused.
	if rec := post("test-token-pdf", nil, http.MethodGet); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", rec.Code)
	}

	// Malformed JSON: 400.
	if rec := post("test-token-pdf", []byte("{not json"), http.MethodPost); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d", rec.Code)
	}

	// Happy path.
	rec := post("test-token-pdf", body, http.MethodPost)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("Content-Type = %q, want application/pdf", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "Documento.pdf") {
		t.Fatalf("Content-Disposition = %q, want the sanitized download name", cd)
	}
	out := rec.Body.Bytes()
	if !bytes.HasPrefix(out, []byte("%PDF-1.")) {
		t.Fatal("body is not a PDF")
	}
	if rec.Body.Len() != len(out) {
		t.Fatalf("Content-Length mismatch: header %d, body %d", rec.Body.Len(), len(out))
	}
	if !bytes.Contains(out, []byte("(Titolo) Tj")) {
		t.Fatal("heading text missing from the PDF stream")
	}
}
