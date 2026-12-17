package export

import (
	"bytes"
	"encoding/csv"
	"errors"
	"strings"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
)

func TestLimitedWriter(t *testing.T) {
	b := new(bytes.Buffer)
	w := &limitedWriter{w: b, remaining: 5}

	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatalf("unexpected error %v", err)
	}
	if _, err := w.Write([]byte("def")); !errors.Is(err, ErrSizeLimitExceeded) {
		t.Fatalf("expected ErrSizeLimitExceeded, got %v", err)
	}
	if b.String() != "abc" {
		t.Errorf("expected only the data within the limit to be written, got %q", b.String())
	}
}

func TestWriteConvertHitsToCSVSizeLimit(t *testing.T) {
	hits := make([]reader.Hit, 0)
	for i := 0; i < 1000; i++ {
		hits = append(hits, reader.Hit{Fields: map[string]interface{}{"a": strings.Repeat("x", 50)}})
	}
	params := CSVParameters{Columns: []Column{{Name: "a", Label: "A"}}, Separator: ","}

	b := new(bytes.Buffer)
	err := WriteConvertHitsToCSV(csv.NewWriter(&limitedWriter{w: b, remaining: 10 * 1024}), hits, params, true)
	if !errors.Is(err, ErrSizeLimitExceeded) {
		t.Fatalf("expected ErrSizeLimitExceeded, got %v", err)
	}
	if b.Len() > 10*1024 {
		t.Errorf("written data exceeds the limit: %d bytes", b.Len())
	}
}
