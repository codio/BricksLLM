package proxy

import (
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
