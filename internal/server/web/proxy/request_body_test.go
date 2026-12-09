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
