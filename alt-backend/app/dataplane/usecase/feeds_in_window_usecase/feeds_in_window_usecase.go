package feeds_in_window_usecase

import (
	"alt/dataplane/port/feeds_in_window_port"
	"alt/domain"
	"context"
	"errors"
	"fmt"
	"time"
)

// Config carries tunables for pagination and date window validation.
type Config struct {
	DefaultPageSize int
	MaxPageSize     int
	MaxRangeDays    int
}

// Input encapsulates the filters accepted by the usecase.
type Input struct {
	From     time.Time
	To       time.Time
	Page     int
	PageSize int
}

// FeedsInWindowUsecase validates feeds in window queries before delegating to storage.
type FeedsInWindowUsecase struct {
	repo   feeds_in_window_port.FeedsInWindowPort
	aiRepo feeds_in_window_port.FeedsInWindowForAIMaterialPort
	cfg    Config
}

// NewFeedsInWindowUsecase builds a new usecase instance.
func NewFeedsInWindowUsecase(repo feeds_in_window_port.FeedsInWindowPort, cfg Config) *FeedsInWindowUsecase {
	return &FeedsInWindowUsecase{repo: repo, cfg: cfg}
}

func NewFeedsInWindowForAIMaterialUsecase(repo feeds_in_window_port.FeedsInWindowForAIMaterialPort, cfg Config) *FeedsInWindowUsecase {
	if repo == nil {
		panic("feeds_in_window_usecase: FeedsInWindowForAIMaterialPort is required")
	}
	return &FeedsInWindowUsecase{aiRepo: repo, cfg: cfg}
}

// ExecuteForAIMaterial returns paginated RSS feed items restricted to allowedHosts.
func (u *FeedsInWindowUsecase) ExecuteForAIMaterial(ctx context.Context, input Input, allowedHosts []string) (*domain.FeedsInWindowPage, error) {
	if u.aiRepo == nil {
		panic("feeds_in_window_usecase: aiRepo is nil — construct with NewFeedsInWindowForAIMaterialUsecase")
	}
	query, err := u.buildQuery(input)
	if err != nil {
		return nil, err
	}
	res, err := u.aiRepo.FetchFeedsInWindowForAIMaterial(ctx, query, allowedHosts)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return &domain.FeedsInWindowPage{
			Page:     query.Page,
			PageSize: query.PageSize,
		}, nil
	}
	res.HasMore = res.Page*res.PageSize < res.Total
	return res, nil
}

// Execute returns paginated RSS feed items for the requested time window.
func (u *FeedsInWindowUsecase) Execute(ctx context.Context, input Input) (*domain.FeedsInWindowPage, error) {
	if u.repo == nil {
		panic("feeds_in_window_usecase: repo is nil")
	}
	query, err := u.buildQuery(input)
	if err != nil {
		return nil, err
	}

	res, err := u.repo.FetchFeedsInWindow(ctx, query)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return &domain.FeedsInWindowPage{
			Page:     query.Page,
			PageSize: query.PageSize,
		}, nil
	}

	res.HasMore = res.Page*res.PageSize < res.Total
	return res, nil
}

func (u *FeedsInWindowUsecase) buildQuery(input Input) (domain.FeedsInWindowQuery, error) {
	if input.To.IsZero() || input.From.IsZero() {
		return domain.FeedsInWindowQuery{}, errors.New("from/to parameters are required")
	}

	if !input.From.Before(input.To) {
		return domain.FeedsInWindowQuery{}, fmt.Errorf("from must be before to")
	}

	if u.cfg.MaxRangeDays > 0 {
		maxRange := time.Duration(u.cfg.MaxRangeDays) * 24 * time.Hour
		if input.To.Sub(input.From) > maxRange {
			return domain.FeedsInWindowQuery{}, fmt.Errorf("date range exceeds %d days", u.cfg.MaxRangeDays)
		}
	}

	page := input.Page
	if page == 0 {
		page = 1
	}
	if page < 1 {
		return domain.FeedsInWindowQuery{}, fmt.Errorf("page must be >= 1")
	}

	pageSize := input.PageSize
	if pageSize == 0 {
		pageSize = u.cfg.DefaultPageSize
		if pageSize == 0 {
			pageSize = 500
		}
	}
	if pageSize < 1 {
		pageSize = 1
	}
	maxPageSize := u.cfg.MaxPageSize
	if maxPageSize <= 0 {
		maxPageSize = 1000
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	return domain.FeedsInWindowQuery{
		From:     input.From,
		To:       input.To,
		Page:     page,
		PageSize: pageSize,
	}, nil
}
