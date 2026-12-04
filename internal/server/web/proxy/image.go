package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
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

func isMultipartRequest(c *gin.Context) bool {
	return strings.HasPrefix(c.ContentType(), "multipart/")
}

const rawRequestBodyKey = "raw_request_body"

func setCtxRawRequestBody(ctx *gin.Context, body []byte) {
	ctx.Set(rawRequestBodyKey, body)
}

func getCtxRawRequestBody(ctx *gin.Context) ([]byte, bool) {
	val, exists := ctx.Get(rawRequestBodyKey)
	if !exists {
		return nil, false
	}
	body, ok := val.([]byte)
	return body, ok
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
