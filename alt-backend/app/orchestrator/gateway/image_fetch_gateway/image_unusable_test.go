package image_fetch_gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"alt/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchImage_MarksOnlySettledAnswersAsUnusable(t *testing.T) {
	const maxSize = 100
	tests := []struct {
		name         string
		answer       http.HandlerFunc
		wantUnusable bool
	}{
		{"gone", answerStatus(http.StatusNotFound), true},
		{"forbidden", answerStatus(http.StatusForbidden), true},
		{"a page instead of an image", answerBody("text/html", "", maxSize), true},
		{"a format we do not handle", answerBody("image/svg+xml", "", maxSize), true},
		{"an encoding we do not handle", answerBody("image/png", "br", maxSize), true},
		{"too large", answerBody("image/png", "", maxSize+1), true},
		{"asked to slow down", answerStatus(http.StatusTooManyRequests), false},
		{"request timeout", answerStatus(http.StatusRequestTimeout), false},
		{"server error", answerStatus(http.StatusInternalServerError), false},
		{"unavailable", answerStatus(http.StatusServiceUnavailable), false},
		{"connection dropped", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.answer)
			defer server.Close()
			u, err := url.Parse(server.URL + "/image.png")
			require.NoError(t, err)
			options := domain.NewImageFetchOptions()
			options.MaxSize = maxSize

			_, err = NewImageFetchGateway(server.Client()).fetchImageForTesting(t.Context(), u, options)

			require.Error(t, err)
			assert.Equal(t, tt.wantUnusable, errors.Is(err, domain.ErrImageUnusable), "%v", err)
		})
	}
}

func TestFetchImage_ARejectedURLIsUnusableButAnUnresolvedNameIsNot(t *testing.T) {
	for raw, wantUnusable := range map[string]bool{
		"http://127.0.0.1/image.png":               true,
		"https://images.example.com/../image.png":  true,
		"ftp://images.example.com/image.png":       true,
		"https://images.example.invalid/image.png": false,
	} {
		t.Run(raw, func(t *testing.T) {
			u, err := url.Parse(raw)
			require.NoError(t, err)

			_, err = NewImageFetchGateway(new(http.Client)).FetchImage(t.Context(), u, domain.NewImageFetchOptions())

			require.Error(t, err)
			assert.Equal(t, wantUnusable, errors.Is(err, domain.ErrImageUnusable), "%v", err)
		})
	}
}

func answerStatus(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func answerBody(contentType, encoding string, size int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		if encoding != "" {
			w.Header().Set("Content-Encoding", encoding)
		}
		_, _ = w.Write(make([]byte, size))
	}
}
