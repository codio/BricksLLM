package proxy

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"testing"
)

const testBoundary = "XyZ"

func buildImageEditBody(t *testing.T, fields [][2]string, files []string) []byte {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary(testBoundary); err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		if err := w.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range files {
		fw, err := w.CreateFormFile(name, "in.png")
		if err != nil {
			t.Fatal(err)
		}
		fw.Write([]byte("\x89PNG fake image"))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// readForwarded parses the rebuilt body the same way a strict upstream would.
func readForwarded(t *testing.T, parsed *imageRequestBody) (map[string][]string, map[string]int) {
	t.Helper()

	_, params, err := mime.ParseMediaType(parsed.ContentType)
	if err != nil {
		t.Fatalf("forwarded content type %q is invalid: %v", parsed.ContentType, err)
	}
	r := multipart.NewReader(bytes.NewReader(parsed.Body), params["boundary"])
	fields := map[string][]string{}
	files := map[string]int{}
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(p)
		if p.FileName() != "" {
			files[p.FormName()]++
			continue
		}
		fields[p.FormName()] = append(fields[p.FormName()], string(data))
	}
	return fields, files
}

func TestParseImageRequestBody_Multipart(t *testing.T) {
	body := buildImageEditBody(t, [][2]string{
		{"model", "gpt-image-2"},
		{"prompt", "add a hat"},
		{"quality", "high"},
		{"n", "2"},
	}, []string{"image[]", "image[]"})

	parsed, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", body)
	if err != nil {
		t.Fatal(err)
	}

	req := parsed.toImageRequestFields()
	if req.Model != "gpt-image-2" || req.N != 2 || req.Prompt != "add a hat" {
		t.Fatalf("unexpected request %+v", req)
	}

	fields, files := readForwarded(t, parsed)
	if got := fields["model"]; len(got) != 1 || got[0] != "gpt-image-2" {
		t.Fatalf("forwarded model = %v", got)
	}
	if got := fields["quality"]; len(got) != 1 || got[0] != "high" {
		t.Fatalf("forwarded quality = %v", got)
	}
	if files["image[]"] != 2 {
		t.Fatalf("forwarded image[] files = %d, want 2", files["image[]"])
	}
}

// Content-Type parameter without a value (QA repro "; charset"): the proxy must not
// silently read an empty form and price the request as dall-e-2.
func TestParseImageRequestBody_RejectsMalformedContentType(t *testing.T) {
	body := buildImageEditBody(t, [][2]string{{"model", "gpt-image-2"}, {"prompt", "p"}, {"quality", "high"}}, []string{"image[]"})

	for _, ct := range []string{
		"multipart/form-data; boundary=XyZ; charset",
		"multipart/form-data",
		"multipart/form-data; boundary=wrong",
		"text/plain; boundary=XyZ",
		"",
	} {
		if _, err := parseImageRequestBody(ct, body); err == nil {
			t.Errorf("content type %q: expected error", ct)
		}
	}
}

// OpenAI does not document the default model, so a request without one can't be priced.
func TestParseImageRequestBody_RejectsMissingModel(t *testing.T) {
	body := buildImageEditBody(t, [][2]string{{"prompt", "p"}, {"quality", "high"}}, []string{"image"})

	if _, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", body); err == nil {
		t.Error("multipart without model: expected error")
	}
	if _, err := parseImageRequestBody("application/json", []byte(`{"prompt":"p"}`)); err == nil {
		t.Error("json without model: expected error")
	}
	if _, err := parseImageRequestBody("application/json", []byte(`{"model":null,"prompt":"p"}`)); err == nil {
		t.Error("json with null model: expected error")
	}
}

func TestParseImageRequestBody_RejectsAmbiguousModel(t *testing.T) {
	dup := buildImageEditBody(t, [][2]string{{"model", "dall-e-2"}, {"model", "gpt-image-2"}}, []string{"image"})
	if _, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", dup); err == nil {
		t.Error("duplicate model: expected error")
	}

	empty := buildImageEditBody(t, [][2]string{{"model", ""}}, []string{"image"})
	if _, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", empty); err == nil {
		t.Error("empty model: expected error")
	}
}

