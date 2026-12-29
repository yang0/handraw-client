// Package providers calls user-configured OpenAI-compatible image and text
// APIs. Keys come from the OS keyring and are never logged.
package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/settings"
)

type Provider = settings.Provider

func key(p Provider) string {
	k, _ := secrets.Get(secrets.ProviderKey(p.ID))
	return k
}

// NormalizeBaseURL trims whitespace/trailing slashes and strips accidental
// full-endpoint suffixes (such as /chat/completions or /images/generations)
// that users often paste from provider API documentation (#202).
func NormalizeBaseURL(raw string) string {
	base := strings.TrimRight(strings.TrimSpace(raw), "/")
	low := strings.ToLower(base)
	for _, suffix := range []string{
		"/chat/completions",
		"/images/generations",
		"/images/edits",
		"/completions",
		"/models",
	} {
		if strings.HasSuffix(low, suffix) {
			base = strings.TrimRight(base[:len(base)-len(suffix)], "/")
			low = strings.ToLower(base)
			break
		}
	}
	return base
}

func endpoint(p Provider, path string) string {
	base := NormalizeBaseURL(p.BaseURL)
	if !strings.HasSuffix(base, "/v1") && !strings.Contains(base, "/v1/") && !strings.HasSuffix(base, "/openai") {
		// Most relays expose /v1; accept a bare host too.
		if !strings.Contains(strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://"), "/") {
			base += "/v1"
		}
	}
	return base + path
}

type ModelInfo struct {
	ID               string `json:"id"`
	OwnedBy          string `json:"owned_by,omitempty"`
	IsImage          bool   `json:"isImage"`
	IsVision         bool   `json:"isVision"`
	CapabilitySource string `json:"capabilitySource,omitempty"` // "metadata" | "heuristic"
}

var imageHints = []string{
	"image", "dall-e", "dalle", "flux", "stable-diffusion",
	"sdxl", "sd3", "sd-xl", "sd_xl", "sd-1.", "sd-2.",
	"seedream", "jimeng", "kolors", "imagen",
	"midjourney", "mj-", "mj_",
	"ideogram", "recraft", "qwen-image", "hunyuan-image",
	"cogview", "wanx", "nano-banana", "gpt-image",
	"playground-v", "kandinsky", "z-image",
}

var visionHints = []string{
	// OpenAI
	"gpt-4o", "gpt-4.1", "gpt-4.5", "gpt-4-turbo", "gpt-4-vision", "gpt-5",
	// Anthropic
	"claude-3", "claude-4", "claude-sonnet-4", "claude-opus-4", "claude-haiku-4",
	// Google
	"gemini-1.5", "gemini-2", "gemini-2.5", "gemini-3", "gemini-pro-vision", "gemma-3",
	// DeepSeek (v4 / flash-4.x / vl)
	"deepseek-vl", "deepseek-v4", "deepseek-flash-4", "deepseek-4",
	// Qwen
	"qwen-vl", "qwen2-vl", "qwen2.5-vl", "qwen3-vl", "qwen3.5", "qwen-omni", "qvq",
	// GLM
	"glm-4v", "glm-4.1v", "glm-4.5", "glm-4.6", "glm-5",
	// Doubao / Seed / Kimi / Moonshot / Step / MiniMax
	"doubao-vision", "doubao-1.5-vision", "doubao-seed",
	"kimi-vl", "kimi-k2.5", "moonshot-v1-vision",
	"step-1v", "step-1o", "minimax-01", "minimax-vl",
	// Open multimodal families & generic markers
	"internvl", "minicpm-v", "pixtral", "mistral-small-3.1",
	"llama-3.2-11b-vision", "llama-3.2-90b-vision", "llama-4",
	"grok-2-vision", "grok-3", "grok-4",
	"vision", "-vl", "_vl", "multimodal", "omni",
}

func hasModelToken(lowerID, tok string) bool {
	if lowerID == tok {
		return true
	}
	for _, sep := range []string{"/", ":", "-", "_", "."} {
		if strings.HasPrefix(lowerID, tok+sep) || strings.HasSuffix(lowerID, sep+tok) {
			return true
		}
		for _, sep2 := range []string{"-", "_", ".", ":"} {
			if strings.Contains(lowerID, sep+tok+sep2) {
				return true
			}
		}
	}
	return false
}

// LooksImage reports whether a model ID looks like an image generation model.
func LooksImage(id string) bool {
	l := strings.ToLower(strings.TrimSpace(id))
	if l == "" {
		return false
	}
	if strings.Contains(l, "image-to-text") || strings.Contains(l, "image-caption") {
		return false
	}
	for _, h := range imageHints {
		if strings.Contains(l, h) {
			return true
		}
	}
	return false
}

// LooksVision reports whether a non-image-generation model ID looks like a vision-capable model.
func LooksVision(id string) bool {
	if LooksImage(id) {
		return false
	}
	l := strings.ToLower(strings.TrimSpace(id))
	if l == "" {
		return false
	}
	for _, h := range visionHints {
		if strings.Contains(l, h) {
			return true
		}
	}
	for _, tok := range []string{"o1", "o3", "o4"} {
		if hasModelToken(l, tok) {
			return true
		}
	}
	return false
}

func strSliceLower(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.ToLower(strings.TrimSpace(s)))
		}
	}
	return out
}

func sliceHasAny(list []string, targets ...string) bool {
	for _, s := range list {
		for _, t := range targets {
			if s == t || strings.Contains(s, t) {
				return true
			}
		}
	}
	return false
}

