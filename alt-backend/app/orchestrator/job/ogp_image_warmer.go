package job

import (
	"alt/domain"
	"alt/orchestrator/usecase/image_proxy_usecase"
	"alt/utils/image_proxy"
	"alt/utils/rate_limiter"
	"context"
	"fmt"
	"log/slog"
	"net/url"
)

const (
	// ogpWarmerBatchLimit bounds the images one run asks origins for.
	ogpWarmerBatchLimit = 100
	// ogpWarmerListLimit exceeds the batch so that held and blocked images do not hide the rest; alt-data-hub caps it here.
	ogpWarmerListLimit = 500
)

// ogpUnwarmedFetcher abstracts the query for unwarmed OGP image URLs.
// Backed by datahub_gateway.OgImageGateway since ADR-000954 Wave 3.
type ogpUnwarmedFetcher interface {
	FetchUnwarmedOgImageURLs(ctx context.Context, limit int) ([]string, error)
}

// imageWarmer abstracts the image warm-cache operation (for testability).
type imageWarmer interface {
	WarmCache(ctx context.Context, imageURL string) (domain.ImageWarmOutcome, error)
	GenerateProxyURL(imageURL string) string
}

// OgpImageWarmerJob returns a function suitable for the JobScheduler that
// pre-fetches OGP images for recently collected feeds and caches them.
// Rate limiting is handled by the DI-injected ImageProxyUsecase.
func OgpImageWarmerJob(fetcher ogpUnwarmedFetcher, imageProxy *image_proxy_usecase.ImageProxyUsecase, holds *rate_limiter.Holds) func(ctx context.Context) error {
	if fetcher == nil {
		panic("ogp-image-warmer: unwarmed-image fetcher is nil — must be wired unconditionally at composition root (see .claude/rules/di-wiring.md)")
	}
	if imageProxy == nil {
		// imageProxy is legitimately nil when IMAGE_PROXY_ENABLED=false or
		// misconfigured (see logImageProxyWiringState in di/image_module.go,
		// finding [6]) — that DI-level log already distinguishes "disabled"
		// from "wiring bug". This per-tick log must stay Warn (not Info) with
		// an explicit disabled reason so it doesn't read as ordinary
		// operational noise to anyone scanning logs for problems.
		return func(ctx context.Context) error {
			slog.WarnContext(ctx, "OGP image warmer skipped: image_proxy_disabled")
			return nil
		}
	}

	if holds == nil {
		panic("ogp-image-warmer: holds are nil — must be wired whenever the image proxy is (see .claude/rules/di-wiring.md)")
	}
	return ogpImageWarmerJobFn(fetcher, imageProxy, holds)
}

// ogpImageWarmerJobFn is the testable core of the warmer job.
func ogpImageWarmerJobFn(fetcher ogpUnwarmedFetcher, warmer imageWarmer, holds *rate_limiter.Holds) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		urls, err := fetcher.FetchUnwarmedOgImageURLs(ctx, ogpWarmerListLimit)
		if err != nil {
			return fmt.Errorf("fetch unwarmed og image URLs: %w", err)
		}

		if len(urls) == 0 {
			slog.InfoContext(ctx, "OGP image warmer: no unwarmed images found")
			return nil
		}

		slog.InfoContext(ctx, "OGP image warmer: starting", "count", len(urls))

		count := map[domain.ImageWarmOutcome]int{}
		blockedHosts := map[string]int{}
		attempts, held := 0, 0
		var holdErr error
		for _, u := range urls {
			if ctx.Err() != nil {
				slog.InfoContext(ctx, "OGP image warmer: context cancelled, stopping early", "warmed", count[domain.ImageWarmed])
				break
			}
			if attempts == ogpWarmerBatchLimit {
				break
			}
			if u == "" {
				continue
			}

			id := image_proxy.URLHash(u)
			if holdErr == nil {
				barred, err := holds.Held(ctx, id)
				if err != nil {
					holdErr = err
				} else if barred {
					held++
					continue
				}
			}

			outcome, reason := warmer.WarmCache(ctx, u)
			count[outcome]++
			if outcome == domain.ImageWarmBlockedDomain {
				blockedHosts[hostOf(u)]++
				continue
			}
			attempts++
			if outcome != domain.ImageWarmed {
				slog.WarnContext(ctx, "OGP image warmer: image not warmed", "url", u, "outcome", outcome, "error", reason)
			}
			if d := outcome.RetryAfter(); d > 0 && holdErr == nil {
				if err := holds.Hold(ctx, id, d); err != nil {
					holdErr = err
				}
			}
		}

		if holdErr != nil {
			slog.WarnContext(ctx, "OGP image warmer: holds unavailable, skipping holds for the rest of this run; failed images are asked for again next run", "error", holdErr)
		}
		slog.InfoContext(ctx, "OGP image warmer: completed",
			"total", len(urls),
			"warmed", count[domain.ImageWarmed],
			"permanent_failure", count[domain.ImageWarmPermanentFailure],
			"transient_failure", count[domain.ImageWarmTransientFailure],
			"internal_failure", count[domain.ImageWarmInternalFailure],
			"held", held,
			"blocked_domain", count[domain.ImageWarmBlockedDomain],
			"blocked_hosts", blockedHosts)
		// A permanent failure is an origin that answered, so the way out works.
		if attempts > 0 && count[domain.ImageWarmed]+count[domain.ImageWarmPermanentFailure] == 0 {
			return fmt.Errorf("none of %d images could be fetched and stored", attempts)
		}
		return nil
	}
}

func hostOf(imageURL string) string {
	u, err := url.Parse(imageURL)
	if err != nil {
		return imageURL
	}
	return u.Hostname()
}
