package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/bricks-cloud/bricksllm/internal/provider/openai"
	"github.com/gin-gonic/gin"
	goopenai "github.com/sashabaranov/go-openai"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func logCreateImageRequest(log *zap.Logger, ir *goopenai.ImageRequest, prod, private bool) {
	if prod {
		fields := []zapcore.Field{
			zap.String("model", ir.Model),
			zap.Int("n", ir.N),
			zap.String("quality", ir.Quality),
			zap.String("size", ir.Size),
			zap.String("style", ir.Style),
			zap.String("response_format", ir.ResponseFormat),
			zap.String("user", ir.User),
		}

		if !private && len(ir.Prompt) != 0 {
			fields = append(fields, zap.String("prompt", ir.Prompt))
		}

		log.Info("openai create image request", fields...)
	}
}

func logEditImageRequest(log *zap.Logger, prompt, model string, n int, size, responseFormat, user string, prod, private bool) {
	if prod {
		fields := []zapcore.Field{}

		if !private && len(prompt) != 0 {
			fields = append(fields, zap.String("prompt", prompt))
		}

		if len(model) != 0 {
			fields = append(fields, zap.String("model", model))
		}

		if n != 0 {
			fields = append(fields, zap.Int("n", n))
		}

		if len(size) != 0 {
			fields = append(fields, zap.String("size", size))
		}

		if len(responseFormat) != 0 {
			fields = append(fields, zap.String("response_format", responseFormat))
		}

		if len(user) != 0 {
			fields = append(fields, zap.String("user", user))
		}

		log.Info("openai edit image request", fields...)
	}
}

func logImageVariationsRequest(log *zap.Logger, model string, n int, size, responseFormat, user string, prod bool) {
	if prod {
		fields := []zapcore.Field{}

		if len(model) != 0 {
			fields = append(fields, zap.String("model", model))
		}

		if n != 0 {
			fields = append(fields, zap.Int("n", n))
		}

		if len(size) != 0 {
			fields = append(fields, zap.String("size", size))
		}

		if len(responseFormat) != 0 {
			fields = append(fields, zap.String("response_format", user))
		}

		if len(user) != 0 {
			fields = append(fields, zap.String("user", user))
		}

		log.Info("openai image variations request", fields...)
	}
}

func logImageResponse(log *zap.Logger, data []byte, prod, private bool) {
	if isEventStream(data) {
		if prod {
			log.Info("openai image stream response")
		}
		return
	}

	ir := &goopenai.ImageResponse{}
	err := json.Unmarshal(data, ir)
	if err != nil {
		logError(log, "error when unmarshalling image response", prod, err)
		return
	}

	if prod {
		fields := []zapcore.Field{
			zap.Int64("created", ir.Created),
		}

		if !private && len(ir.Data) != 0 {
			fields = append(fields, zap.Any("data", ir.Data))
		}

		log.Info("openai image response", fields...)
	}
}

func imageResponseMetadataFromBytes(log *zap.Logger, data []byte, prod bool) *openai.ImageResponseMetadata {
	if isEventStream(data) {
		ir, err := imageResponseMetadataFromEventStream(data)
		if err != nil {
			logError(log, "error when parsing image stream response metadata", prod, err)
			return nil
		}
		return ir
	}

	ir := &openai.ImageResponseMetadata{}
	err := json.Unmarshal(data, ir)
	if err != nil {
		logError(log, "error when unmarshalling image response metadata", prod, err)
		return nil
	}
	return ir
}

func isEventStream(data []byte) bool {
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte("event:")) || bytes.HasPrefix(trimmed, []byte("data:"))
}

type imageStreamEvent struct {
	Type    string                     `json:"type"`
	Size    string                     `json:"size,omitempty"`
	Quality string                     `json:"quality,omitempty"`
	Usage   *openai.ImageResponseUsage `json:"usage,omitempty"`
}

// imageResponseMetadataFromEventStream extracts usage from the final
// "image_generation.completed" / "image_edit.completed" SSE event.
func imageResponseMetadataFromEventStream(data []byte) (*openai.ImageResponseMetadata, error) {
	var meta *openai.ImageResponseMetadata
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}

		ev := &imageStreamEvent{}
		if err := json.Unmarshal(payload, ev); err != nil {
			continue
		}
		if !strings.HasSuffix(ev.Type, ".completed") || ev.Usage == nil {
			continue
		}

		meta = &openai.ImageResponseMetadata{
			Size:    ev.Size,
			Quality: ev.Quality,
			Usage:   *ev.Usage,
		}
	}

	if meta == nil {
		return nil, errors.New("completed event with usage is not found in image stream response")
	}
	return meta, nil
}

// imageEditJSONRequest holds the fields of an image edit request needed for
// model checks, logging and cost estimation. Used for both JSON and multipart bodies.
type imageEditJSONRequest struct {
	Prompt         string `json:"prompt"`
	Model          string `json:"model"`
	N              int    `json:"n"`
	Size           string `json:"size"`
	ResponseFormat string `json:"response_format"`
	User           string `json:"user"`
}

// imageRequestBody is an image request body re-encoded by the proxy. Fields hold
// the values read from the body; Body / ContentType are what is sent to OpenAI.
// The forwarded body is produced from the same parse, so the model used for
// pricing is always the model OpenAI receives.
type imageRequestBody struct {
	Body        []byte
	ContentType string
	Fields      map[string]string
}

func (r *imageRequestBody) toImageEditRequest() *imageEditJSONRequest {
	n, _ := strconv.Atoi(r.Fields["n"])
	return &imageEditJSONRequest{
		Prompt:         r.Fields["prompt"],
		Model:          r.Fields["model"],
		N:              n,
		Size:           r.Fields["size"],
		ResponseFormat: r.Fields["response_format"],
		User:           r.Fields["user"],
	}
}