// detectModelCapabilities prefers authoritative metadata returned by /v1/models
// (OpenRouter architecture.input_modalities/output_modalities, NewAPI/OneAPI
// capabilities/supported_endpoint_types/type, etc.) and falls back to heuristics.
func detectModelCapabilities(raw map[string]any, id string) (isImage bool, isVision bool, source string) {
	var hasImgMeta, metaImg bool
	var hasVisMeta, metaVis bool

	// 1. OpenRouter / standard multimodal architecture object
	if arch, ok := raw["architecture"].(map[string]any); ok {
		if outs := strSliceLower(arch["output_modalities"]); len(outs) > 0 {
			hasImgMeta = true
			metaImg = sliceHasAny(outs, "image")
		}
		if ins := strSliceLower(arch["input_modalities"]); len(ins) > 0 {
			hasVisMeta = true
			metaVis = sliceHasAny(ins, "image", "vision")
		}
		if modStr, ok := arch["modality"].(string); ok && strings.Contains(modStr, "->") {
			parts := strings.SplitN(strings.ToLower(modStr), "->", 2)
			if !hasVisMeta {
				hasVisMeta = true
				metaVis = strings.Contains(parts[0], "image") || strings.Contains(parts[0], "vision")
			}
			if !hasImgMeta {
				hasImgMeta = true
				metaImg = strings.Contains(parts[1], "image")
			}
		}
	}

	// 2. Top-level input_modalities / output_modalities / modalities
	if !hasImgMeta {
		if outs := strSliceLower(raw["output_modalities"]); len(outs) > 0 {
			hasImgMeta = true
			metaImg = sliceHasAny(outs, "image")
		}
	}
	if !hasVisMeta {
		if ins := strSliceLower(raw["input_modalities"]); len(ins) > 0 {
			hasVisMeta = true
			metaVis = sliceHasAny(ins, "image", "vision")
		} else if mods := strSliceLower(raw["modalities"]); len(mods) > 0 {
			hasVisMeta = true
			metaVis = sliceHasAny(mods, "image", "vision")
		}
	}

	// 3. capabilities map or array (OneAPI / NewAPI / Ollama / Azure / Ark)
	if capsMap, ok := raw["capabilities"].(map[string]any); ok {
		for _, k := range []string{"vision", "image_input", "multimodal"} {
			if b, ok := capsMap[k].(bool); ok {
				hasVisMeta = true
				if b {
					metaVis = true
				}
			}
		}
		for _, k := range []string{"image", "image_generation", "images"} {
			if b, ok := capsMap[k].(bool); ok {
				hasImgMeta = true
				if b {
					metaImg = true
				}
			}
		}
	} else if capsArr := strSliceLower(raw["capabilities"]); len(capsArr) > 0 {
		hasVisMeta = true
		metaVis = sliceHasAny(capsArr, "vision", "image_input", "multimodal")
		if sliceHasAny(capsArr, "image_generation", "text2img", "t2i") {
			hasImgMeta = true
			metaImg = true
		}
	}

	// 4. Top-level explicit vision / supports_vision boolean
	for _, k := range []string{"supports_vision", "vision"} {
		if b, ok := raw[k].(bool); ok {
			hasVisMeta = true
			metaVis = b
		}
	}

	// 5. supported_endpoint_types / endpoint_types (NewAPI / OneAPI)
	eps := strSliceLower(raw["supported_endpoint_types"])
	if len(eps) == 0 {
		eps = strSliceLower(raw["endpoint_types"])
	}
	if len(eps) > 0 && !hasImgMeta {
		hasImgEp := sliceHasAny(eps, "image-generation", "image_generation", "images", "midjourney", "dall-e")
		hasChatEp := sliceHasAny(eps, "openai", "chat", "anthropic", "gemini")
		if hasImgEp && !hasChatEp {
			hasImgMeta = true
			metaImg = true
		}
	}

	// 6. type / model_type / category strings
	for _, k := range []string{"type", "model_type", "category"} {
		if s, ok := raw[k].(string); ok {
			ls := strings.ToLower(strings.TrimSpace(s))
			switch ls {
			case "image", "image_generation", "text2img", "t2i", "img2img":
				hasImgMeta = true
				metaImg = true
			case "vision", "vlm", "multimodal":
				hasVisMeta = true
				metaVis = true
			}
		}
	}

	if hasImgMeta {
		isImage = metaImg
	} else {
		isImage = LooksImage(id)
	}
	if isImage {
		isVision = false
	} else if hasVisMeta {
		isVision = metaVis
	} else {
		isVision = LooksVision(id)
	}

	if hasImgMeta || hasVisMeta {
		source = "metadata"
	} else {
		source = "heuristic"
	}
	return isImage, isVision, source
}

var httpClient = &http.Client{Timeout: 6 * time.Minute}

// ListModels fetches GET /models using the provider's stored API key.
func ListModels(ctx context.Context, p Provider) ([]ModelInfo, error) {
	return ListModelsWithKey(ctx, p, key(p))
}

// ListModelsWithKey fetches GET /models using an explicit API key (may be empty).
// This allows previewing models for a draft provider before saving it.
func ListModelsWithKey(ctx context.Context, p Provider, apiKey string) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint(p, "/models"), nil)
	if err != nil {
		return nil, err
	}
	if k := strings.TrimSpace(apiKey); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	c := &http.Client{Timeout: 30 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接接口：%w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 400 {
		return nil, apiErr(resp.StatusCode, body)
	}
	var out struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("模型列表格式无法识别：%w", err)
	}
	var models []ModelInfo
	for _, m := range out.Data {
		id, _ := m["id"].(string)
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		ownedBy, _ := m["owned_by"].(string)
		isImg, isVis, capSrc := detectModelCapabilities(m, id)
		models = append(models, ModelInfo{
			ID:               id,
			OwnedBy:          ownedBy,
			IsImage:          isImg,
			IsVision:         isVis,
			CapabilitySource: capSrc,
		})
	}
	sort.SliceStable(models, func(i, j int) bool {
		if models[i].IsImage != models[j].IsImage {
			return models[i].IsImage
		}
		return models[i].ID < models[j].ID
	})
	return models, nil
}

// APIError represents a non-2xx HTTP response from a third-party provider (#154).
type APIError struct {
	Status  int
	Code    string
	Message string
	Text    string
}

func (e *APIError) Error() string { return e.Text }

func apiErr(status int, body []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &e)
	msg := e.Error.Message
	if msg == "" {
		msg = e.Message
	}
	if msg == "" {
		msg = strings.TrimSpace(string(body))
		if len(msg) > 300 {
			msg = msg[:300]
		}
	}
	codeStr := ""
	if e.Error.Code != nil {
		codeStr = strings.TrimSpace(fmt.Sprint(e.Error.Code))
	}
	var text string
	switch status {
	case 401, 403:
		text = fmt.Errorf("鉴权失败（%d）：%s", status, msg).Error()
	case 404:
		text = fmt.Errorf("接口或模型不存在（404）：%s", msg).Error()
	case 429:
		text = fmt.Errorf("请求过多或额度不足（429）：%s", msg).Error()
	default:
		text = fmt.Errorf("接口返回 %d：%s", status, msg).Error()
	}
	return &APIError{Status: status, Code: codeStr, Message: msg, Text: text}
}

// RefImage is an image attached to an edit request.
type RefImage struct {
	Name string
	Data []byte
	Mime string
}

type ImageRequest struct {
	Model   string
	Prompt  string
	Size    string // "1024x1024" or "" for auto
	Quality string
	N       int
	Refs    []RefImage
	Mask    *RefImage
}

// Image is one returned image: bytes or a URL to download.
type Image struct {
	Data []byte
	URL  string
}

// RateLimitBackoffBase controls the initial backoff delay for transient HTTP 429 retries (#390).
// Tests may override this value for fast deterministic verification.
var RateLimitBackoffBase = 900 * time.Millisecond

