// Package mqhub_connect provides Connect-RPC client for mq-hub service.
package mqhub_connect

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/types/known/timestamppb"

	mqhubv1 "alt/gen/proto/services/mqhub/v1"
	"alt/gen/proto/services/mqhub/v1/mqhubv1connect"
	"alt/internal/connectguard"
	"alt/tlsutil"
)

// traceMetadata builds the event Metadata map from the OTel span context riding
// on ctx. Every consumer of alt:events:* (search-indexer, pre-processor) pins a
// $.metadata.trace_id type matcher on the envelope, so the producer is the party
// contractually obliged to carry the current trace_id -- it is injected here from
// the live span rather than fabricated, which keeps the CDC verification honest
// against real producer output (CDC-1).
//
// When no valid span is on ctx (a publish outside any request/job span), no
// trace_id is invented: an empty map is returned. Fabricating a value would make
// "no trace context" indistinguishable from a real one and would plant a false
// fact on the wire (CLAUDE.md Rules 8/9). In production every Publish* runs
// inside a request or job span, so real events carry the id.
func traceMetadata(ctx context.Context) map[string]string {
	md := map[string]string{}
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		md["trace_id"] = sc.TraceID().String()
		md["span_id"] = sc.SpanID().String()
	}
	return md
}

// StreamKey constants matching mq-hub domain.
const (
	StreamKeyArticles  = "alt:events:articles"
	StreamKeySummaries = "alt:events:summaries"
	StreamKeyTags      = "alt:events:tags"
	StreamKeyIndex     = "alt:events:index"
)

// EventType constants matching mq-hub domain.
const (
	EventTypeArticleCreated         = "ArticleCreated"
	EventTypeArticleUpdated         = "ArticleUpdated"
	EventTypeSummarizeRequested     = "SummarizeRequested"
	EventTypeIndexArticle           = "IndexArticle"
	EventTypeTagGenerationRequested = "TagGenerationRequested"
	EventTypeTagGenerationCompleted = "TagGenerationCompleted"
)

const (
	defaultRPCTimeout                 = 30 * time.Second
	defaultTagGenerationTimeoutMs     = 60_000
	defaultTagGenerationTimeoutMargin = 10 * time.Second
)

// Client provides Connect-RPC client for mq-hub.
type Client struct {
	client  mqhubv1connect.MQHubServiceClient
	enabled bool
}

// authRoundTripper injects Bearer token into outgoing requests.
type authRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (t *authRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.token != "" && req.Header.Get("Authorization") == "" {
		req = req.Clone(req.Context())
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	return t.base.RoundTrip(req)
}

func plainTransport() http.RoundTripper {
	return &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 50,
		IdleConnTimeout:     90 * time.Second,
	}
}

func newClientWithTransport(baseURL string, transport http.RoundTripper, authToken []string) *Client {
	token := ""
	if len(authToken) > 0 {
		token = authToken[0]
	}
	if token != "" {
		transport = &authRoundTripper{
			token: token,
			base:  transport,
		}
	}

	// Leave http.Client.Timeout unset so it cannot cut off GenerateTagsForArticle at 30s; per-RPC context deadlines bound every call.
	httpClient := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	client := mqhubv1connect.NewMQHubServiceClient(
		httpClient,
		baseURL,
		connect.WithInterceptors(connectguard.NewUnaryNilResponseInterceptor()),
	)
	return &Client{
		client:  client,
		enabled: true,
	}
}

func NewClient(baseURL string, enabled bool, authToken ...string) *Client {
	if !enabled {
		return &Client{enabled: false}
	}

	var transport http.RoundTripper
	if strings.HasPrefix(baseURL, "https://") {
		mtlsClient, err := tlsutil.NewMTLSClient(
			os.Getenv("MTLS_CERT_FILE"),
			os.Getenv("MTLS_KEY_FILE"),
			os.Getenv("MTLS_CA_FILE"),
		)
		if err != nil {
			slog.Default().Error("mqhub_mtls_client_failed", "error", err, "url", baseURL)
			panic("mq-hub Connect URL is https but mTLS client construction failed: " + err.Error())
		}
		slog.Default().Info("mqhub_mtls_enabled", "url", baseURL)
		transport = mtlsClient.Transport
	} else {
		transport = plainTransport()
	}

	return newClientWithTransport(baseURL, transport, authToken)
}

