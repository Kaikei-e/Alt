package image_proxy_usecase

import (
	"alt/domain"
	"alt/orchestrator/port/image_proxy_port"
	"alt/orchestrator/port/rate_limiter_port"
	"alt/utils/image_proxy"
	"alt/utils/logger"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"

	image_fetch_port "alt/orchestrator/port/image_fetch_port"
)

const singleflightTimeout = 30 * time.Second

var (
	errDomainNotAllowed = errors.New("domain not allowed")
	errFetchImage       = errors.New("fetch image")
	errProcessImage     = errors.New("process image")
)

// proxiedImage is what one flight produced; image is good to serve even when saveErr kept it out of the cache.
type proxiedImage struct {
	image   *domain.ImageProxyResult
	saveErr error
}

// ImageProxyUsecase orchestrates image proxy operations.
type ImageProxyUsecase struct {
	imageFetchPort image_fetch_port.ImageFetchPort
	processing     image_proxy_port.ImageProcessingPort
	cache          image_proxy_port.ImageProxyCachePort
	signer         image_proxy_port.ImageProxySignerPort
	dynamicDomain  image_proxy_port.DynamicDomainPort
	rateLimiter    rate_limiter_port.RateLimiterPort
	maxWidth       int
	webpQuality    int
	cacheTTL       time.Duration
	sfGroup        singleflight.Group
}

// NewImageProxyUsecase creates a new ImageProxyUsecase.
func NewImageProxyUsecase(
	imageFetchPort image_fetch_port.ImageFetchPort,
	processing image_proxy_port.ImageProcessingPort,
	cache image_proxy_port.ImageProxyCachePort,
	signer image_proxy_port.ImageProxySignerPort,
	dynamicDomain image_proxy_port.DynamicDomainPort,
	rateLimiter rate_limiter_port.RateLimiterPort,
	maxWidth int,
	webpQuality int,
	cacheTTLMinutes int,
) *ImageProxyUsecase {
	ttl := time.Duration(cacheTTLMinutes) * time.Minute
	if ttl == 0 {
		ttl = domain.ImageProxyCacheTTL
	}
	return &ImageProxyUsecase{
		imageFetchPort: imageFetchPort,
		processing:     processing,
		cache:          cache,
		signer:         signer,
		dynamicDomain:  dynamicDomain,
		rateLimiter:    rateLimiter,
		maxWidth:       maxWidth,
		webpQuality:    webpQuality,
		cacheTTL:       ttl,
	}
}

// ProxyImage serves a proxied image: verify signature, check cache, fetch+process if needed.
// Concurrent misses for the same urlHash (e.g. background WarmCache racing the
// browser's immediate GET /v1/images/proxy/... request) are coalesced into a
// single fetch/encode/cache-save flight so they do not double-consume the
// per-host rate limiter or race on INSERT INTO image_proxy_cache ON CONFLICT.
func (u *ImageProxyUsecase) ProxyImage(ctx context.Context, sig, encodedURL string) (*domain.ImageProxyResult, error) {
	proxied, err := u.proxyImage(ctx, sig, encodedURL)
	if err != nil {
		return nil, err
	}
	return proxied.image, nil
}

