package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/export"
)

func TestHandleAddToQueueResponse(t *testing.T) {
	item := &export.WrapperItem{Id: "export-1"}
	expectedBody, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}

	for status, httpStatus := range map[int]int{
		export.CodeAdded:      http.StatusCreated,
		export.CodeUserAdded:  http.StatusOK,
		export.CodeUserExists: http.StatusConflict,
	} {
		req := newRequestWithUser(t, "POST", "/engine/exports/fact", "")
		rr := httptest.NewRecorder()
		(&ExportHandler{}).handleAddToQueueResponse(rr, req, status, item)

		if rr.Code != httpStatus {
			t.Errorf("export status %d: got HTTP %d, want %d", status, rr.Code, httpStatus)
		}
		if rr.Body.String() != string(expectedBody)+"\n" {
			t.Errorf("export status %d: unexpected body %q", status, rr.Body.String())
		}
	}

	req := newRequestWithUser(t, "POST", "/engine/exports/fact", "")
	rr := httptest.NewRecorder()
	(&ExportHandler{}).handleAddToQueueResponse(rr, req, export.CodeQueueFull, item)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("full queue: got HTTP %d, want %d", rr.Code, http.StatusServiceUnavailable)
	}
}
