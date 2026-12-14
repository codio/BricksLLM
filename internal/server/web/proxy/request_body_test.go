package proxy

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestReadRequestBody_Limit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("12345"))
	body, err := readRequestBody(c, 5)
	if err != nil || string(body) != "12345" {
		t.Fatalf("body at the limit: %q, %v", body, err)
	}

	// no Content-Length: the limit must apply to the bytes actually read
	c, _ = gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader("123456"))
	c.Request.ContentLength = -1
	_, err = readRequestBody(c, 5)
	var maxBytesErr *http.MaxBytesError
	if !errors.As(err, &maxBytesErr) {
		t.Fatalf("body over the limit: err = %v, want *http.MaxBytesError", err)
	}
}

// Content-Length only sizes the initial buffer: a body shorter or longer than
// declared is read as sent, and the limit still applies to the bytes read.
func TestReadRequestBody_ContentLengthMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name          string
		body          string
		contentLength int64
		limit         int64
		wantErr       bool
	}{
		{name: "declared larger than sent", body: "123", contentLength: 100, limit: 10},
		{name: "declared smaller than sent", body: "1234567", contentLength: 2, limit: 10},
		{name: "declared smaller, over the limit", body: "12345678901", contentLength: 2, limit: 10, wantErr: true},
		{name: "empty", body: "", contentLength: 0, limit: 10},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
		c.Request.ContentLength = tc.contentLength

		got, err := readRequestBody(c, tc.limit)
		if tc.wantErr {
			var maxBytesErr *http.MaxBytesError
			if !errors.As(err, &maxBytesErr) {
				t.Errorf("%s: err = %v, want *http.MaxBytesError", tc.name, err)
			}
			continue
		}
		if err != nil || string(got) != tc.body {
			t.Errorf("%s: body = %q, err = %v, want %q", tc.name, got, err, tc.body)
		}
	}
}

func TestRequestBodyLimit(t *testing.T) {
	if got := requestBodyLimit("/api/providers/openai/v1/images/edits"); got != maxImageRequestBodySize {
		t.Errorf("images/edits limit = %d", got)
	}
	if got := requestBodyLimit("/api/providers/openai/v1/images/variations"); got != maxImageRequestBodySize {
		t.Errorf("images/variations limit = %d", got)
	}
	if got := requestBodyLimit("/api/providers/openai/v1/files"); got != maxRequestBodySize {
		t.Errorf("files limit = %d", got)
	}
}
