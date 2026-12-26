package llmproxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// Picture generation. The bots ask for a picture with a prompt and
// nothing else; everything that costs money or could lead somewhere is
// decided here, in the container that holds the key:
//
//   - the model is the server's (Config.ImageModel), never the caller's;
//   - one picture per request, one request at a time;
//   - no address goes in and none comes out: the upstream request holds
//     the prompt as text, and only a picture that came back inline
//     (a data: URL) is taken, decoded and encoded again (as JPEG or
//     PNG), so what is handed on is pixels this program produced;
//   - pictures per day and the day's money are capped (Limits).
//
// The same path serves the owner's "profile picture from a prompt"
// (GenerateImage, called by the API), so there is one cap for both.

const (
	// ImagePath is the proxy's own route for pictures.
	ImagePath = "/images/generate"
	// MaxImagePrompt bounds the prompt, in characters.
	MaxImagePrompt = 4000
	// maxImageAnswer bounds what is read from the provider. A picture
	// is a megabyte or two as base64, and Gemini adds about as much of
	// "encrypted reasoning" that nobody here reads.
	maxImageAnswer = 32 << 20
	// imageTimeout is the whole request; pictures take 3 to 20 seconds.
	imageTimeout = 2 * time.Minute
	// imageEstimateUSD and imageEstimateTokens are charged when the
	// answer names no cost or usage: a little over what a 1024 pixel
	// picture of the default model costs.
	imageEstimateUSD    = 0.04
	imageEstimateTokens = 1300
)

// aspects are the shapes a picture can be asked in, by their plain
// names, with the ratio the provider is told.
var aspects = map[string]string{"square": "1:1", "landscape": "4:3", "portrait": "3:4", "wide": "16:9", "tall": "9:16"}

// Aspects lists the names in the order they are documented.
var Aspects = []string{"square", "landscape", "portrait", "wide", "tall"}

// ImageError is a refusal in words for the model or the person who
// asked, with a code for programs: bad_request, image_limit,
// cost_limit, budget, refused, busy, upstream.
type ImageError struct {
	Code    string
	Status  int
	Message string
}

func (e *ImageError) Error() string { return e.Message }

func imageErr(status int, code, format string, args ...any) *ImageError {
	return &ImageError{Code: code, Status: status, Message: fmt.Sprintf(format, args...)}
}

// ImageInfo is the state of picture generation, for /api/info.
type ImageInfo struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model"`
	Used    int64  `json:"used"`  // pictures made today
	Limit   int64  `json:"limit"` // per day; 0: no cap
}

// Images reports whether pictures can be made, with which model, and
// how many were made today.
func (p *Proxy) Images() ImageInfo {
	return ImageInfo{Enabled: p.imageModel != "", Model: p.imageModel, Used: p.Usage().Images, Limit: p.limits.Images}
}

// ratio turns what a caller wrote for the shape into the provider's
// ratio. Forgiving in spelling ("Square", "16:9"), not in meaning.
func ratio(aspect string) (string, bool) {
	a := strings.ToLower(strings.TrimSpace(aspect))
	if a == "" {
		return aspects["square"], true
	}
	if r, ok := aspects[a]; ok {
		return r, true
	}
	for _, r := range aspects {
		if a == r {
			return r, true
		}
	}
	return "", false
}

// serveImage is POST /images/generate for the agent container.
func (p *Proxy) serveImage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
		Aspect string `json:"aspect"`
	}
	// Whatever else the body holds (a model, a count, an address) is
	// not read, let alone sent on.
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		refuseImage(w, imageErr(http.StatusBadRequest, "bad_request", `Send JSON like {"prompt":"a red bicycle","aspect":"square"}.`))
		return
	}
	data, mime, err := p.GenerateImage(r.Context(), body.Prompt, body.Aspect)
	if err != nil {
		refuseImage(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"mime": mime, "data": base64.StdEncoding.EncodeToString(data)})
}

