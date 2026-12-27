// Package preprocessor_connect provides Connect-RPC client for pre-processor service.
package preprocessor_connect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"

	ppv2 "alt/gen/proto/services/preprocessor/v2"
	"alt/gen/proto/services/preprocessor/v2/preprocessorv2connect"
	"alt/internal/connectguard"
	"alt/tlsutil"
	"alt/utils/authcontext"
)

const (
	unaryTimeout = 60 * time.Second
	// news-creator sends a heartbeat every 10 to 15 seconds, so this much silence means the upstream is gone.
	streamIdleTimeout = 60 * time.Second
)

var errStreamIdle = fmt.Errorf("pre-processor sent nothing for %s", streamIdleTimeout)

type SummarizeOrigin string

const (
	SummarizeOriginUser   SummarizeOrigin = "user"
	SummarizeOriginSystem SummarizeOrigin = "system"
)

func toProtoOrigin(origin SummarizeOrigin) (ppv2.SummarizeOrigin, error) {
	switch origin {
	case SummarizeOriginUser:
		return ppv2.SummarizeOrigin_SUMMARIZE_ORIGIN_USER, nil
	case SummarizeOriginSystem:
		return ppv2.SummarizeOrigin_SUMMARIZE_ORIGIN_SYSTEM, nil
	default:
		return ppv2.SummarizeOrigin_SUMMARIZE_ORIGIN_UNSPECIFIED, fmt.Errorf("origin must be user or system")
	}
}

// SummarizeStatus represents the status of a summarization job.
type SummarizeStatus struct {
	JobID        string
	Status       string
	Summary      string
	ErrorMessage string
	ArticleID    string
}

// ConnectPreProcessorClient provides Connect-RPC client for pre-processor.
type ConnectPreProcessorClient struct {
	client       preprocessorv2connect.PreProcessorServiceClient
	streamClient preprocessorv2connect.PreProcessorServiceClient
}

type authInterceptor struct{}

func (i *authInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if jwtToken, ok := authcontext.JWTFromContext(ctx); ok && jwtToken != "" {
			req.Header().Set("X-Alt-Backend-Token", jwtToken)
		}
		return next(ctx, req)
	}
}

func (i *authInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		if jwtToken, ok := authcontext.JWTFromContext(ctx); ok && jwtToken != "" {
			conn.RequestHeader().Set("X-Alt-Backend-Token", jwtToken)
		}
		return conn
	}
}