func NewClientWithHTTPClient(baseURL string, enabled bool, baseClient *http.Client, authToken ...string) *Client {
	if !enabled {
		return &Client{enabled: false}
	}

	var transport http.RoundTripper
	if strings.HasPrefix(baseURL, "https://") {
		if baseClient == nil || baseClient.Transport == nil {
			slog.Default().Error("mqhub_mtls_client_failed", "error", "nil mTLS client", "url", baseURL)
			panic("mq-hub Connect URL is https but injected mTLS client is nil")
		}
		slog.Default().Info("mqhub_mtls_enabled", "url", baseURL)
		transport = baseClient.Transport
	} else {
		transport = plainTransport()
	}

	return newClientWithTransport(baseURL, transport, authToken)
}

// IsEnabled returns true if the client is enabled.
func (c *Client) IsEnabled() bool {
	return c.enabled
}

// ArticleCreatedPayload represents the payload for ArticleCreated event.
type ArticleCreatedPayload struct {
	ArticleID   string    `json:"article_id"`
	UserID      string    `json:"user_id"`
	FeedID      string    `json:"feed_id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Content     string    `json:"content,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	PublishedAt time.Time `json:"published_at"`
}

// SummarizeRequestedPayload represents the payload for SummarizeRequested event.
type SummarizeRequestedPayload struct {
	ArticleID string `json:"article_id"`
	UserID    string `json:"user_id"`
	Title     string `json:"title"`
	Streaming bool   `json:"streaming"`
	Origin    string `json:"origin"`
}

// IndexArticlePayload represents the payload for IndexArticle event.
type IndexArticlePayload struct {
	ArticleID string `json:"article_id"`
	UserID    string `json:"user_id"`
	FeedID    string `json:"feed_id"`
}

// PublishArticleCreated publishes an ArticleCreated event.
// Callers must check IsEnabled before invoking this; the enabled/disabled
// decision is made once at the gateway boundary (event_publisher_gateway),
// not duplicated here.
func (c *Client) PublishArticleCreated(ctx context.Context, payload ArticleCreatedPayload) (string, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	event := &mqhubv1.Event{
		EventId:   uuid.New().String(),
		EventType: EventTypeArticleCreated,
		Source:    "alt-backend",
		CreatedAt: timestamppb.Now(),
		Payload:   payloadBytes,
		Metadata:  traceMetadata(ctx),
	}

	callCtx, cancel := context.WithTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.Publish(callCtx, connect.NewRequest(&mqhubv1.PublishRequest{
		Stream: StreamKeyArticles,
		Event:  event,
	}))
	if err != nil {
		return "", err
	}

	return resp.Msg.GetMessageId(), nil
}

// PublishArticleUpdated publishes an ArticleUpdated event.
// Callers must check IsEnabled before invoking this; see PublishArticleCreated.
func (c *Client) PublishArticleUpdated(ctx context.Context, payload ArticleCreatedPayload) (string, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	event := &mqhubv1.Event{
		EventId:   uuid.New().String(),
		EventType: EventTypeArticleUpdated,
		Source:    "alt-backend",
		CreatedAt: timestamppb.Now(),
		Payload:   payloadBytes,
		Metadata:  traceMetadata(ctx),
	}

	callCtx, cancel := context.WithTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.Publish(callCtx, connect.NewRequest(&mqhubv1.PublishRequest{
		Stream: StreamKeyArticles,
		Event:  event,
	}))
	if err != nil {
		return "", err
	}

	return resp.Msg.GetMessageId(), nil
}

