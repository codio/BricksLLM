package proxy

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"testing"
)

func TestToLoggableRequestBytes_Multipart(t *testing.T) {
	buf := &bytes.Buffer{}
	w := multipart.NewWriter(buf)
	_ = w.WriteField("model", "gpt-image-2")
	_ = w.WriteField("prompt", "add a hat")
	fw, _ := w.CreateFormFile("image[]", "cat.png")
	_, _ = fw.Write([]byte{0x89, 'P', 'N', 'G', 0x00, 0xff})
	_ = w.Close()

	got := toLoggableRequestBytes(w.FormDataContentType(), buf.Bytes())

	logged := loggedMultipartRequest{}
	if err := json.Unmarshal(got, &logged); err != nil {
		t.Fatalf("expected valid json, got %q: %v", got, err)
	}
	if logged.Fields["model"] != "gpt-image-2" || logged.Fields["prompt"] != "add a hat" {
		t.Fatalf("unexpected fields: %+v", logged.Fields)
	}
	if len(logged.Files) != 1 || logged.Files[0].Field != "image[]" || logged.Files[0].Filename != "cat.png" || logged.Files[0].Size != 6 {
		t.Fatalf("unexpected files: %+v", logged.Files)
	}
}

func TestToLoggableRequestBytes_JSONAndGarbage(t *testing.T) {
	body := []byte(`{"model":"gpt-image-2"}`)
	if got := toLoggableRequestBytes("application/json", body); !bytes.Equal(got, body) {
		t.Fatalf("json body must be kept as is, got %q", got)
	}
	if got := toLoggableRequestBytes("application/octet-stream", []byte{0x89, 0xff}); string(got) != `{}` {
		t.Fatalf("expected {}, got %q", got)
	}
}

func TestToLoggableResponseBytes(t *testing.T) {
	if got := toLoggableResponseBytes([]byte(`{"a":1}`)); string(got) != `{"a":1}` {
		t.Fatalf("json response must be kept as is, got %q", got)
	}
	if got := toLoggableResponseBytes([]byte("hello\x00 world")); string(got) != `"hello world"` {
		t.Fatalf("text response must be wrapped into a json string, got %q", got)
	}
	if got := toLoggableResponseBytes([]byte{0xff, 0xfb, 0x90}); string(got) != `{}` {
		t.Fatalf("binary response must be replaced with {}, got %q", got)
	}
}