func refuseImage(w http.ResponseWriter, err error) {
	ie, ok := err.(*ImageError)
	if !ok {
		ie = imageErr(http.StatusInternalServerError, "upstream", "The picture could not be made.")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(ie.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": ie.Message, "code": ie.Code}})
}

// GenerateImage makes one picture and returns it with its type,
// image/jpeg or image/png. Errors are *ImageError. It waits for a
// request in flight to finish (pictures are made one at a time) for as
// long as ctx allows.
func (p *Proxy) GenerateImage(ctx context.Context, prompt, aspect string) ([]byte, string, error) {
	if p.imageModel == "" {
		return nil, "", imageErr(http.StatusForbidden, "images_off", "Picture generation is switched off on this server.")
	}
	prompt = strings.TrimSpace(prompt)
	shape, ok := ratio(aspect)
	switch {
	case prompt == "":
		return nil, "", imageErr(http.StatusBadRequest, "bad_request", "The prompt is empty: describe the picture in a sentence.")
	case len([]rune(prompt)) > MaxImagePrompt:
		return nil, "", imageErr(http.StatusBadRequest, "bad_request", "The prompt is longer than %d characters: describe the picture more briefly.", MaxImagePrompt)
	case !ok:
		return nil, "", imageErr(http.StatusBadRequest, "bad_request", "The aspect is one of: %s.", strings.Join(Aspects, ", "))
	}
	ctx, cancel := context.WithTimeout(ctx, imageTimeout)
	defer cancel()
	select {
	case p.imageSlot <- struct{}{}:
		defer func() { <-p.imageSlot }()
	case <-ctx.Done():
		return nil, "", imageErr(http.StatusTooManyRequests, "busy", "Another picture is being made right now. Try again in a minute.")
	}
	if err := p.admitImage(); err != nil {
		return nil, "", err
	}
	pic, err := p.askImage(ctx, prompt, shape)
	p.settleImage(err == nil, pic.tokens, pic.cost)
	return pic.data, pic.mime, err
}

// picture is the outcome of one upstream request: the picture, and
// what the answer said it used (tokens 0 and cost -1 when it said
// nothing).
type picture struct {
	data   []byte
	mime   string
	tokens int64
	cost   float64
}

// admitImage counts a picture before it is asked for, or says which cap
// is reached. Counted first and given back on failure (settleImage):
// a crash between the provider's answer and the count must not leave
// a paid picture uncounted.
func (p *Proxy) admitImage() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	reset := p.resetText()
	switch {
	case p.limits.Images > 0 && p.combinedLocked().Images >= p.limits.Images:
		return imageErr(http.StatusTooManyRequests, "image_limit",
			"The daily limit of %d pictures is used up. New pictures can be made again %s.", p.limits.Images, reset)
	case p.limits.CostUSD > 0 && p.combinedLocked().CostUSD >= p.limits.CostUSD:
		return imageErr(http.StatusTooManyRequests, "cost_limit",
			"The daily spending limit of this server is reached. New pictures can be made again %s.", reset)
	case p.limits.Requests > 0 && p.combinedLocked().Requests >= p.limits.Requests:
		return imageErr(http.StatusTooManyRequests, "budget",
			"The daily budget of this server is used up. New pictures can be made again %s.", reset)
	}
	p.usage.Images++
	p.usage.Requests++
	p.saveLocked()
	return nil
}

// resetText says when the day's counts start again, for a refusal: the
// model repeats it to the user, so it is a sentence part, not a time
// stamp. The day is UTC's, as everywhere in this package.
func (p *Proxy) resetText() string {
	now := p.now().UTC()
	left := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC).Sub(now).Round(time.Minute)
	return fmt.Sprintf("after midnight UTC (in %d h %d min)", int(left.Hours()), int(left.Minutes())%60)
}

// settleImage ends a picture request. A picture that was not made is
// taken off the count again; one that was is charged what the provider
// said, or the estimate.
func (p *Proxy) settleImage(made bool, tokens int64, cost float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rollLocked()
	defer p.saveLocked()
	if !made {
		p.usage.Images = max(0, p.usage.Images-1)
		// A refusal may still have been billed; what it said is counted.
		p.addCostLocked(max(0, cost))
		return
	}
	if tokens <= 0 {
		tokens = imageEstimateTokens
	}
	if cost < 0 {
		cost = imageEstimateUSD
	}
	p.usage.Tokens += tokens
	p.addCostLocked(cost)
}