// PublishSummarizeRequested publishes a SummarizeRequested event.
// Callers must check IsEnabled before invoking this; see PublishArticleCreated.
func (c *Client) PublishSummarizeRequested(ctx context.Context, payload SummarizeRequestedPayload) (string, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	event := &mqhubv1.Event{
		EventId:   uuid.New().String(),
		EventType: EventTypeSummarizeRequested,
		Source:    "alt-backend",
		CreatedAt: timestamppb.Now(),
		Payload:   payloadBytes,
		Metadata:  traceMetadata(ctx),
	}

	callCtx, cancel := context.WithTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.Publish(callCtx, connect.NewRequest(&mqhubv1.PublishRequest{
		Stream: StreamKeyArticles,
		Event:  event,
	}))
	if err != nil {
		return "", err
	}

	return resp.Msg.GetMessageId(), nil
}

// PublishIndexArticle publishes an IndexArticle event.
// Callers must check IsEnabled before invoking this; see PublishArticleCreated.
func (c *Client) PublishIndexArticle(ctx context.Context, payload IndexArticlePayload) (string, error) {
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	event := &mqhubv1.Event{
		EventId:   uuid.New().String(),
		EventType: EventTypeIndexArticle,
		Source:    "alt-backend",
		CreatedAt: timestamppb.Now(),
		Payload:   payloadBytes,
		Metadata:  traceMetadata(ctx),
	}

	callCtx, cancel := context.WithTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.Publish(callCtx, connect.NewRequest(&mqhubv1.PublishRequest{
		Stream: StreamKeyIndex,
		Event:  event,
	}))
	if err != nil {
		return "", err
	}

	return resp.Msg.GetMessageId(), nil
}

// GenerateTagsRequest represents a request for synchronous tag generation.
type GenerateTagsRequest struct {
	ArticleID string
	Title     string
	Content   string
	FeedID    string
	TimeoutMs int32
}

// GeneratedTag represents a generated tag with confidence.
type GeneratedTag struct {
	ID         string
	Name       string
	Confidence float32
}

// GenerateTagsResponse represents the response from tag generation.
type GenerateTagsResponse struct {
	Success      bool
	ArticleID    string
	Tags         []GeneratedTag
	InferenceMs  float32
	ErrorMessage string
}

// GenerateTagsForArticle synchronously generates tags for an article via mq-hub.
// Returns the generated tags or an error if the operation fails.
func (c *Client) GenerateTagsForArticle(ctx context.Context, req GenerateTagsRequest) (*GenerateTagsResponse, error) {
	if !c.enabled {
		return &GenerateTagsResponse{
			Success:      false,
			ArticleID:    req.ArticleID,
			ErrorMessage: "mq-hub client is disabled",
		}, nil
	}

	protoReq := &mqhubv1.GenerateTagsForArticleRequest{
		ArticleId: req.ArticleID,
		Title:     req.Title,
		Content:   req.Content,
		FeedId:    req.FeedID,
		TimeoutMs: req.TimeoutMs,
	}

	callCtx, cancel := context.WithTimeout(ctx, tagGenerationCallTimeout(req.TimeoutMs))
	defer cancel()

	resp, err := c.client.GenerateTagsForArticle(callCtx, connect.NewRequest(protoReq))
	if err != nil {
		return &GenerateTagsResponse{
			Success:      false,
			ArticleID:    req.ArticleID,
			ErrorMessage: err.Error(),
		}, err
	}

	// Convert proto tags to domain tags
	tags := make([]GeneratedTag, len(resp.Msg.GetTags()))
	for i, protoTag := range resp.Msg.GetTags() {
		tags[i] = GeneratedTag{
			ID:         protoTag.GetId(),
			Name:       protoTag.GetName(),
			Confidence: protoTag.GetConfidence(),
		}
	}

	return &GenerateTagsResponse{
		Success:      resp.Msg.GetSuccess(),
		ArticleID:    resp.Msg.GetArticleId(),
		Tags:         tags,
		InferenceMs:  resp.Msg.GetInferenceMs(),
		ErrorMessage: resp.Msg.GetErrorMessage(),
	}, nil
}

func tagGenerationCallTimeout(timeoutMs int32) time.Duration {
	if timeoutMs <= 0 {
		timeoutMs = defaultTagGenerationTimeoutMs
	}
	return time.Duration(timeoutMs)*time.Millisecond + defaultTagGenerationTimeoutMargin
}