func TestParseImageRequestBody_JSON(t *testing.T) {
	// encoding/json struct decoding is case-insensitive and would read "Model";
	// only the exact "model" key counts.
	body := []byte(`{"model":"gpt-image-2","Model":"dall-e-2","prompt":"p","n":3,"images":[{"image_url":"https://x"}]}`)

	parsed, err := parseImageRequestBody("application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	req := parsed.toImageRequestFields()
	if req.Model != "gpt-image-2" || req.N != 3 {
		t.Fatalf("unexpected request %+v", req)
	}
	if !bytes.Contains(parsed.Body, []byte(`"images":[{"image_url":"https://x"}]`)) {
		t.Fatalf("forwarded body lost fields: %s", parsed.Body)
	}

	if _, err := parseImageRequestBody("application/json; charset=utf-8", []byte(`{"model":"gpt-image-2"}`)); err != nil {
		t.Errorf("json with charset: %v", err)
	}

	if _, err := parseImageRequestBody("application/json", []byte(`{"model":5}`)); err == nil {
		t.Error("non-string model: expected error")
	}
}

// A CR/LF decoded from an RFC 2231 filename must not inject headers or parts
// into the body forwarded to OpenAI.
func TestParseImageRequestBody_FilenameCRLFIsEscaped(t *testing.T) {
	body := []byte("--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"model\"\r\n\r\n" +
		"dall-e-2\r\n" +
		"--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"image\"; filename*=UTF-8''a%0D%0A%0D%0A--evil%0D%0AContent-Disposition%3A%20form-data%3B%20name%3D%22model%22\r\n" +
		"Content-Type: image/png\r\n\r\n" +
		"png\r\n" +
		"--XyZ--\r\n")

	parsed, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", body)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(parsed.Body, []byte("a\r\n")) {
		t.Fatalf("CR/LF from filename reached the forwarded body: %q", parsed.Body)
	}
	fields, files := readForwarded(t, parsed)
	if got := fields["model"]; len(got) != 1 || got[0] != "dall-e-2" {
		t.Fatalf("forwarded model = %v", got)
	}
	if files["image"] != 1 {
		t.Fatalf("forwarded image files = %d, want 1", files["image"])
	}
}

// A file part named like a field the proxy prices (or like an existing text
// field) must not reach OpenAI next to the value the proxy read.
func TestParseImageRequestBody_RejectsFilePartForTextField(t *testing.T) {
	scalarAsFile := []byte("--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"model\"\r\n\r\n" +
		"gpt-image-1-mini\r\n" +
		"--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"model\"; filename=\"m.txt\"\r\n" +
		"Content-Type: text/plain\r\n\r\n" +
		"gpt-image-2\r\n" +
		"--XyZ--\r\n")
	if _, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", scalarAsFile); err == nil {
		t.Error("file part named model: expected error")
	}

	textThenFile := buildImageEditBody(t, [][2]string{{"model", "gpt-image-2"}, {"image", "x"}}, []string{"image"})
	if _, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", textThenFile); err == nil {
		t.Error("text field then file part with the same name: expected error")
	}

	fileThenText := []byte("--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"model\"\r\n\r\n" +
		"gpt-image-2\r\n" +
		"--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"mask\"; filename=\"m.png\"\r\n" +
		"Content-Type: image/png\r\n\r\n" +
		"png\r\n" +
		"--XyZ\r\n" +
		"Content-Disposition: form-data; name=\"mask\"\r\n\r\n" +
		"x\r\n" +
		"--XyZ--\r\n")
	if _, err := parseImageRequestBody("multipart/form-data; boundary=XyZ", fileThenText); err == nil {
		t.Error("file part then text field with the same name: expected error")
	}
}
