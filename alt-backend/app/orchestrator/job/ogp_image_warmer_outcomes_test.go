package job

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"alt/domain"
	"alt/orchestrator/gateway/image_proxy_gateway"
	"alt/orchestrator/usecase/image_proxy_usecase"
	"alt/utils/image_proxy"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	allowedHost     = "images.example.com"
	unknownHost     = "elsewhere.example.net"
	undecodableBody = "<!doctype html><title>not an image</title>"
)

// warmerWorld is everything the warmer talks to, held in memory: the origins,
// the cache table, and the unwarmed list that follows from the two.
type warmerWorld struct {
	listed   []string
	origin   map[string]any // []byte body, or error
	cache    map[string]bool
	saveErr  error
	requests map[string]int
}

func newWarmerWorld() *warmerWorld {
	return &warmerWorld{origin: map[string]any{}, cache: map[string]bool{}, requests: map[string]int{}}
}

func (w *warmerWorld) serve(answer any, urls ...string) {
	for _, u := range urls {
		w.listed = append(w.listed, u)
		w.origin[u] = answer
	}
}

func (w *warmerWorld) FetchUnwarmedOgImageURLs(_ context.Context, limit int) ([]string, error) {
	var out []string
	for _, u := range w.listed {
		if !w.cache[image_proxy.URLHash(u)] && len(out) < limit {
			out = append(out, u)
		}
	}
	return out, nil
}

func (w *warmerWorld) FetchImage(_ context.Context, u *url.URL, _ *domain.ImageFetchOptions) (*domain.ImageFetchResult, error) {
	w.requests[u.String()]++
	switch answer := w.origin[u.String()].(type) {
	case []byte:
		return &domain.ImageFetchResult{URL: u.String(), ContentType: "image/png", Data: answer, Size: len(answer)}, nil
	case error:
		return nil, answer
	default:
		return nil, fmt.Errorf("origin has no answer for %s", u)
	}
}

func (w *warmerWorld) GetCachedImage(context.Context, string) (*domain.ImageProxyCacheEntry, error) {
	return nil, nil
}

func (w *warmerWorld) SaveCachedImage(_ context.Context, e *domain.ImageProxyCacheEntry) error {
	if w.saveErr != nil {
		return w.saveErr
	}
	w.cache[e.URLHash] = true
	return nil
}

func (w *warmerWorld) CleanupExpiredImages(context.Context) (int64, error) { return 0, nil }

func (w *warmerWorld) IsAllowedImageDomain(_ context.Context, host string) (bool, error) {
	return host == allowedHost, nil
}

func (w *warmerWorld) totalRequests() int {
	n := 0
	for _, c := range w.requests {
		n += c
	}
	return n
}

// warmerJob builds the job as the harvester runs it, over the world above.
func warmerJob(w *warmerWorld) func(context.Context) error {
	uc := image_proxy_usecase.NewImageProxyUsecase(
		w, image_proxy_gateway.NewProcessingGateway(), w, image_proxy.NewSigner("test-secret"), w, nil, 600, 80, 0)
	return OgpImageWarmerJob(w, uc)
}

// completionLog runs fn and returns the fields of its completion line.
func completionLog(t *testing.T, fn func(context.Context) error) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	require.NoError(t, fn(t.Context()))

	for line := range strings.Lines(buf.String()) {
		var rec map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		if rec["msg"] == "OGP image warmer: completed" {
			return rec
		}
	}
	t.Fatalf("no completion line in %s", buf.String())
	return nil
}

func pngBody(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8))))
	return buf.Bytes()
}

func warmerImageURL(host string, n int) string {
	return fmt.Sprintf("https://%s/%03d.png", host, n)
}

func TestOgpImageWarmerJob_CountsAsWarmedOnlyWhatReachedTheCache(t *testing.T) {
	t.Run("a stored image is counted", func(t *testing.T) {
		w := newWarmerWorld()
		w.serve(pngBody(t), warmerImageURL(allowedHost, 1), warmerImageURL(allowedHost, 2))

		got := completionLog(t, warmerJob(w))

		assert.EqualValues(t, 2, got["warmed"])
	})

	for name, arrange := range map[string]func(*testing.T, *warmerWorld){
		"the body is not an image": func(_ *testing.T, w *warmerWorld) {
			w.serve([]byte(undecodableBody), warmerImageURL(allowedHost, 1))
		},
		"the origin does not answer": func(_ *testing.T, w *warmerWorld) {
			w.serve(errors.New("connection refused"), warmerImageURL(allowedHost, 1))
		},
		"the host is not on the allow-list": func(t *testing.T, w *warmerWorld) {
			w.serve(pngBody(t), warmerImageURL(unknownHost, 1))
		},
		"the cache refuses the write": func(t *testing.T, w *warmerWorld) {
			w.serve(pngBody(t), warmerImageURL(allowedHost, 1))
			w.saveErr = errors.New("alt-data-hub is restarting")
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWarmerWorld()
			arrange(t, w)

			got := completionLog(t, warmerJob(w))

			assert.EqualValues(t, 0, got["warmed"], "nothing was stored")
		})
	}
}

func TestOgpImageWarmerJob_DoesNotAskEveryRunForAnImageItCannotUse(t *testing.T) {
	w := newWarmerWorld()
	broken := warmerImageURL(allowedHost, 1)
	w.serve([]byte(undecodableBody), broken)
	run := warmerJob(w)
	require.NoError(t, run(t.Context()))

	late := warmerImageURL(allowedHost, 2)
	w.serve(pngBody(t), late)
	require.NoError(t, run(t.Context()))
	require.NoError(t, run(t.Context()))

	assert.Equal(t, 1, w.requests[broken], "the origin already answered")
	assert.Equal(t, 1, w.requests[late], "an image that arrived later is still fetched")
}

func TestOgpImageWarmerJob_ImagesItCannotFetchDoNotUseUpTheRun(t *testing.T) {
	w := newWarmerWorld()
	for i := range ogpWarmerBatchLimit {
		w.serve(pngBody(t), warmerImageURL(unknownHost, i))
	}
	good := warmerImageURL(allowedHost, 1)
	w.serve(pngBody(t), good)

	require.NoError(t, warmerJob(w)(t.Context()))

	assert.Equal(t, 1, w.requests[good])
}

func TestOgpImageWarmerJob_AsksOriginsAtMostTheBatchLimitPerRun(t *testing.T) {
	w := newWarmerWorld()
	for i := range ogpWarmerBatchLimit + 5 {
		w.serve(pngBody(t), warmerImageURL(allowedHost, i))
	}
	run := warmerJob(w)

	require.NoError(t, run(t.Context()))
	assert.Equal(t, ogpWarmerBatchLimit, w.totalRequests())

	require.NoError(t, run(t.Context()))
	assert.Equal(t, ogpWarmerBatchLimit+5, w.totalRequests(), "the next run picks up the rest")
}