func isPermanentQuota429(body []byte) bool {
	low := strings.ToLower(string(body))
	for _, tok := range []string{
		"insufficient_quota",
		"exceeded your current quota",
		"billing_hard_limit",
		"quota_exceeded",
		"余额不足",
		"配额用尽",
		"额度已用尽",
	} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

func parseRetryAfterDelay(hdr string, attempt int) time.Duration {
	base := RateLimitBackoffBase
	if base <= 0 {
		base = 900 * time.Millisecond
	}
	if s := strings.TrimSpace(hdr); s != "" {
		if secs, err := strconv.ParseFloat(s, 64); err == nil && secs > 0 {
			d := time.Duration(secs * float64(time.Second))
			if d > 8*time.Second {
				d = 8 * time.Second
			}
			return d
		}
	}
	mult := 1.0
	if attempt >= 1 {
		mult = 2.2
	}
	jitter := 1.0 + rand.Float64()*0.25
	d := time.Duration(float64(base) * mult * jitter)
	if d > 8*time.Second {
		d = 8 * time.Second
	}
	return d
}

// doWithRateLimitRetry executes buildReq up to 3 attempts (initial + 2 backoff retries)
// when the upstream relay returns a transient HTTP 429 rate-limit error (#390).
func doWithRateLimitRetry(ctx context.Context, client *http.Client, maxErrBytes int64, buildReq func() (*http.Request, error)) (*http.Response, []byte, error) {
	const maxRetries = 2
	for attempt := 0; ; attempt++ {
		req, err := buildReq()
		if err != nil {
			return nil, nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, nil, err
		}
		if resp.StatusCode != http.StatusTooManyRequests {
			return resp, nil, nil
		}
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBytes))
		retryHdr := resp.Header.Get("Retry-After")
		_ = resp.Body.Close()
		if attempt >= maxRetries || isPermanentQuota429(errBody) || ctx.Err() != nil {
			return resp, errBody, nil
		}
		delay := parseRetryAfterDelay(retryHdr, attempt)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// LooksChatImageModel reports whether a model ID is commonly served via
// multimodal /v1/chat/completions rather than /v1/images/generations (#390).
func LooksChatImageModel(id string) bool {
	l := strings.ToLower(strings.TrimSpace(id))
	if l == "" {
		return false
	}
	for _, h := range []string{
		"nano-banana",
		"gemini-2.0-flash-exp",
		"gemini-2.0-flash-preview-image",
		"gemini-2.5-flash-image",
		"gemini-3-pro-image",
		"gpt-4o-image",
		"gpt-4o-all",
		"grok-2-image",
	} {
		if strings.Contains(l, h) {
			return true
		}
	}
	if strings.Contains(l, "gemini") && strings.Contains(l, "image") {
		return true
	}
	return false
}

func shouldFallbackImagesToChat(model string, err error) bool {
	if err == nil {
		return false
	}
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
			return true
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			if LooksChatImageModel(model) {
				return true
			}
			low := strings.ToLower(ae.Code + " " + ae.Message)
			for _, kw := range []string{
				"chat/completions",
				"not support",
				"unsupported",
				"unknown endpoint",
				"invalid endpoint",
				"route",
				"modality",
			} {
				if strings.Contains(low, kw) {
					return true
				}
			}
		}
	}
	if LooksChatImageModel(model) && strings.Contains(err.Error(), "接口没有返回图片") {
		return true
	}
	return false
}

// GenerateImage calls /images/generations (or /images/edits with refs), or
// /chat/completions for multimodal chat-image relays depending on Provider.ImageProtocol (#390).
func GenerateImage(ctx context.Context, p Provider, r ImageRequest) ([]Image, error) {
	if r.N <= 0 {
		r.N = 1
	}
	proto := p.EffectiveImageProtocol()
	if proto == "chat" {
		return generateImageViaChat(ctx, p, r)
	}
	imgs, err := generateImageViaImagesEndpoint(ctx, p, r)
	if err == nil {
		return imgs, nil
	}
	if proto == "auto" && shouldFallbackImagesToChat(r.Model, err) {
		if chatImgs, chatErr := generateImageViaChat(ctx, p, r); chatErr == nil && len(chatImgs) > 0 {
			return chatImgs, nil
		}
	}
	return nil, err
}

func generateImageViaImagesEndpoint(ctx context.Context, p Provider, r ImageRequest) ([]Image, error) {
	const (
		maxGenErrorBytes = 2 << 20
		maxGenRespBytes  = 64 << 20
	)
	buildReq := func() (*http.Request, error) {
		var req *http.Request
		var err error
		if len(r.Refs) > 0 || r.Mask != nil {
			req, err = editRequest(ctx, p, r)
		} else {
			body := map[string]any{"model": r.Model, "prompt": r.Prompt, "n": r.N}
			if r.Size != "" && r.Size != "auto" {
				body["size"] = r.Size
			}
			if r.Quality != "" && r.Quality != "auto" {
				body["quality"] = r.Quality
			}
			b, _ := json.Marshal(body)
			req, err = http.NewRequestWithContext(ctx, "POST", endpoint(p, "/images/generations"), bytes.NewReader(b))
			if err == nil {
				req.Header.Set("Content-Type", "application/json")
			}
		}
		if err != nil {
			return nil, err
		}
		if k := key(p); k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		return req, nil
	}
	resp, preReadErrBody, err := doWithRateLimitRetry(ctx, httpClient, maxGenErrorBytes, buildReq)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		return nil, fmt.Errorf("请求接口失败：%w", err)
	}
	if preReadErrBody != nil {
		return nil, apiErr(resp.StatusCode, preReadErrBody)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxGenErrorBytes))
		return nil, apiErr(resp.StatusCode, body)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxGenRespBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取生图响应失败：%w", err)
	}
	if int64(len(body)) > maxGenRespBytes {
		return nil, errors.New("接口返回体积超过 64MB 上限")
	}
	var out struct {
		Data []struct {
			B64 string `json:"b64_json"`
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("接口返回无法解析：%w", err)
	}
	var imgs []Image
	for _, d := range out.Data {
		if d.B64 != "" {
			b, err := base64.StdEncoding.DecodeString(d.B64)
			if err != nil {
				return nil, fmt.Errorf("图片数据损坏：%w", err)
			}
			imgs = append(imgs, Image{Data: b})
		} else if d.URL != "" {
			if im, ok, decErr := parseImageStringRef(p.BaseURL, d.URL); decErr != nil {
				return nil, decErr
			} else if ok {
				imgs = append(imgs, im)
			}
		}
	}
	if len(imgs) == 0 {
		return nil, errors.New("接口没有返回图片")
	}
	return imgs, nil
}

func encodeRefAsDataURL(ref RefImage) string {
	if len(ref.Data) == 0 {
		return ""
	}
	mime := strings.TrimSpace(ref.Mime)
	if mime == "" {
		mime = mimeOf(ref.Name)
	}
	// Compact oversized reference attachments (>1.5MB) to <=1536px JPEG so chat-image JSON stays light.
	if len(ref.Data) > 1536*1024 {
		if src, _, err := image.Decode(bytes.NewReader(ref.Data)); err == nil {
			b := src.Bounds()
			w, h := b.Dx(), b.Dy()
			if w > 0 && h > 0 {
				const maxEdge = 1536
				nw, nh := w, h
				if w > maxEdge || h > maxEdge {
					if w >= h {
						nw = maxEdge
						nh = max(1, h*maxEdge/w)
					} else {
						nh = maxEdge
						nw = max(1, w*maxEdge/h)
					}
				}
				dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
				draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
				var buf bytes.Buffer
				if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 86}); err == nil {
					return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
				}
			}
		}
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(ref.Data)
}

var (
	reMarkdownImage = regexp.MustCompile(`!\[[^\]]*\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)`)
	reInlineDataURL = regexp.MustCompile(`data:image/(?:png|jpeg|jpg|webp|gif);base64,[A-Za-z0-9+/=\r\n]+`)
	reBareImageURL  = regexp.MustCompile(`https?://[^\s"'<>)\]]+\.(?:png|jpe?g|webp|gif)(?:\?[^\s"'<>)\]]*)?`)
)