// parseImageRequestBody parses a multipart or JSON image request body and
// re-encodes it in a canonical form. Requests without "model" are rejected.
// A Content-Type that cannot be parsed strictly is rejected: other parsers (OpenAI)
// may still read such a body, while the proxy would see no fields at all.
func parseImageRequestBody(contentType string, body []byte) (*imageRequestBody, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, fmt.Errorf("invalid Content-Type header: %w", err)
	}

	switch mediaType {
	case "multipart/form-data":
		return rebuildMultipartBody(params["boundary"], body)
	case "application/json":
		return rebuildJSONBody(body)
	default:
		return nil, fmt.Errorf("unsupported Content-Type %q", mediaType)
	}
}

var multipartQuoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// rebuildMultipartBody reads every part of a multipart body and writes it into a
// new body with a fresh boundary and canonical part headers. Anything the proxy
// cannot read is rejected instead of being forwarded, so OpenAI cannot see fields
// the proxy did not see.
func rebuildMultipartBody(boundary string, body []byte) (*imageRequestBody, error) {
	if len(boundary) == 0 {
		return nil, errors.New("multipart boundary is missing")
	}

	reader := multipart.NewReader(bytes.NewReader(body), boundary)

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	fields := map[string]string{}
	parts := 0

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("cannot read multipart body: %w", err)
		}
		parts++

		name := part.FormName()
		if len(name) == 0 {
			return nil, errors.New("multipart part without a form field name")
		}

		data, err := io.ReadAll(part)
		if err != nil {
			return nil, fmt.Errorf("cannot read multipart part %q: %w", name, err)
		}

		filename := part.FileName()
		if len(filename) == 0 {
			if _, exists := fields[name]; exists && !strings.HasSuffix(name, "[]") {
				return nil, fmt.Errorf("duplicate multipart field %q", name)
			}
			fields[name] = string(data)

			if err := writer.WriteField(name, string(data)); err != nil {
				return nil, err
			}
			continue
		}

		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
			multipartQuoteEscaper.Replace(name), multipartQuoteEscaper.Replace(filename)))
		partContentType := part.Header.Get("Content-Type")
		if len(partContentType) == 0 {
			partContentType = "application/octet-stream"
		}
		header.Set("Content-Type", partContentType)

		fw, err := writer.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(data); err != nil {
			return nil, err
		}
	}

	if parts == 0 {
		return nil, errors.New("multipart body is empty")
	}

	if err := requireModel(fields); err != nil {
		return nil, err
	}

	if err := writer.Close(); err != nil {
		return nil, err
	}

	return &imageRequestBody{
		Body:        buf.Bytes(),
		ContentType: writer.FormDataContentType(),
		Fields:      fields,
	}, nil
}

// rebuildJSONBody decodes a JSON object and re-encodes it. Keys are matched
// exactly (encoding/json struct decoding is case-insensitive, so {"Model": ...}
// could be priced differently from what OpenAI reads), and duplicate keys collapse
// to the value the proxy read.
func rebuildJSONBody(body []byte) (*imageRequestBody, error) {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("cannot unmarshal json body: %w", err)
	}

	fields := map[string]string{}
	for _, key := range []string{"model", "prompt", "size", "response_format", "user", "quality"} {
		val, ok := raw[key]
		if !ok || string(val) == "null" {
			continue
		}
		var str string
		if err := json.Unmarshal(val, &str); err != nil {
			return nil, fmt.Errorf("field %q must be a string", key)
		}
		fields[key] = str
	}

	if val, ok := raw["n"]; ok && string(val) != "null" {
		var n int
		if err := json.Unmarshal(val, &n); err != nil {
			return nil, errors.New(`field "n" must be an integer`)
		}
		fields["n"] = strconv.Itoa(n)
	}

	if err := requireModel(fields); err != nil {
		return nil, err
	}

	rebuilt, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}

	return &imageRequestBody{
		Body:        rebuilt,
		ContentType: "application/json",
		Fields:      fields,
	}, nil
}

// requireModel rejects a request without a non-empty "model". OpenAI does not
// document which model an endpoint uses when "model" is omitted (the old dall-e-2
// default is retired), so the proxy cannot price such a request.
func requireModel(fields map[string]string) error {
	if len(strings.TrimSpace(fields["model"])) == 0 {
		return errors.New("model is required")
	}
	return nil
}

const rawRequestBodyKey = "raw_request_body"

func setCtxRawRequestBody(ctx *gin.Context, body *imageRequestBody) {
	ctx.Set(rawRequestBodyKey, body)
}

func getCtxRawRequestBody(ctx *gin.Context) (*imageRequestBody, bool) {
	val, exists := ctx.Get(rawRequestBodyKey)
	if !exists {
		return nil, false
	}
	body, ok := val.(*imageRequestBody)
	return body, ok && body != nil
}

const imageResponseMetadataKey = "image_response_metadata"

func setCtxImageResponseMetadata(ctx *gin.Context, imageResponseMeta *openai.ImageResponseMetadata) {
	if imageResponseMeta == nil {
		return
	}
	ctx.Set(imageResponseMetadataKey, imageResponseMeta)
}

func getCtxImageResponseMetadata(ctx *gin.Context) *openai.ImageResponseMetadata {
	usage, exists := ctx.Get(imageResponseMetadataKey)
	if !exists {
		return nil
	}
	meta, ok := usage.(*openai.ImageResponseMetadata)
	if !ok {
		return nil
	}
	return meta
}
