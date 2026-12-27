package fetch_article_gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"alt/domain"
	"alt/shared/driver/redis_slot_store"
	"alt/utils/rate_limiter"
	"alt/utils/security"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	productionInterval = 7500 * time.Millisecond
	readerSlotWait     = 2 * time.Second
	publisherURL       = "https://93.184.216.34/article"
)

func readerGateway(t *testing.T, redisAddr string) *FetchArticleGateway {
	t.Helper()
	store, err := redis_slot_store.NewFromURL("redis://"+redisAddr, "")
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	limiter := rate_limiter.NewCoordinatedHostRateLimiter(productionInterval, 3, rate_limiter.Coordination{
		Store: store, Namespace: rate_limiter.NamespaceExternalAPI, Owner: "alt-backend/1",
	})
	gw := NewFetchArticleGatewayWithDeps(limiter, &http.Client{Transport: okTransport()}, security.NewSSRFValidator())
	gw.slotWaitBudget = readerSlotWait
	return gw
}

func TestReaderFetch_IsToldAtOnceHowLongTheHostIsTaken(t *testing.T) {
	redis := miniredis.RunT(t)
	require.NoError(t, redis.Set(redis_slot_store.KeyPrefix+"external_api:93.184.216.34", "alt-harvester/1"))
	redis.SetTTL(redis_slot_store.KeyPrefix+"external_api:93.184.216.34", 5*time.Second)

	asked := time.Now()
	_, err := readerGateway(t, redis.Addr()).FetchArticleContents(t.Context(), publisherURL)

	var busy *domain.RateLimitedError
	require.ErrorAs(t, err, &busy)
	assert.Less(t, time.Since(asked), 500*time.Millisecond)
	assert.InDelta(t, 5, busy.RetryAfter.Seconds(), 0.5)
}

// stallingRedis answers until stall is called and never again after that.
func stallingRedis(t *testing.T) (addr string, stall func()) {
	t.Helper()
	backend := miniredis.RunT(t)
	var lc net.ListenConfig
	proxy, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	stalled := make(chan struct{})
	t.Cleanup(func() { _ = proxy.Close() })

	go func() {
		for {
			client, acceptErr := proxy.Accept()
			if acceptErr != nil {
				return
			}
			server, dialErr := (&net.Dialer{}).DialContext(context.Background(), "tcp", backend.Addr())
			if dialErr != nil {
				return
			}
			go func() { _, _ = io.Copy(server, client) }()
			go func() {
				buf := make([]byte, 4096)
				for {
					n, readErr := server.Read(buf)
					if readErr != nil {
						return
					}
					select {
					case <-stalled:
						return
					default:
						_, _ = client.Write(buf[:n])
					}
				}
			}()
		}
	}()
	return proxy.Addr().String(), func() { close(stalled) }
}

func TestReaderFetch_ASlowRedisIsNotABusySite(t *testing.T) {
	addr, stall := stallingRedis(t)
	gw := readerGateway(t, addr)
	_, err := gw.FetchArticleContents(t.Context(), "https://93.184.216.35/earlier")
	require.NoError(t, err)
	stall()

	content, err := gw.FetchArticleContents(t.Context(), publisherURL)
	require.NoError(t, err)
	assert.NotEmpty(t, *content)

	_, err = gw.FetchArticleContents(t.Context(), publisherURL)
	var busy *domain.RateLimitedError
	require.ErrorAs(t, err, &busy, "without Redis the host still gets one request per interval")
}