func parseImageStringRef(baseURL, raw string) (Image, bool, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Image{}, false, nil
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "data:image/") {
		if idx := strings.Index(s, ";base64,"); idx > 0 {
			cleanB64 := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(s[idx+len(";base64,"):])
			b, err := base64.StdEncoding.DecodeString(cleanB64)
			if err != nil {
				return Image{}, false, fmt.Errorf("图片数据损坏：%w", err)
			}
			return Image{Data: b}, true, nil
		}
		return Image{}, false, nil
	}
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(s, "/") {
		return Image{URL: ResolveMediaURL(baseURL, s)}, true, nil
	}
	return Image{}, false, nil
}

func extractImagesFromChatPayload(baseURL string, rawBody []byte) ([]Image, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Content any   `json:"content"`
				Images  []any `json:"images"`
			} `json:"message"`
		} `json:"choices"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rawBody, &out); err != nil {
		return nil, fmt.Errorf("接口返回无法解析：%w", err)
	}
	if len(out.Choices) == 0 {
		if out.Error.Message != "" {
			return nil, fmt.Errorf("接口返回错误：%s", out.Error.Message)
		}
		return nil, errors.New("接口没有返回图片")
	}

	var imgs []Image
	seenURL := map[string]bool{}
	appendImg := func(im Image) {
		if len(im.Data) > 0 {
			imgs = append(imgs, im)
			return
		}
		if im.URL != "" && !seenURL[im.URL] {
			seenURL[im.URL] = true
			imgs = append(imgs, im)
		}
	}
	tryObj := func(obj map[string]any) error {
		if b64, ok := obj["b64_json"].(string); ok && strings.TrimSpace(b64) != "" {
			b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
			if err != nil {
				return fmt.Errorf("图片数据损坏：%w", err)
			}
			appendImg(Image{Data: b})
			return nil
		}
		if u, ok := obj["url"].(string); ok && strings.TrimSpace(u) != "" {
			if im, ok, err := parseImageStringRef(baseURL, u); err != nil {
				return err
			} else if ok {
				appendImg(im)
				return nil
			}
		}
		if iu, ok := obj["image_url"].(map[string]any); ok {
			if u, _ := iu["url"].(string); strings.TrimSpace(u) != "" {
				if im, ok, err := parseImageStringRef(baseURL, u); err != nil {
					return err
				} else if ok {
					appendImg(im)
					return nil
				}
			}
		}
		if inl, ok := obj["inline_data"].(map[string]any); ok {
			if d, _ := inl["data"].(string); strings.TrimSpace(d) != "" {
				b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(d))
				if err != nil {
					return fmt.Errorf("图片数据损坏：%w", err)
				}
				appendImg(Image{Data: b})
				return nil
			}
		}
		if t, _ := obj["type"].(string); t == "image" {
			if d, _ := obj["data"].(string); strings.TrimSpace(d) != "" {
				if im, ok, err := parseImageStringRef(baseURL, d); err == nil && ok {
					appendImg(im)
					return nil
				}
				if b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(d)); err == nil {
					appendImg(Image{Data: b})
					return nil
				}
			}
		}
		return nil
	}

	for _, ch := range out.Choices {
		// 1. Structured choices[].message.images[] (OpenRouter / Gemini-compatible gateways)
		for _, rawIm := range ch.Message.Images {
			switch v := rawIm.(type) {
			case string:
				if im, ok, err := parseImageStringRef(baseURL, v); err != nil {
					return nil, err
				} else if ok {
					appendImg(im)
				}
			case map[string]any:
				if err := tryObj(v); err != nil {
					return nil, err
				}
			}
		}
		// 2. Structured choices[].message.content[] array parts
		if parts, ok := ch.Message.Content.([]any); ok {
			for _, pt := range parts {
				if m, ok := pt.(map[string]any); ok {
					if err := tryObj(m); err != nil {
						return nil, err
					}
				}
			}
		}
		// 3. Markdown / inline data URL / direct image URL inside message.content text
		txt := extractContentText(ch.Message.Content)
		if txt == "" {
			continue
		}
		for _, m := range reMarkdownImage.FindAllStringSubmatch(txt, -1) {
			if len(m) > 1 {
				if im, ok, err := parseImageStringRef(baseURL, m[1]); err != nil {
					return nil, err
				} else if ok {
					appendImg(im)
				}
			}
		}
		if len(imgs) == 0 {
			for _, du := range reInlineDataURL.FindAllString(txt, -1) {
				if im, ok, err := parseImageStringRef(baseURL, du); err != nil {
					return nil, err
				} else if ok {
					appendImg(im)
				}
			}
		}
		if len(imgs) == 0 {
			for _, u := range reBareImageURL.FindAllString(txt, -1) {
				if im, ok, err := parseImageStringRef(baseURL, u); err == nil && ok {
					appendImg(im)
				}
			}
		}
	}
	return imgs, nil
}

func generateImageViaChat(ctx context.Context, p Provider, r ImageRequest) ([]Image, error) {
	const (
		maxGenErrorBytes = 2 << 20
		maxGenRespBytes  = 64 << 20
	)
	var userContent any = r.Prompt
	if len(r.Refs) > 0 {
		parts := make([]any, 0, 1+len(r.Refs))
		parts = append(parts, map[string]any{"type": "text", "text": r.Prompt})
		limit := min(6, len(r.Refs))
		for i := 0; i < limit; i++ {
			if du := encodeRefAsDataURL(r.Refs[i]); du != "" {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": du},
				})
			}
		}
		userContent = parts
	}

	callOnce := func(withModalities bool) ([]Image, int, error) {
		payload := map[string]any{
			"model": r.Model,
			"messages": []map[string]any{
				{"role": "user", "content": userContent},
			},
		}
		if withModalities {
			payload["modalities"] = []string{"image", "text"}
		}
		b, _ := json.Marshal(payload)
		resp, preReadErrBody, err := doWithRateLimitRetry(ctx, httpClient, maxGenErrorBytes, func() (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, "POST", endpoint(p, "/chat/completions"), bytes.NewReader(b))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/json")
			if k := key(p); k != "" {
				req.Header.Set("Authorization", "Bearer "+k)
			}
			return req, nil
		})
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil, 0, err
			}
			return nil, 0, fmt.Errorf("请求接口失败：%w", err)
		}
		if preReadErrBody != nil {
			return nil, resp.StatusCode, apiErr(resp.StatusCode, preReadErrBody)
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxGenErrorBytes))
			return nil, resp.StatusCode, apiErr(resp.StatusCode, body)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxGenRespBytes+1))
		if err != nil {
			return nil, resp.StatusCode, fmt.Errorf("读取生图响应失败：%w", err)
		}
		if int64(len(body)) > maxGenRespBytes {
			return nil, resp.StatusCode, errors.New("接口返回体积超过 64MB 上限")
		}
		imgs, err := extractImagesFromChatPayload(p.BaseURL, body)
		return imgs, resp.StatusCode, err
	}

	imgs, _, err := callOnce(false)
	if err != nil {
		return nil, err
	}
	if len(imgs) > 0 {
		return imgs, nil
	}
	// Some multimodal gateways (e.g. OpenRouter) only emit image output when modalities:["image","text"] is explicitly requested.
	if modImgs, _, modErr := callOnce(true); modErr == nil && len(modImgs) > 0 {
		return modImgs, nil
	}
	return nil, errors.New("接口没有返回图片")
}

func editRequest(ctx context.Context, p Provider, r ImageRequest) (*http.Request, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", r.Model)
	_ = w.WriteField("prompt", r.Prompt)
	_ = w.WriteField("n", fmt.Sprint(r.N))
	if r.Size != "" && r.Size != "auto" {
		_ = w.WriteField("size", r.Size)
	}
	if r.Quality != "" && r.Quality != "auto" {
		_ = w.WriteField("quality", r.Quality)
	}
	field := "image"
	if len(r.Refs) > 1 {
		field = "image[]"
	}
	for i, ref := range r.Refs {
		if err := writeFile(w, field, ref, i); err != nil {
			return nil, err
		}
	}
	if r.Mask != nil {
		if err := writeFile(w, "mask", *r.Mask, 0); err != nil {
			return nil, err
		}
	}
	w.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint(p, "/images/edits"), &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req, nil
}

func writeFile(w *multipart.Writer, field string, f RefImage, i int) error {
	name := f.Name
	if name == "" {
		name = fmt.Sprintf("image-%d.png", i)
	}
	mime := f.Mime
	if mime == "" {
		mime = mimeOf(name)
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, field, filepath.Base(name)))
	h.Set("Content-Type", mime)
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = part.Write(f.Data)
	return err
}

func mimeOf(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	}
	return "image/png"
}

const maxDownloadedImageBytes int64 = 64 << 20

// ResolveMediaURL resolves a provider-returned image URL against the provider's
// BaseURL so gateways returning relative paths (e.g. "/v1/media/xxx.webp")
// download cleanly instead of failing with `unsupported protocol scheme ""` (#311).
func ResolveMediaURL(baseURL, rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return ""
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if ref.IsAbs() {
		return ref.String()
	}
	normBase := NormalizeBaseURL(baseURL)
	if normBase == "" {
		return raw
	}
	if !strings.HasSuffix(normBase, "/") {
		normBase += "/"
	}
	base, err := url.Parse(normBase)
	if err != nil || !base.IsAbs() {
		return raw
	}
	return base.ResolveReference(ref).String()
}

// Download fetches an image URL returned by a provider with a strict 64MB cap.
func Download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("下载图片失败：%d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadedImageBytes {
		return nil, errors.New("下载图片体积超过 64MB 上限")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDownloadedImageBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxDownloadedImageBytes {
		return nil, errors.New("下载图片体积超过 64MB 上限")
	}
	return b, nil
}

// DownloadToFile streams a provider image URL directly to dstPath without
// buffering the full image in memory (#180).
func DownloadToFile(ctx context.Context, url, dstPath string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("下载图片失败：%d", resp.StatusCode)
	}
	if resp.ContentLength > maxDownloadedImageBytes {
		return 0, errors.New("下载图片体积超过 64MB 上限")
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, cpErr := io.Copy(out, io.LimitReader(resp.Body, maxDownloadedImageBytes+1))
	closeErr := out.Close()
	if cpErr != nil {
		_ = os.Remove(dstPath)
		return 0, cpErr
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return 0, closeErr
	}
	if n > maxDownloadedImageBytes {
		_ = os.Remove(dstPath)
		return 0, errors.New("下载图片体积超过 64MB 上限")
	}
	return n, nil
}

// ChatMessage is an OpenAI chat message; content may include image parts.
type ChatMessage struct {
	Role       string     `json:"role"`
	Content    any        `json:"content,omitempty"`
	Name       string     `json:"name,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

