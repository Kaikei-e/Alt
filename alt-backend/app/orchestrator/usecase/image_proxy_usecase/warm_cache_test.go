package image_proxy_usecase

import (
	"errors"
	"fmt"
	"testing"

	"alt/domain"
	"alt/utils/image_proxy"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const warmURL = "https://images.example.com/a.png"

type warmPorts struct {
	fetch   mockImageFetchPort
	process mockImageProcessingPort
	cache   mockImageProxyCachePort
	domains mockDynamicDomainPort
	limiter mockRateLimiterPort
}

func workingPorts() *warmPorts {
	return &warmPorts{
		fetch:   mockImageFetchPort{result: &domain.ImageFetchResult{Data: []byte("raw"), ContentType: "image/png"}},
		process: mockImageProcessingPort{result: &domain.ImageProxyResult{Data: []byte("webp"), ContentType: "image/webp"}},
		domains: mockDynamicDomainPort{allowed: true},
	}
}

func (p *warmPorts) usecase() *ImageProxyUsecase {
	return NewImageProxyUsecase(&p.fetch, &p.process, &p.cache, image_proxy.NewSigner("test-secret"), &p.domains, &p.limiter, 600, 80, 60)
}

func TestWarmCache_SaysWhatBecameOfTheImage(t *testing.T) {
	boom := errors.New("boom")
	for name, tt := range map[string]struct {
		arrange func(*warmPorts)
		want    domain.ImageWarmOutcome
	}{
		"stored":                    {func(*warmPorts) {}, domain.ImageWarmed},
		"already cached":            {func(p *warmPorts) { p.cache.cached = &domain.ImageProxyCacheEntry{} }, domain.ImageWarmed},
		"origin refused":            {func(p *warmPorts) { p.fetch.err = fmt.Errorf("404: %w", domain.ErrImageUnusable) }, domain.ImageWarmPermanentFailure},
		"not decodable":             {func(p *warmPorts) { p.process.err = boom }, domain.ImageWarmPermanentFailure},
		"origin unreachable":        {func(p *warmPorts) { p.fetch.err = boom }, domain.ImageWarmTransientFailure},
		"host not allowed":          {func(p *warmPorts) { p.domains.allowed = false }, domain.ImageWarmBlockedDomain},
		"allow-list unavailable":    {func(p *warmPorts) { p.domains.err = boom }, domain.ImageWarmInternalFailure},
		"no slot in the rate limit": {func(p *warmPorts) { p.limiter.err = boom }, domain.ImageWarmInternalFailure},
		"not stored":                {func(p *warmPorts) { p.cache.saveErr = boom }, domain.ImageWarmInternalFailure},
	} {
		t.Run(name, func(t *testing.T) {
			ports := workingPorts()
			tt.arrange(ports)

			got, reason := ports.usecase().WarmCache(t.Context(), warmURL)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want == domain.ImageWarmed, reason == nil, "a failure carries its reason: %v", reason)
		})
	}
}

func TestProxyImage_ServesAnImageItCouldNotStore(t *testing.T) {
	ports := workingPorts()
	ports.cache.saveErr = errors.New("alt-data-hub is restarting")
	uc := ports.usecase()
	sig, encoded, ok := parseProxyURLPath(uc.GenerateProxyURL(warmURL))
	require.True(t, ok)

	got, err := uc.ProxyImage(t.Context(), sig, encoded)

	require.NoError(t, err)
	assert.Equal(t, "webp", string(got.Data))
}
