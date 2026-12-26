package create_summary_version_usecase

import (
	"alt/domain"
	"alt/shared/port/summary_version_port"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// CreateSummaryVersionUsecase records a new summary version; alt-data-hub's relay sends its knowledge event.
type CreateSummaryVersionUsecase struct {
	summaryPort summary_version_port.CreateSummaryVersionPort
}

// NewCreateSummaryVersionUsecase creates a new CreateSummaryVersionUsecase.
func NewCreateSummaryVersionUsecase(summaryPort summary_version_port.CreateSummaryVersionPort) *CreateSummaryVersionUsecase {
	if summaryPort == nil {
		panic("create_summary_version_usecase: CreateSummaryVersionPort is nil — wire it at composition root")
	}
	return &CreateSummaryVersionUsecase{summaryPort: summaryPort}
}

// Execute writes the version, giving it an ID and a time when it has none.
func (u *CreateSummaryVersionUsecase) Execute(ctx context.Context, sv domain.SummaryVersion) error {
	if sv.ArticleID == uuid.Nil {
		return errors.New("article_id is required")
	}
	if sv.SummaryText == "" {
		return errors.New("summary_text is required")
	}

	if sv.SummaryVersionID == uuid.Nil {
		sv.SummaryVersionID = uuid.New()
	}
	if sv.GeneratedAt.IsZero() {
		sv.GeneratedAt = time.Now()
	}

	if err := u.summaryPort.CreateSummaryVersion(ctx, sv); err != nil {
		return fmt.Errorf("create summary version: %w", err)
	}
	return nil
}