// ToolDef declares a function tool in OpenAI chat/completions format.
type ToolDef struct {
	Type     string          `json:"type"`
	Function ToolFunctionDef `json:"function"`
}

type ToolFunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}

type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type TokenUsage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	CacheReadTokens  int `json:"cache_read_tokens"`
	CacheWriteTokens int `json:"cache_write_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ChatTurnResult struct {
	Content      string
	ToolCalls    []ToolCall
	FinishReason string
	Usage        *TokenUsage
}

// ChatWithTools calls /chat/completions with optional OpenAI function tools.
func ChatWithTools(ctx context.Context, p Provider, model string, msgs []ChatMessage, tools []ToolDef) (ChatTurnResult, error) {
	return ChatWithToolsCached(ctx, p, model, msgs, tools, "")
}

type tempMode int

const (
	tempModeDefault tempMode = iota // send 0.7 unless model is known fixed-temperature (then omit)
	tempModeOmit                    // omit "temperature" completely
	tempModeOne                     // explicitly send "temperature": 1
)

// shouldOmitDefaultTemperature reports whether a model is known to restrict or
// forbid custom non-1 temperature values (e.g. Kimi coding/reasoning models,
// OpenAI o1/o3/o4/gpt-5, Gemini 4, DeepSeek Reasoner) (#979).
func shouldOmitDefaultTemperature(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndex(m, "/"); idx >= 0 {
		m = m[idx+1:]
	}
	if m == "" {
		return false
	}
	switch {
	case m == "kimi-for-coding", strings.HasPrefix(m, "kimi-for-coding-"),
		strings.HasPrefix(m, "kimi-k2.5"),
		strings.HasPrefix(m, "kimi-k2-thinking"),
		m == "k3", strings.HasPrefix(m, "k3-"), strings.HasPrefix(m, "k3."),
		m == "o1", strings.HasPrefix(m, "o1-"),
		m == "o3", strings.HasPrefix(m, "o3-"),
		m == "o4", strings.HasPrefix(m, "o4-"),
		m == "gpt-5", strings.HasPrefix(m, "gpt-5-"),
		strings.HasPrefix(m, "gemini-4"),
		strings.HasPrefix(m, "deepseek-reasoner"):
		return true
	}
	return false
}

func applyDefaultTemperature(body map[string]any, model string, mode tempMode) {
	switch mode {
	case tempModeOmit:
		return
	case tempModeOne:
		body["temperature"] = 1
	default:
		if !shouldOmitDefaultTemperature(model) {
			body["temperature"] = 0.7
		}
	}
}

func nextTempModeOnError(status int, data []byte, model string, cur tempMode) (tempMode, bool) {
	if status != 400 && status != 422 {
		return cur, false
	}
	low := strings.ToLower(string(data))
	if !strings.Contains(low, "temperature") {
		return cur, false
	}
	looksLikeTempReject := strings.Contains(low, "invalid") ||
		strings.Contains(low, "only 1") ||
		strings.Contains(low, "must be 1") ||
		strings.Contains(low, "must be equal to 1") ||
		strings.Contains(low, "unsupported") ||
		strings.Contains(low, "not allowed") ||
		strings.Contains(low, "not supported") ||
		strings.Contains(low, "allowed for this model") ||
		strings.Contains(low, "fixed") ||
		strings.Contains(low, "cannot be")
	if !looksLikeTempReject {
		return cur, false
	}
	wantsOne := strings.Contains(low, "only 1") ||
		strings.Contains(low, "must be 1") ||
		strings.Contains(low, "must be equal to 1")
	sentCustom := cur == tempModeDefault && !shouldOmitDefaultTemperature(model)
	if sentCustom {
		if wantsOne {
			return tempModeOne, true
		}
		return tempModeOmit, true
	}
	if cur != tempModeOne && wantsOne {
		return tempModeOne, true
	}
	return cur, false
}

// ChatWithToolsCached calls /chat/completions with optional tools and an optional
// prompt_cache_key to maximize upstream relay prompt-cache hits (#61).
// If the relay rejects prompt_cache_key, tools, or default temperature with HTTP 400/422, it gracefully degrades (#979).
func ChatWithToolsCached(ctx context.Context, p Provider, model string, msgs []ChatMessage, tools []ToolDef, cacheKey string) (ChatTurnResult, error) {
	return chatWithToolsCached(ctx, p, model, msgs, tools, cacheKey, tempModeDefault)
}

func chatWithToolsCached(ctx context.Context, p Provider, model string, msgs []ChatMessage, tools []ToolDef, cacheKey string, tMode tempMode) (ChatTurnResult, error) {
	body := map[string]any{"model": model, "messages": msgs}
	applyDefaultTemperature(body, model, tMode)
	if len(tools) > 0 {
		body["tools"] = tools
		body["tool_choice"] = "auto"
	}
	if strings.TrimSpace(cacheKey) != "" {
		body["prompt_cache_key"] = strings.TrimSpace(cacheKey)
	}
	b, _ := json.Marshal(body)
	c := &http.Client{Timeout: 3 * time.Minute}
	resp, preReadErrBody, err := doWithRateLimitRetry(ctx, c, 2<<20, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint(p, "/chat/completions"), bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if k := key(p); k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		return req, nil
	})
	if err != nil {
		return ChatTurnResult{}, fmt.Errorf("请求文字模型失败：%w", err)
	}
	if preReadErrBody != nil {
		return ChatTurnResult{}, apiErr(resp.StatusCode, preReadErrBody)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 400 {
		if resp.StatusCode == 400 || resp.StatusCode == 422 {
			if nextMode, ok := nextTempModeOnError(resp.StatusCode, data, model, tMode); ok {
				return chatWithToolsCached(ctx, p, model, msgs, tools, cacheKey, nextMode)
			}
			if strings.TrimSpace(cacheKey) != "" {
				return chatWithToolsCached(ctx, p, model, msgs, tools, "", tMode)
			}
			if len(tools) > 0 {
				return chatWithToolsCached(ctx, p, model, msgs, nil, "", tMode)
			}
		}
		return ChatTurnResult{}, apiErr(resp.StatusCode, data)
	}
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          any        `json:"content"`
				ReasoningContent string     `json:"reasoning_content"`
				ToolCalls        []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return ChatTurnResult{}, errors.New("文字模型返回无法解析")
	}
	if len(out.Choices) == 0 {
		if out.Error.Message != "" {
			return ChatTurnResult{}, fmt.Errorf("接口返回错误：%s", out.Error.Message)
		}
		return ChatTurnResult{}, errors.New("文字模型返回无法解析")
	}
	ch := out.Choices[0]
	txt := extractContentText(ch.Message.Content)
	if strings.TrimSpace(txt) == "" && strings.TrimSpace(ch.Message.ReasoningContent) != "" && len(ch.Message.ToolCalls) == 0 {
		txt = strings.TrimSpace(ch.Message.ReasoningContent)
	}
	return ChatTurnResult{
		Content:      txt,
		ToolCalls:    ch.Message.ToolCalls,
		FinishReason: ch.FinishReason,
		Usage:        ExtractTokenUsage(out.Usage),
	}, nil
}

// ExtractTokenUsage normalizes OpenAI / DeepSeek / Anthropic-relay usage maps.
func ExtractTokenUsage(usage map[string]any) *TokenUsage {
	if len(usage) == 0 {
		return nil
	}
	intVal := func(m map[string]any, keys ...string) (int, bool) {
		for _, k := range keys {
			if raw, ok := m[k]; ok && raw != nil {
				switch v := raw.(type) {
				case float64:
					return int(v), true
				case int:
					return v, true
				case int64:
					return int(v), true
				}
			}
		}
		return 0, false
	}
	details, _ := usage["prompt_tokens_details"].(map[string]any)
	if len(details) == 0 {
		details, _ = usage["input_tokens_details"].(map[string]any)
	}
	cacheRead, _ := intVal(usage, "prompt_cache_hit_tokens", "cache_read_input_tokens", "cache_read_tokens")
	if cacheRead == 0 && len(details) > 0 {
		cacheRead, _ = intVal(details, "cached_tokens", "cache_read_tokens")
	}
	cacheWrite, _ := intVal(usage, "cache_creation_input_tokens", "cache_write_tokens")
	if cacheWrite == 0 && len(details) > 0 {
		cacheWrite, _ = intVal(details, "cache_creation_tokens")
	}
	var uncached int
	if miss, ok := intVal(usage, "prompt_cache_miss_tokens"); ok {
		uncached = miss
	} else if pt, ok := intVal(usage, "prompt_tokens"); ok {
		uncached = pt - cacheRead - cacheWrite
		if uncached < 0 {
			uncached = 0
		}
	} else if it, ok := intVal(usage, "input_tokens"); ok {
		uncached = it
	}
	outTok, _ := intVal(usage, "completion_tokens", "output_tokens")
	tot, _ := intVal(usage, "total_tokens")
	if tot == 0 {
		tot = uncached + cacheRead + cacheWrite + outTok
	}
	if tot == 0 && cacheRead == 0 && outTok == 0 {
		return nil
	}
	return &TokenUsage{
		InputTokens:      uncached,
		OutputTokens:     outTok,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
		TotalTokens:      tot,
	}
}

// ChatOptions configures optional parameters for OpenAI-compatible /chat/completions calls (#401, #437, #439).
type ChatOptions struct {
	JSONMode  bool
	MaxTokens int
	Tools     []ToolDef
	OnDelta   func(delta string)
	tempMode  tempMode
}

// ChatResult holds the assistant text reply, optional native tool calls, finish reason, and token usage (#401, #437, #439).
type ChatResult struct {
	Text         string
	ToolCalls    []ToolCall
	FinishReason string
	Usage        *TokenUsage
}

// Chat calls /chat/completions and returns the text reply.
func Chat(ctx context.Context, p Provider, model string, msgs []ChatMessage, jsonMode bool) (string, error) {
	res, err := ChatWithOptions(ctx, p, model, msgs, ChatOptions{JSONMode: jsonMode})
	return res.Text, err
}

func looksLikeStreamedToolCallPrefix(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return false
	}
	return strings.Contains(low, `"tool_calls"`) ||
		strings.Contains(low, `"toolcalls"`) ||
		strings.Contains(low, `dsml`) ||
		strings.Contains(low, `<tool_call`) ||
		strings.Contains(low, `<function_calls`) ||
		strings.Contains(low, `<|tool`) ||
		strings.Contains(low, `<｜tool`)
}

func mightStartStreamedToolCall(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return true
	}
	return strings.HasPrefix(t, "{") ||
		strings.HasPrefix(t, "```") ||
		strings.HasPrefix(t, "<")
}

