package domain_test

import (
	"testing"

	"rag-orchestrator/internal/domain"

	"github.com/stretchr/testify/assert"
)

func TestPromptBudgetSafetyMargin(t *testing.T) {
	assert.Equal(t, 1024, domain.PromptBudgetSafetyMargin)
}

func TestCorrectiveRetryMaxTokens(t *testing.T) {
	cases := []struct {
		name string
		base int
		want int
	}{
		{name: "default_rag_max_tokens", base: 3072, want: 4608},
		{name: "small_value_256_uses_256_floor", base: 256, want: 512},
		{name: "floor_boundary_512", base: 512, want: 768},
		{name: "odd_floor_boundary_513", base: 513, want: 769},
		{name: "above_floor_514", base: 514, want: 771},
		{name: "small_value_100_floors_at_plus_256", base: 100, want: 356},
		{name: "small_value_1_floors_at_plus_256", base: 1, want: 257},
		{name: "zero_floors_at_plus_256", base: 0, want: 256},
		{name: "large_custom_6000", base: 6000, want: 9000},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, domain.CorrectiveRetryMaxTokens(tc.base))
		})
	}
}
