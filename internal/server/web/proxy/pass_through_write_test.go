package proxy

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

type failingResponseWriter struct {
	*httptest.ResponseRecorder
}

func (w failingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

func TestWritePassThroughResponse_FailedWriteIsNotBilled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(failingResponseWriter{httptest.NewRecorder()})
	writePassThroughResponse(c, http.StatusOK, "application/json", []byte(`{"data":[]}`))

	if got := responseStatusForEvent(c); got != statusClientClosedRequest {
		t.Fatalf("event status = %d, want %d", got, statusClientClosedRequest)
	}
}

func TestWritePassThroughResponse_SuccessfulWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	writePassThroughResponse(c, http.StatusOK, "application/json", []byte(`{"data":[]}`))

	if got := responseStatusForEvent(c); got != http.StatusOK {
		t.Fatalf("event status = %d, want %d", got, http.StatusOK)
	}
}

// flushFailingResponseWriter accepts writes into its buffer (as net/http does for
// small bodies) but fails when the buffer is flushed to the closed connection.
type flushFailingResponseWriter struct {
	*httptest.ResponseRecorder
}

func (w flushFailingResponseWriter) FlushError() error {
	return errors.New("broken pipe")
}

func TestWritePassThroughResponse_FailedFlushIsNotBilled(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(flushFailingResponseWriter{httptest.NewRecorder()})
	// response logging wraps the gin writer; the flush must reach the net/http writer through it
	c.Writer = &responseWriter{body: bytes.NewBufferString(""), ResponseWriter: c.Writer}

	writePassThroughResponse(c, http.StatusOK, "application/json", []byte(`{"data":[]}`))

	if got := responseStatusForEvent(c); got != statusClientClosedRequest {
		t.Fatalf("event status = %d, want %d", got, statusClientClosedRequest)
	}
}
