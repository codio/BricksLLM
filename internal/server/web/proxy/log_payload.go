package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"unicode/utf8"
)

// events.request and events.response are JSONB columns, so anything stored
// there must be valid JSON without NUL characters. Otherwise Postgres rejects
// the whole event and it never shows up in usage statistics.

var emptyJSONObject = []byte(`{}`)

type loggedMultipartFile struct {
	Field       string `json:"field"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType,omitempty"`
	Size        int64  `json:"size"`
}

type loggedMultipartRequest struct {
	Fields map[string]string     `json:"fields"`
	Files  []loggedMultipartFile `json:"files,omitempty"`
}

// toLoggableRequestBytes returns body as is when it is valid JSON. Multipart
// bodies are converted into a JSON summary of their form fields and file
// metadata (file contents are dropped). Anything else becomes "{}".
func toLoggableRequestBytes(contentType string, body []byte) []byte {
	if len(body) == 0 {
		return emptyJSONObject
	}

	if json.Valid(body) {
		return body
	}

	mediaType, params, err := mime.ParseMediaType(contentType)
	if err == nil && strings.HasPrefix(mediaType, "multipart/") && len(params["boundary"]) != 0 {
		if bs, err := multipartBodyToJSON(body, params["boundary"]); err == nil {
			return bs
		}
	}

	return emptyJSONObject
}

func multipartBodyToJSON(body []byte, boundary string) ([]byte, error) {
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	logged := loggedMultipartRequest{Fields: map[string]string{}}

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}

		if len(part.FileName()) != 0 {
			size, err := io.Copy(io.Discard, part)
			if err != nil {
				return nil, err
			}

			logged.Files = append(logged.Files, loggedMultipartFile{
				Field:       part.FormName(),
				Filename:    sanitizeJSONString(part.FileName()),
				ContentType: sanitizeJSONString(part.Header.Get("Content-Type")),
				Size:        size,
			})
			continue
		}

		value, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}

		logged.Fields[sanitizeJSONString(part.FormName())] = sanitizeJSONString(string(value))
	}

	return json.Marshal(logged)
}

// toLoggableResponseBytes returns data as is when it is valid JSON, wraps
// UTF-8 text (e.g. transcriptions with response_format=text) into a JSON
// string and replaces binary payloads (e.g. audio) with "{}".
func toLoggableResponseBytes(data []byte) []byte {
	if len(data) == 0 {
		return emptyJSONObject
	}

	if json.Valid(data) {
		return data
	}

	if !utf8.Valid(data) {
		return emptyJSONObject
	}

	bs, err := json.Marshal(sanitizeJSONString(string(data)))
	if err != nil {
		return emptyJSONObject
	}

	return bs
}

// sanitizeJSONString removes NUL characters that Postgres JSONB does not accept.
func sanitizeJSONString(s string) string {
	return strings.ReplaceAll(s, "\x00", "")
}
