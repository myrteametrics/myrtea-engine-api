package export

import (
	"context"
	"encoding/csv"
	"errors"
	"io"

	"github.com/myrteametrics/myrtea-sdk/v5/engine"
)

// ErrSizeLimitExceeded is returned when an export grows beyond its maximum allowed size
var ErrSizeLimitExceeded = errors.New("export size limit exceeded")

// limitedWriter fails with ErrSizeLimitExceeded as soon as more than `remaining` bytes would be written
type limitedWriter struct {
	w         io.Writer
	remaining int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.remaining {
		return 0, ErrSizeLimitExceeded
	}
	l.remaining -= int64(len(p))
	return l.w.Write(p)
}

// ExportFactHitsToCSV streams every hit of a fact as CSV into w, chunk by chunk, without keeping all the hits in memory.
// The export stops with ErrSizeLimitExceeded when the CSV would exceed maxBytes (maxBytes <= 0 disables the limit).
// It returns the number of exported rows.
func ExportFactHitsToCSV(ctx context.Context, f engine.Fact, w io.Writer, params CSVParameters, maxBytes int64) (int64, error) {
	if maxBytes > 0 {
		w = &limitedWriter{w: w, remaining: maxBytes}
	}
	csvWriter := csv.NewWriter(w)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	streamedExport := NewStreamedExport()
	var exportErr error
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer close(streamedExport.Data)
		exportErr = streamedExport.StreamedExportFactHitsFull(ctx, f, 0, map[string]interface{}{})
	}()

	var rowCount int64
	var writeErr error
	first := true
	for hits := range streamedExport.Data {
		if writeErr != nil {
			continue // drain the remaining chunks, the export goroutine stops on the cancelled context
		}
		if writeErr = WriteConvertHitsToCSV(csvWriter, hits, params, first); writeErr != nil {
			cancel()
			continue
		}
		first = false
		rowCount += int64(len(hits))
	}
	<-done

	if writeErr != nil {
		return rowCount, writeErr
	}
	if exportErr != nil {
		return rowCount, exportErr
	}

	// no hits at all: keep the previous behaviour and still write the header
	if first {
		if err := WriteConvertHitsToCSV(csvWriter, nil, params, true); err != nil {
			return rowCount, err
		}
	}

	return rowCount, nil
}