func parseChatCompletionJSON(data []byte) (ChatResult, error) {
	var out struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          any        `json:"content"`
				ReasoningContent string     `json:"reasoning_content"`
				ToolCalls        []ToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return ChatResult{}, errors.New("文字模型返回无法解析")
	}
	if len(out.Choices) == 0 {
		if out.Error.Message != "" {
			return ChatResult{}, fmt.Errorf("接口返回错误：%s", out.Error.Message)
		}
		return ChatResult{}, errors.New("文字模型返回无法解析")
	}
	toolCalls := out.Choices[0].Message.ToolCalls
	txt := extractContentText(out.Choices[0].Message.Content)
	if len(toolCalls) == 0 && strings.TrimSpace(txt) == "" && strings.TrimSpace(out.Choices[0].Message.ReasoningContent) != "" {
		txt = strings.TrimSpace(out.Choices[0].Message.ReasoningContent)
	}
	return ChatResult{
		Text:         txt,
		ToolCalls:    toolCalls,
		FinishReason: strings.TrimSpace(out.Choices[0].FinishReason),
		Usage:        ExtractTokenUsage(out.Usage),
	}, nil
}

func chatStreamWithOptions(ctx context.Context, p Provider, model string, msgs []ChatMessage, opts ChatOptions, includeUsage bool) (ChatResult, error) {
	body := map[string]any{
		"model":    model,
		"messages": msgs,
		"stream":   true,
	}
	applyDefaultTemperature(body, model, opts.tempMode)
	if includeUsage {
		body["stream_options"] = map[string]any{"include_usage": true}
	}
	if opts.MaxTokens > 0 {
		body["max_tokens"] = opts.MaxTokens
	}
	if len(opts.Tools) > 0 {
		body["tools"] = opts.Tools
		body["tool_choice"] = "auto"
	}
	b, _ := json.Marshal(body)
	c := &http.Client{Timeout: 4 * time.Minute}
	resp, preReadErrBody, err := doWithRateLimitRetry(ctx, c, 2<<20, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint(p, "/chat/completions"), bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if k := key(p); k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		return req, nil
	})
	if err != nil {
		return ChatResult{}, fmt.Errorf("请求文字模型失败：%w", err)
	}
	if preReadErrBody != nil {
		return ChatResult{}, apiErr(resp.StatusCode, preReadErrBody)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if resp.StatusCode == 400 || resp.StatusCode == 422 {
			if nextMode, ok := nextTempModeOnError(resp.StatusCode, data, model, opts.tempMode); ok {
				nextOpts := opts
				nextOpts.tempMode = nextMode
				return chatStreamWithOptions(ctx, p, model, msgs, nextOpts, includeUsage)
			}
			low := strings.ToLower(string(data))
			if includeUsage && (strings.Contains(low, "stream_options") || strings.Contains(low, "include_usage")) {
				return chatStreamWithOptions(ctx, p, model, msgs, opts, false)
			}
			if len(opts.Tools) > 0 && (strings.Contains(low, "tool") || strings.Contains(low, "function")) {
				nextOpts := opts
				nextOpts.Tools = nil
				return chatStreamWithOptions(ctx, p, model, msgs, nextOpts, includeUsage)
			}
			if opts.MaxTokens > 0 && (strings.Contains(low, "max_tokens") || strings.Contains(low, "max_completion_tokens") || strings.Contains(low, "token")) {
				nextOpts := opts
				nextOpts.MaxTokens = 0
				return chatStreamWithOptions(ctx, p, model, msgs, nextOpts, includeUsage)
			}
			if includeUsage {
				return chatStreamWithOptions(ctx, p, model, msgs, opts, false)
			}
			// Fallback gracefully to non-streaming when relay does not support SSE streaming.
			nonStreamOpts := opts
			nonStreamOpts.OnDelta = nil
			res, fbErr := ChatWithOptions(ctx, p, model, msgs, nonStreamOpts)
			if fbErr == nil && opts.OnDelta != nil && len(res.ToolCalls) == 0 && res.Text != "" && !looksLikeStreamedToolCallPrefix(res.Text) {
				opts.OnDelta(res.Text)
			}
			return res, fbErr
		}
		return ChatResult{}, apiErr(resp.StatusCode, data)
	}

	// Some relays ignore stream:true and return a regular application/json body.
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.Contains(ct, "application/json") {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		res, err := parseChatCompletionJSON(data)
		if err == nil && opts.OnDelta != nil && len(res.ToolCalls) == 0 && res.Text != "" && !looksLikeStreamedToolCallPrefix(res.Text) {
			opts.OnDelta(res.Text)
		}
		return res, err
	}

	var (
		contentBuf     strings.Builder
		reasoningBuf   strings.Builder
		pendingBuf     strings.Builder
		streamFlushed  bool
		suppressStream bool
		finishReason   string
		usage          *TokenUsage
	)
	type tcBuilder struct {
		id   string
		typ  string
		name string
		args strings.Builder
	}
	tcByIndex := map[int]*tcBuilder{}
	var tcOrder []int

	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	for {
		line, rErr := reader.ReadString('\n')
		if rErr != nil && rErr != io.EOF {
			if ctx.Err() != nil {
				return ChatResult{}, ctx.Err()
			}
			return ChatResult{}, fmt.Errorf("读取流式响应失败：%w", rErr)
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
			if payload == "[DONE]" {
				break
			}
			if payload != "" {
				var chunk struct {
					Choices []struct {
						FinishReason string `json:"finish_reason"`
						Delta        struct {
							Content          string `json:"content"`
							ReasoningContent string `json:"reasoning_content"`
							ToolCalls        []struct {
								Index    int    `json:"index"`
								ID       string `json:"id"`
								Type     string `json:"type"`
								Function struct {
									Name      string `json:"name"`
									Arguments string `json:"arguments"`
								} `json:"function"`
							} `json:"tool_calls"`
						} `json:"delta"`
					} `json:"choices"`
					Usage map[string]any `json:"usage"`
				}
				if json.Unmarshal([]byte(payload), &chunk) == nil {
					if u := ExtractTokenUsage(chunk.Usage); u != nil {
						usage = u
					}
					if len(chunk.Choices) > 0 {
						ch := chunk.Choices[0]
						if fr := strings.TrimSpace(ch.FinishReason); fr != "" {
							finishReason = fr
						}
						if len(ch.Delta.ToolCalls) > 0 {
							suppressStream = true
							for _, dtc := range ch.Delta.ToolCalls {
								b, exists := tcByIndex[dtc.Index]
								if !exists {
									b = &tcBuilder{typ: "function"}
									tcByIndex[dtc.Index] = b
									tcOrder = append(tcOrder, dtc.Index)
								}
								if dtc.ID != "" {
									b.id = dtc.ID
								}
								if dtc.Type != "" {
									b.typ = dtc.Type
								}
								if dtc.Function.Name != "" {
									b.name += dtc.Function.Name
								}
								if dtc.Function.Arguments != "" {
									b.args.WriteString(dtc.Function.Arguments)
								}
							}
						}
						if ch.Delta.ReasoningContent != "" {
							reasoningBuf.WriteString(ch.Delta.ReasoningContent)
						}
						if ch.Delta.Content != "" {
							contentBuf.WriteString(ch.Delta.Content)
							if opts.OnDelta != nil && !suppressStream {
								if streamFlushed {
									opts.OnDelta(ch.Delta.Content)
								} else {
									pendingBuf.WriteString(ch.Delta.Content)
									cur := pendingBuf.String()
									if looksLikeStreamedToolCallPrefix(cur) {
										suppressStream = true
									} else if !mightStartStreamedToolCall(cur) || len(cur) >= 84 {
										streamFlushed = true
										opts.OnDelta(cur)
										pendingBuf.Reset()
									}
								}
							}
						}
					}
				}
			}
		}
		if rErr == io.EOF {
			break
		}
	}

	sort.Ints(tcOrder)
	var toolCalls []ToolCall
	for _, idx := range tcOrder {
		b := tcByIndex[idx]
		if b == nil || strings.TrimSpace(b.name) == "" {
			continue
		}
		typ := b.typ
		if typ == "" {
			typ = "function"
		}
		id := b.id
		if id == "" {
			id = fmt.Sprintf("call_%d", idx)
		}
		toolCalls = append(toolCalls, ToolCall{
			ID:   id,
			Type: typ,
			Function: ToolCallFunction{
				Name:      b.name,
				Arguments: b.args.String(),
			},
		})
	}

	txt := contentBuf.String()
	if len(toolCalls) == 0 && strings.TrimSpace(txt) == "" && strings.TrimSpace(reasoningBuf.String()) != "" {
		txt = strings.TrimSpace(reasoningBuf.String())
		if opts.OnDelta != nil && !suppressStream && !streamFlushed && !looksLikeStreamedToolCallPrefix(txt) {
			opts.OnDelta(txt)
			streamFlushed = true
		}
	} else if opts.OnDelta != nil && !suppressStream && !streamFlushed && len(toolCalls) == 0 && pendingBuf.Len() > 0 {
		rem := pendingBuf.String()
		if !looksLikeStreamedToolCallPrefix(rem) {
			opts.OnDelta(rem)
		}
	}

	return ChatResult{
		Text:         txt,
		ToolCalls:    toolCalls,
		FinishReason: finishReason,
		Usage:        usage,
	}, nil
}

