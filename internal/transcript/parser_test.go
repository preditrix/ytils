package transcript

import "testing"

const sampleXML = `<?xml version="1.0" encoding="utf-8" ?><transcript>` +
	`<text start="0" dur="1.5">Hello &amp;amp; welcome</text>` +
	`<text start="1.5" dur="2">it&amp;#39;s a &amp;lt;b&amp;gt;test&amp;lt;/b&amp;gt;</text>` +
	`<text start="3.5">no dur here</text>` +
	`<text start="4"></text>` +
	`</transcript>`

func TestParseTimedText(t *testing.T) {
	snippets, err := parseTimedText([]byte(sampleXML), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(snippets) != 3 { // the empty <text> is dropped
		t.Fatalf("expected 3 snippets, got %d: %+v", len(snippets), snippets)
	}

	if snippets[0].Text != "Hello & welcome" {
		t.Errorf("double entity decoding: %q", snippets[0].Text)
	}
	if snippets[0].Start != 0 || snippets[0].Duration != 1.5 {
		t.Errorf("timings[0]: start=%v dur=%v", snippets[0].Start, snippets[0].Duration)
	}

	// tags stripped in default mode
	if snippets[1].Text != "it's a test" {
		t.Errorf("expected tags stripped, got %q", snippets[1].Text)
	}

	// dur missing -> 0
	if snippets[2].Duration != 0 {
		t.Errorf("expected dur=0, got %v", snippets[2].Duration)
	}
}

func TestParseTimedTextPreserveFormatting(t *testing.T) {
	snippets, err := parseTimedText([]byte(sampleXML), true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if snippets[1].Text != "it's a <b>test</b>" {
		t.Errorf("expected <b> preserved, got %q", snippets[1].Text)
	}
}