// imageAnswer is the part of a chat completion that is read.
type imageAnswer struct {
	Choices []struct {
		Message struct {
			Content json.RawMessage `json:"content"`
			Refusal string          `json:"refusal"`
			Images  []struct {
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"images"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		TotalTokens int64    `json:"total_tokens"`
		Cost        *float64 `json:"cost"`
	} `json:"usage"`
}

// imageRequest is the upstream body. It is built here from a prompt
// and a ratio and nothing else, which is the whole guarantee: there is
// no field of the caller's that could name a model, a count or a URL.
func (p *Proxy) imageRequest(prompt, shape string) []byte {
	body, _ := json.Marshal(map[string]any{
		"model":        p.imageModel,
		"modalities":   []string{"image", "text"},
		"messages":     []map[string]string{{"role": "user", "content": "Generate one picture. " + prompt}},
		"image_config": map[string]string{"aspect_ratio": shape},
		"usage":        map[string]bool{"include": true},
	})
	return body
}

// askImage sends the request and reads the answer. A failure still
// carries the cost the answer named, if it named one.
func (p *Proxy) askImage(ctx context.Context, prompt, shape string) (picture, error) {
	none := picture{cost: -1}
	unreadable := imageErr(http.StatusBadGateway, "upstream", "The image service sent an answer that could not be read. Try again.")
	up := p.upstreams["openrouter"]
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, up.base.String()+chatPath, bytes.NewReader(p.imageRequest(prompt, shape)))
	if err != nil {
		return none, imageErr(http.StatusInternalServerError, "upstream", "The picture could not be asked for.")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+up.key)
	req.Header.Set("User-Agent", "assistants")
	resp, err := p.imageHTTP.Do(req)
	if err != nil {
		log.Printf("llmproxy: image upstream: %v", err)
		return none, imageErr(http.StatusBadGateway, "upstream", "The image service did not answer in time. Try again in a minute.")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxImageAnswer+1))
	if err != nil || len(raw) > maxImageAnswer {
		return none, unreadable
	}
	if resp.StatusCode != http.StatusOK {
		return none, upstreamRefusal(resp.StatusCode, raw)
	}
	var answer imageAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return none, unreadable
	}
	pic := picture{tokens: answer.Usage.TotalTokens, cost: -1}
	if answer.Usage.Cost != nil && *answer.Usage.Cost >= 0 {
		pic.cost = *answer.Usage.Cost
	}
	pic.data, pic.mime, err = pictureOf(&answer)
	return pic, err
}

// upstreamRefusal words a failed upstream request. The provider's own
// text is logged, not passed on: it is written for the key's owner.
func upstreamRefusal(status int, raw []byte) *ImageError {
	log.Printf("llmproxy: image upstream: HTTP %d: %.300s", status, raw)
	switch status {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusUnprocessableEntity:
		return imageErr(http.StatusUnprocessableEntity, "refused",
			"The image service refused this prompt. Describe the picture differently, or tell the user it cannot be made.")
	}
	return imageErr(http.StatusBadGateway, "upstream", "The image service answered with an error. Try again in a minute.")
}

// pictureOf takes the one picture out of an answer and encodes it
// anew. Only an inline picture counts: an address would have to be
// fetched, and the proxy fetches nothing a model names.
func pictureOf(a *imageAnswer) ([]byte, string, error) {
	refused := imageErr(http.StatusUnprocessableEntity, "refused",
		"The image model made no picture for this prompt. Describe the picture differently, or tell the user it cannot be made.")
	if len(a.Choices) == 0 || len(a.Choices[0].Message.Images) == 0 {
		return nil, "", refused
	}
	url := a.Choices[0].Message.Images[0].ImageURL.URL
	head, b64, ok := strings.Cut(url, ";base64,")
	if !ok || !strings.HasPrefix(head, "data:image/") {
		return nil, "", refused
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, "", refused
	}
	out, mime, err := reencode(raw)
	if err != nil {
		return nil, "", imageErr(http.StatusBadGateway, "upstream", "The image service sent something that is not a picture. Try again.")
	}
	return out, mime, nil
}

// reencode decodes a PNG, JPEG or WebP and encodes it again: a JPEG as
// JPEG (the image models answer with photographs, which as PNG are ten
// times the size), anything else as PNG. It returns the bytes and their
// type.
func reencode(raw []byte) ([]byte, string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", err
	}
	if (format != "png" && format != "jpeg" && format != "webp") || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return nil, "", fmt.Errorf("not a picture this server takes: %s %dx%d", format, cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", err
	}
	var out bytes.Buffer
	if format == "jpeg" {
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 92})
		return out.Bytes(), "image/jpeg", err
	}
	err = png.Encode(&out, img)
	return out.Bytes(), "image/png", err
}