// ChatWithOptions calls /chat/completions with optional JSON mode, max_tokens,
// native function tools, and SSE streaming (when OnDelta is set and JSONMode is false),
// returning text, tool_calls, finish_reason, and normalized usage with automatic 400/422 relay fallbacks (#401, #437, #439).
func ChatWithOptions(ctx context.Context, p Provider, model string, msgs []ChatMessage, opts ChatOptions) (ChatResult, error) {
	if opts.OnDelta != nil && !opts.JSONMode {
		return chatStreamWithOptions(ctx, p, model, msgs, opts, true)
	}
	body := map[string]any{"model": model, "messages": msgs}
	applyDefaultTemperature(body, model, opts.tempMode)
	if opts.JSONMode {
		body["response_format"] = map[string]string{"type": "json_object"}
	}
	if opts.MaxTokens > 0 {
		body["max_tokens"] = opts.MaxTokens
	}
	if len(opts.Tools) > 0 {
		body["tools"] = opts.Tools
		body["tool_choice"] = "auto"
	}
	b, _ := json.Marshal(body)
	c := &http.Client{Timeout: 3 * time.Minute}
	resp, preReadErrBody, err := doWithRateLimitRetry(ctx, c, 2<<20, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint(p, "/chat/completions"), bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if k := key(p); k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		return req, nil
	})
	if err != nil {
		return ChatResult{}, fmt.Errorf("请求文字模型失败：%w", err)
	}
	if preReadErrBody != nil {
		return ChatResult{}, apiErr(resp.StatusCode, preReadErrBody)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if resp.StatusCode >= 400 {
		if nextMode, ok := nextTempModeOnError(resp.StatusCode, data, model, opts.tempMode); ok {
			nextOpts := opts
			nextOpts.tempMode = nextMode
			return ChatWithOptions(ctx, p, model, msgs, nextOpts)
		}
		// Some relays reject response_format, max_tokens, or tools (e.g. reasoning models expecting
		// max_completion_tokens or relays without native function calling); gracefully degrade (#401, #437).
		// Do not retry parameter fallbacks when the upstream error is an image-count limit (#501).
		low := strings.ToLower(string(data))
		isImageLimitErr := strings.Contains(low, "too_many_images") ||
			strings.Contains(low, "too many images") ||
			strings.Contains(low, "张图片")
		if !isImageLimitErr && (opts.JSONMode || opts.MaxTokens > 0 || len(opts.Tools) > 0) && (resp.StatusCode == 400 || resp.StatusCode == 422) {
			nextOpts := opts
			changed := false
			if len(opts.Tools) > 0 && (strings.Contains(low, "tool") || strings.Contains(low, "function")) {
				nextOpts.Tools = nil
				changed = true
			} else if opts.MaxTokens > 0 && (strings.Contains(low, "max_tokens") || strings.Contains(low, "max_completion_tokens") || strings.Contains(low, "token")) {
				nextOpts.MaxTokens = 0
				changed = true
			} else if opts.JSONMode {
				nextOpts.JSONMode = false
				changed = true
			} else if len(opts.Tools) > 0 {
				nextOpts.Tools = nil
				changed = true
			} else if opts.MaxTokens > 0 {
				nextOpts.MaxTokens = 0
				changed = true
			}
			if changed {
				return ChatWithOptions(ctx, p, model, msgs, nextOpts)
			}
		}
		return ChatResult{}, apiErr(resp.StatusCode, data)
	}
	return parseChatCompletionJSON(data)
}

