// Package preprocessor_summarize_gateway adapts
// driver/preprocessor_client's HTTP client to the
// port/preprocessor_summarize_port.PreProcessorSummarizePort contract.
package preprocessor_summarize_gateway

import (
	"alt/domain"
	"alt/orchestrator/driver/preprocessor_client"
	"alt/orchestrator/port/preprocessor_summarize_port"
	"context"
	"errors"
	"io"
)

// Gateway implements preprocessor_summarize_port.PreProcessorSummarizePort
// on top of the driver-layer pre-processor HTTP client.
type Gateway struct {
	client *preprocessor_client.Client
}

// NewGateway creates a Gateway wrapping client.
func NewGateway(client *preprocessor_client.Client) *Gateway {
	return &Gateway{client: client}
}

func (g *Gateway) Summarize(ctx context.Context, content, articleID, title string) (string, error) {
	return g.client.Summarize(ctx, content, articleID, title)
}

func (g *Gateway) StreamSummarize(ctx context.Context, content, articleID, title string) (io.ReadCloser, error) {
	return g.client.StreamSummarize(ctx, content, articleID, title)
}

func (g *Gateway) QueueSummarize(ctx context.Context, articleID, title string, origin domain.SummarizeOrigin) (string, error) {
	clientOrigin, err := mapDomainOriginToClientOrigin(origin)
	if err != nil {
		return "", err
	}
	return g.client.QueueSummarize(ctx, articleID, title, clientOrigin)
}

func mapDomainOriginToClientOrigin(origin domain.SummarizeOrigin) (preprocessor_client.SummarizeOrigin, error) {
	switch origin {
	case domain.SummarizeOriginUser:
		return preprocessor_client.SummarizeOriginUser, nil
	case domain.SummarizeOriginSystem:
		return preprocessor_client.SummarizeOriginSystem, nil
	default:
		return "", domain.ErrInvalidSummarizeOrigin
	}
}

func (g *Gateway) GetSummarizeStatus(ctx context.Context, jobID string) (*preprocessor_summarize_port.SummarizeStatus, error) {
	status, err := g.client.GetSummarizeStatus(ctx, jobID)
	if err != nil {
		if errors.Is(err, preprocessor_client.ErrInvalidJobID) {
			return nil, domain.ErrInvalidSummarizeJobID
		}
		return nil, err
	}
	return mapClientStatusToPortStatus(status), nil
}

// mapClientStatusToPortStatus maps driver-layer status to port-layer status.
func mapClientStatusToPortStatus(status *preprocessor_client.SummarizeStatus) *preprocessor_summarize_port.SummarizeStatus {
	if status == nil {
		return nil
	}
	return &preprocessor_summarize_port.SummarizeStatus{
		JobID:        status.JobID,
		Status:       status.Status,
		Summary:      status.Summary,
		ErrorMessage: status.ErrorMessage,
		ArticleID:    status.ArticleID,
	}
}