func (u *ImageProxyUsecase) proxyImage(ctx context.Context, sig, encodedURL string) (*proxiedImage, error) {
	// 1. Verify HMAC signature + decode URL
	originalURL, err := u.signer.VerifyAndDecode(sig, encodedURL)
	if err != nil {
		return nil, fmt.Errorf("signature verification failed: %w", err)
	}

	urlHash := image_proxy.URLHash(originalURL)
	ch := u.sfGroup.DoChan(urlHash, func() (any, error) {
		sfCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), singleflightTimeout)
		defer cancel()
		return u.proxyImageByHash(sfCtx, originalURL, urlHash)
	})

	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*proxiedImage), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (u *ImageProxyUsecase) proxyImageByHash(ctx context.Context, originalURL, urlHash string) (*proxiedImage, error) {
	// 2. Check cache
	cached, err := u.cache.GetCachedImage(ctx, urlHash)
	if err != nil {
		logger.SafeErrorContext(ctx, "cache lookup failed", "error", err)
		// Continue to fetch on cache error
	}
	if cached != nil && time.Now().Before(cached.ExpiresAt) {
		return &proxiedImage{image: &domain.ImageProxyResult{
			Data:        cached.Data,
			ContentType: cached.ContentType,
			Width:       cached.Width,
			Height:      cached.Height,
			SizeBytes:   cached.SizeBytes,
			ETag:        cached.ETag,
			ExpiresAt:   cached.ExpiresAt,
		}}, nil
	}

	// 3. Dynamic domain check
	parsedURL, err := url.Parse(originalURL)
	if err != nil {
		return nil, fmt.Errorf("invalid image URL: %w", err)
	}

	allowed, err := u.dynamicDomain.IsAllowedImageDomain(ctx, parsedURL.Hostname())
	if err != nil {
		return nil, fmt.Errorf("domain check failed: %w", err)
	}
	if !allowed {
		return nil, fmt.Errorf("%w: %s", errDomainNotAllowed, parsedURL.Hostname())
	}

	// 4. Rate limit
	if u.rateLimiter != nil {
		if err := u.rateLimiter.WaitForURL(ctx, originalURL); err != nil {
			return nil, fmt.Errorf("rate limit: %w", err)
		}
	}

	// 5. Fetch image using existing SSRF-protected fetcher
	fetchResult, err := u.imageFetchPort.FetchImage(ctx, parsedURL, domain.NewImageFetchOptions())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errFetchImage, err)
	}

	// 6. Process: resize + WebP encode
	processed, err := u.processing.ProcessImage(ctx, fetchResult.Data, fetchResult.ContentType, u.maxWidth, u.webpQuality)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errProcessImage, err)
	}

	// 7. Save to cache (best effort)
	cacheEntry := &domain.ImageProxyCacheEntry{
		URLHash:     urlHash,
		OriginalURL: originalURL,
		Data:        processed.Data,
		ContentType: processed.ContentType,
		Width:       processed.Width,
		Height:      processed.Height,
		SizeBytes:   processed.SizeBytes,
		ETag:        processed.ETag,
		ExpiresAt:   time.Now().Add(u.cacheTTL),
	}
	saveErr := u.cache.SaveCachedImage(ctx, cacheEntry)
	if saveErr != nil {
		logger.SafeErrorContext(ctx, "failed to cache image", "error", saveErr, "url", originalURL)
	}

	return &proxiedImage{image: processed, saveErr: saveErr}, nil
}

// GenerateProxyURL generates an HMAC-signed proxy URL for an image.
func (u *ImageProxyUsecase) GenerateProxyURL(imageURL string) string {
	if imageURL == "" {
		return ""
	}
	return u.signer.GenerateProxyURL(imageURL)
}

// BatchGenerateProxyURLs generates proxy URLs for images from article_heads.
// This is used by the Connect-RPC BatchPrefetchImages handler.
func (u *ImageProxyUsecase) BatchGenerateProxyURLs(ctx context.Context, ogImageURLs map[string]string) map[string]string {
	result := make(map[string]string, len(ogImageURLs))
	for articleID, ogURL := range ogImageURLs {
		if ogURL != "" {
			result[articleID] = u.signer.GenerateProxyURL(ogURL)
		}
	}
	return result
}

// WarmCache prefetches an image and says whether the cache now holds it; the error is the reason when it does not.
func (u *ImageProxyUsecase) WarmCache(ctx context.Context, imageURL string) (domain.ImageWarmOutcome, error) {
	urlHash := image_proxy.URLHash(imageURL)
	cached, _ := u.cache.GetCachedImage(ctx, urlHash)
	if cached != nil {
		return domain.ImageWarmed, nil
	}

	// Extract sig and encodedURL from the proxy URL path
	// Format: /v1/images/proxy/{sig}/{encodedURL}
	sig, encoded, ok := parseProxyURLPath(u.signer.GenerateProxyURL(imageURL))
	if !ok {
		return domain.ImageWarmInternalFailure, fmt.Errorf("no signed proxy URL for %q", imageURL)
	}
	proxied, err := u.proxyImage(ctx, sig, encoded)
	if err != nil {
		return warmFailure(err), err
	}
	if proxied.saveErr != nil {
		return domain.ImageWarmInternalFailure, fmt.Errorf("cache image: %w", proxied.saveErr)
	}
	return domain.ImageWarmed, nil
}

// warmFailure counts a failure against the image only when the step that failed had asked the origin.
func warmFailure(err error) domain.ImageWarmOutcome {
	switch {
	case errors.Is(err, errDomainNotAllowed):
		return domain.ImageWarmBlockedDomain
	case errors.Is(err, errProcessImage), errors.Is(err, domain.ErrImageUnusable):
		return domain.ImageWarmPermanentFailure
	case errors.Is(err, errFetchImage):
		return domain.ImageWarmTransientFailure
	default:
		return domain.ImageWarmInternalFailure
	}
}

// parseProxyURLPath extracts the signature and encoded URL from a proxy URL path.
func parseProxyURLPath(proxyURL string) (sig, encoded string, ok bool) {
	const prefix = "/v1/images/proxy/"
	if !strings.HasPrefix(proxyURL, prefix) {
		return "", "", false
	}
	rest := proxyURL[len(prefix):]
	idx := strings.IndexByte(rest, '/')
	if idx < 0 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}