func extractContentText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if txt, ok := m["text"].(string); ok {
				sb.WriteString(txt)
			}
		}
		return sb.String()
	}
	return ""
}

// SizeForRatio maps an aspect ratio to a common OpenAI image size.
func SizeForRatio(ratio string) string {
	switch ratio {
	case "1:1":
		return "1024x1024"
	case "3:4", "2:3", "9:16", "4:5":
		return "1024x1536"
	case "4:3", "3:2", "16:9", "2.35:1", "21:9", "5:4":
		return "1536x1024"
	}
	return "auto"
}

// SizeForRatioAndResolution maps aspect ratio + resolution tier (1k/2k/4k) to
// pixel dimensions for BYOK OpenAI-compatible image providers (#218).
func SizeForRatioAndResolution(ratio, resolution string) string {
	res := strings.ToLower(strings.TrimSpace(resolution))
	switch res {
	case "4k":
		switch ratio {
		case "1:1":
			return "4096x4096"
		case "2:3":
			return "2730x4096"
		case "3:2":
			return "4096x2730"
		case "3:4", "4:5":
			return "3072x4096"
		case "4:3", "5:4":
			return "4096x3072"
		case "16:9":
			return "4096x2304"
		case "9:16":
			return "2304x4096"
		case "2.35:1", "21:9":
			return "4096x1744"
		default:
			return "4096x4096"
		}
	case "2k":
		switch ratio {
		case "1:1":
			return "2048x2048"
		case "2:3":
			return "1365x2048"
		case "3:2":
			return "2048x1365"
		case "3:4", "4:5":
			return "1536x2048"
		case "4:3", "5:4":
			return "2048x1536"
		case "16:9":
			return "2048x1152"
		case "9:16":
			return "1152x2048"
		case "2.35:1", "21:9":
			return "2560x1088"
		default:
			return "2048x2048"
		}
	default:
		return SizeForRatio(ratio)
	}
}
