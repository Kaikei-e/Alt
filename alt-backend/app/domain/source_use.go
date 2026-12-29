package domain

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
)

type AIUse string

const (
	AIUseFollowSite AIUse = "follow_site"
	AIUseOnRequest  AIUse = "on_request"
	AIUseOff        AIUse = "off"
)

var searchAndAnswerAITokens = map[string]struct{}{
	"chatgpt-user":     {},
	"oai-searchbot":    {},
	"claude-user":      {},
	"claude-searchbot": {},
	"perplexity-user":  {},
	"perplexitybot":    {},
}

func ParseAIUse(s string) (AIUse, error) {
	switch AIUse(s) {
	case AIUseFollowSite, AIUseOnRequest, AIUseOff:
		return AIUse(s), nil
	default:
		return "", fmt.Errorf("invalid ai_use %q", s)
	}
}

func (d *ScrapingDomain) AcceptsRequestedSummary() bool {
	if d == nil {
		return true
	}
	return d.AIUse != AIUseOff
}

func (d *ScrapingDomain) AcceptsAutomaticAI() bool {
	if d == nil || d.AIUse != AIUseFollowSite || d.RobotsTxtLastStatus == nil {
		return false
	}

	status := *d.RobotsTxtLastStatus
	switch {
	// Only a missing file means the site states no rules. After any other failure the stored text may be an error page.
	case status == http.StatusNotFound || status == http.StatusGone:
		return true
	case status >= 200 && status < 300 && d.RobotsTxtFetchedAt != nil:
		return d.RobotsTxtContent == nil || !robotsBlocksAutomaticAI(*d.RobotsTxtContent)
	default:
		return false
	}
}

const anyAgent = "*"

type aiTokenRules struct {
	disallowAll bool
	allowRoot   bool
}

func robotsBlocksAutomaticAI(content string) bool {
	content = strings.TrimPrefix(content, "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	content = strings.ReplaceAll(content, "\r", "\n")

	rules := make(map[string]*aiTokenRules)
	var currentAgents []string
	var seenRule bool

	for line := range strings.SplitSeq(content, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(value)

		switch name {
		case "content-signal":
			if contentSignalBlocksAIInput(value) {
				return true
			}
		case "user-agent":
			if seenRule {
				currentAgents = nil
				seenRule = false
			}
			token := normalizeProductToken(value)
			_, tracked := searchAndAnswerAITokens[token]
			if (tracked || token == anyAgent) && !slices.Contains(currentAgents, token) {
				currentAgents = append(currentAgents, token)
				if _, exists := rules[token]; !exists {
					rules[token] = &aiTokenRules{}
				}
			}
		case "disallow":
			seenRule = true
			if value == "/" || value == "/*" {
				for _, token := range currentAgents {
					rules[token].disallowAll = true
				}
			}
		case "allow":
			seenRule = true
			if value == "/" {
				for _, token := range currentAgents {
					rules[token].allowRoot = true
				}
			}
		}
	}

	// A site that names any of these agents has said what it wants, so its default group decides only when it names none.
	if everyone, ok := rules[anyAgent]; ok && len(rules) == 1 {
		return everyone.turnsAway()
	}
	delete(rules, anyAgent)
	for _, r := range rules {
		if r.turnsAway() {
			return true
		}
	}
	return false
}

func (r *aiTokenRules) turnsAway() bool {
	return r.disallowAll && !r.allowRoot
}

func normalizeProductToken(raw string) string {
	token, _, _ := strings.Cut(strings.ToLower(raw), "/")
	return strings.TrimSpace(token)
}

func contentSignalBlocksAIInput(value string) bool {
	for part := range strings.SplitSeq(value, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		if strings.ToLower(strings.TrimSpace(k)) == "ai-input" && strings.ToLower(strings.TrimSpace(v)) == "no" {
			return true
		}
	}
	return false
}