func (i *authInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

func defaultPreProcessorHTTPClient(baseURL string) (connect.HTTPClient, error) {
	if !strings.HasPrefix(baseURL, "https://") {
		return nil, fmt.Errorf("pre-processor baseURL must use https:// scheme, got: %s", baseURL)
	}
	certFile := os.Getenv("MTLS_CERT_FILE")
	keyFile := os.Getenv("MTLS_KEY_FILE")
	caFile := os.Getenv("MTLS_CA_FILE")

	if certFile == "" || keyFile == "" || caFile == "" {
		return nil, fmt.Errorf("missing MTLS cert/key/ca environment variables")
	}

	tlsCfg, err := tlsutil.LoadClientConfig(certFile, keyFile, caFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load TLS client config: %w", err)
	}

	serverName := os.Getenv("PRE_PROCESSOR_MTLS_SERVER_NAME")
	if serverName == "" {
		serverName = "pre-processor"
	}
	tlsCfg.ServerName = serverName
	return &http.Client{
		Timeout: unaryTimeout,
		Transport: &http.Transport{
			TLSClientConfig:     tlsCfg,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

// NewConnectPreProcessorClient creates a new Connect-RPC client for pre-processor.
func NewConnectPreProcessorClient(baseURL, _ string) (*ConnectPreProcessorClient, error) {
	httpClient, err := defaultPreProcessorHTTPClient(baseURL)
	if err != nil {
		return nil, err
	}
	return NewConnectPreProcessorClientWithHTTPClient(baseURL, httpClient), nil
}

// NewConnectPreProcessorClientWithHTTPClient creates a client with an injected HTTP client.
func NewConnectPreProcessorClientWithHTTPClient(baseURL string, httpClient connect.HTTPClient) *ConnectPreProcessorClient {
	newClient := func(httpClient connect.HTTPClient) preprocessorv2connect.PreProcessorServiceClient {
		return preprocessorv2connect.NewPreProcessorServiceClient(
			httpClient,
			baseURL,
			connect.WithProtoJSON(),
			connect.WithInterceptors(&authInterceptor{}, connectguard.NewUnaryNilResponseInterceptor()),
		)
	}
	return &ConnectPreProcessorClient{
		client:       newClient(httpClient),
		streamClient: newClient(withoutTimeout(httpClient)),
	}
}

// withoutTimeout drops the request timeout, which also covers the body; streamIdleTimeout bounds streams instead.
func withoutTimeout(httpClient connect.HTTPClient) connect.HTTPClient {
	client, ok := httpClient.(*http.Client)
	if !ok {
		return httpClient
	}
	streaming := *client
	streaming.Timeout = 0
	return &streaming
}

// idleGuard cancels a stream when one wait for the upstream exceeds streamIdleTimeout.
type idleGuard struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
}

func newIdleGuard(ctx context.Context) *idleGuard {
	ctx, cancel := context.WithCancelCause(ctx)
	return &idleGuard{ctx: ctx, cancel: cancel}
}

func (g *idleGuard) wait(receive func() error) error {
	timer := time.AfterFunc(streamIdleTimeout, func() { g.cancel(errStreamIdle) })
	defer timer.Stop()
	err := receive()
	if err != nil && errors.Is(context.Cause(g.ctx), errStreamIdle) {
		return connect.NewError(connect.CodeDeadlineExceeded, errStreamIdle)
	}
	return err
}

// Summarize performs synchronous article summarization via Connect-RPC.
func (c *ConnectPreProcessorClient) Summarize(ctx context.Context, content, articleID, title string) (string, error) {
	resp, err := c.client.Summarize(ctx, connect.NewRequest(&ppv2.SummarizeRequest{
		ArticleId: articleID,
		Title:     title,
		Content:   content,
	}))
	if err != nil {
		return "", err
	}
	return resp.Msg.GetSummary(), nil
}

// StreamSummarize performs streaming article summarization via Connect-RPC.
// Returns an io.ReadCloser that can be used to read the streaming response.
func (c *ConnectPreProcessorClient) StreamSummarize(ctx context.Context, content, articleID, title string) (io.ReadCloser, error) {
	guard := newIdleGuard(ctx)
	var stream *connect.ServerStreamForClient[ppv2.StreamSummarizeResponse]
	err := guard.wait(func() (err error) {
		stream, err = c.streamClient.StreamSummarize(guard.ctx, connect.NewRequest(&ppv2.StreamSummarizeRequest{
			ArticleId: articleID,
			Title:     title,
			Content:   content,
		}))
		return err
	})
	if err != nil {
		guard.cancel(nil)
		return nil, err
	}
	return &streamAdapter{stream: stream, guard: guard}, nil
}

// StreamTranslate performs streaming article translation via Connect-RPC.
// Returns an io.ReadCloser that can be used to read the streaming response.
func (c *ConnectPreProcessorClient) StreamTranslate(ctx context.Context, content, articleID, title, targetLanguage string, forceRefresh bool) (io.ReadCloser, error) {
	guard := newIdleGuard(ctx)
	var stream *connect.ServerStreamForClient[ppv2.StreamTranslateResponse]
	err := guard.wait(func() (err error) {
		stream, err = c.streamClient.StreamTranslate(guard.ctx, connect.NewRequest(&ppv2.StreamTranslateRequest{
			ArticleId:      articleID,
			Title:          title,
			Content:        content,
			TargetLanguage: targetLanguage,
			ForceRefresh:   forceRefresh,
		}))
		return err
	})
	if err != nil {
		guard.cancel(nil)
		return nil, err
	}
	return &translateStreamAdapter{stream: stream, guard: guard}, nil
}

// QueueSummarize submits an article for async summarization via Connect-RPC.
func (c *ConnectPreProcessorClient) QueueSummarize(ctx context.Context, articleID, title string, origin SummarizeOrigin) (string, error) {
	protoOrigin, err := toProtoOrigin(origin)
	if err != nil {
		return "", err
	}
	resp, err := c.client.QueueSummarize(ctx, connect.NewRequest(&ppv2.QueueSummarizeRequest{
		ArticleId: articleID,
		Title:     title,
		Origin:    protoOrigin,
	}))
	if err != nil {
		return "", err
	}
	return resp.Msg.GetJobId(), nil
}

// GetSummarizeStatus checks the status of a summarization job via Connect-RPC.
func (c *ConnectPreProcessorClient) GetSummarizeStatus(ctx context.Context, jobID string) (*SummarizeStatus, error) {
	resp, err := c.client.GetSummarizeStatus(ctx, connect.NewRequest(&ppv2.GetSummarizeStatusRequest{
		JobId: jobID,
	}))
	if err != nil {
		return nil, err
	}
	return &SummarizeStatus{
		JobID:        resp.Msg.GetJobId(),
		Status:       resp.Msg.GetStatus(),
		Summary:      resp.Msg.GetSummary(),
		ErrorMessage: resp.Msg.GetErrorMessage(),
		ArticleID:    resp.Msg.GetArticleId(),
	}, nil
}

// streamAdapter adapts the Connect-RPC server stream to io.ReadCloser.
type streamAdapter struct {
	stream *connect.ServerStreamForClient[ppv2.StreamSummarizeResponse]
	guard  *idleGuard
	buf    []byte
}

func (a *streamAdapter) Read(p []byte) (n int, err error) {
	// If we have buffered data, return it first
	if len(a.buf) > 0 {
		n = copy(p, a.buf)
		a.buf = a.buf[n:]
		return n, nil
	}

	// Get next message from stream
	received := false
	if err := a.guard.wait(func() error {
		received = a.stream.Receive()
		return a.stream.Err()
	}); err != nil {
		return 0, err
	}
	if !received {
		return 0, io.EOF
	}

	msg := a.stream.Msg()
	if msg.GetIsFinal() {
		return 0, io.EOF
	}

	// Copy chunk to output buffer
	chunk := []byte(msg.GetChunk())
	n = copy(p, chunk)
	if n < len(chunk) {
		a.buf = chunk[n:]
	}
	return n, nil
}

func (a *streamAdapter) Close() error {
	a.guard.cancel(nil)
	return a.stream.Close()
}

// translateStreamAdapter adapts the Connect-RPC translation server stream to io.ReadCloser.
type translateStreamAdapter struct {
	stream *connect.ServerStreamForClient[ppv2.StreamTranslateResponse]
	guard  *idleGuard
	buf    []byte
}

func (a *translateStreamAdapter) Read(p []byte) (n int, err error) {
	if len(a.buf) > 0 {
		n = copy(p, a.buf)
		a.buf = a.buf[n:]
		return n, nil
	}

	received := false
	if err := a.guard.wait(func() error {
		received = a.stream.Receive()
		return a.stream.Err()
	}); err != nil {
		return 0, err
	}
	if !received {
		return 0, io.EOF
	}

	msg := a.stream.Msg()
	if msg.GetIsFinal() {
		return 0, io.EOF
	}

	chunk := []byte(msg.GetChunk())
	n = copy(p, chunk)
	if n < len(chunk) {
		a.buf = chunk[n:]
	}
	return n, nil
}

func (a *translateStreamAdapter) Close() error {
	a.guard.cancel(nil)
	return a.stream.Close()
}
