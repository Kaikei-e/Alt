package domain

import (
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string        { return &s }
func intPtr(i int) *int              { return &i }
func timePtr(t time.Time) *time.Time { return &t }

func TestParseAIUse(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    AIUse
		wantErr bool
	}{
		{name: "follow_site", input: "follow_site", want: AIUseFollowSite},
		{name: "on_request", input: "on_request", want: AIUseOnRequest},
		{name: "off", input: "off", want: AIUseOff},
		{name: "empty rejected", input: "", wantErr: true},
		{name: "unknown rejected", input: "allow_all", wantErr: true},
		{name: "uppercase rejected", input: "FOLLOW_SITE", wantErr: true},
		{name: "whitespace rejected", input: " follow_site ", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseAIUse(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseAIUse(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("ParseAIUse(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestScrapingDomain_AcceptsRequestedSummary(t *testing.T) {
	tests := []struct {
		name   string
		domain *ScrapingDomain
		want   bool
	}{
		{name: "nil domain", domain: nil, want: true},
		{name: "empty ai_use", domain: &ScrapingDomain{AIUse: ""}, want: true},
		{name: "follow_site", domain: &ScrapingDomain{AIUse: AIUseFollowSite}, want: true},
		{name: "on_request", domain: &ScrapingDomain{AIUse: AIUseOnRequest}, want: true},
		{name: "off", domain: &ScrapingDomain{AIUse: AIUseOff}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.domain.AcceptsRequestedSummary(); got != tt.want {
				t.Fatalf("AcceptsRequestedSummary() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestScrapingDomain_AcceptsAutomaticAI(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		domain *ScrapingDomain
		want   bool
	}{
		{
			name:   "nil domain",
			domain: nil,
			want:   false,
		},
		{
			name: "empty ai_use rejected",
			domain: &ScrapingDomain{
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nAllow: /"),
			},
			want: false,
		},
		{
			name: "on_request rejected even with open robots",
			domain: &ScrapingDomain{
				AIUse:               AIUseOnRequest,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nAllow: /"),
			},
			want: false,
		},
		{
			name: "off rejected even with open robots",
			domain: &ScrapingDomain{
				AIUse:               AIUseOff,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nAllow: /"),
			},
			want: false,
		},
		{
			name: "never read not accepted",
			domain: &ScrapingDomain{
				AIUse: AIUseFollowSite,
			},
			want: false,
		},
		{
			name: "200 without fetched_at not accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtContent:    strPtr("User-agent: *\nAllow: /"),
			},
			want: false,
		},
		{
			name: "301 redirect not known",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(301),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr(""),
			},
			want: false,
		},
		{
			name: "100 informational not known",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(100),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr(""),
			},
			want: false,
		},
		{
			name: "600 invalid status not known",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(600),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr(""),
			},
			want: false,
		},
		{
			name: "404 accepted ignoring stored content",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(404),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("Content-Signal: ai-input=no\nUser-agent: ChatGPT-User\nDisallow: /"),
			},
			want: true,
		},
		{
			name: "410 without fetched_at accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(410),
			},
			want: true,
		},
		{
			name: "400 means the rules were not read: bad request",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(400),
				RobotsTxtFetchedAt:  &now,
				RobotsTxtContent:    strPtr("<html>Forbidden</html>"),
			},
			want: false,
		},
		{
			name: "401 means the rules were not read: needs a login",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(401),
				RobotsTxtFetchedAt:  &now,
				RobotsTxtContent:    strPtr("<html>Forbidden</html>"),
			},
			want: false,
		},
		{
			name: "403 means the rules were not read: refused",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(403),
				RobotsTxtFetchedAt:  &now,
				RobotsTxtContent:    strPtr("<html>Forbidden</html>"),
			},
			want: false,
		},
		{
			name: "429 means the rules were not read: too many requests",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(429),
				RobotsTxtFetchedAt:  &now,
				RobotsTxtContent:    strPtr("<html>Forbidden</html>"),
			},
			want: false,
		},
		{
			name: "503 with stored rules that turn away not accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(503),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: Claude-User\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "503 with stored text that turns nobody away not accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(503),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: GPTBot\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "503 with nothing stored not accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(503),
			},
			want: false,
		},
		{
			name: "200 empty body accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr(""),
			},
			want: true,
		},
		{
			name: "200 nil content accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
			},
			want: true,
		},
		{
			name: "204 accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(204),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr(""),
			},
			want: true,
		},
		{
			name: "only GPTBot turned away accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: GPTBot\nDisallow: /\n"),
			},
			want: true,
		},
		{
			name: "wildcard turned away but AI tokens allowed accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nDisallow: /\n\nUser-agent: ChatGPT-User\nAllow: /\n"),
			},
			want: true,
		},
		{
			name: "everyone turned away and no search or answer AI named",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nDisallow: /\n\nUser-agent: GPTBot\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "everyone turned away except from some paths",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nDisallow: /\nAllow: /images/"),
			},
			want: false,
		},
		{
			name: "everyone turned away and let back in",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nDisallow: /\nAllow: /"),
			},
			want: true,
		},
		{
			name: "named AI welcome even if another one falls under the wildcard",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nDisallow: /\n\nUser-agent: ChatGPT-User\nUser-agent: Claude-User\nAllow: /\n"),
			},
			want: true,
		},
		{
			name: "named AI turned away while everyone else is welcome",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: *\nAllow: /\n\nUser-agent: Claude-User\nDisallow: /\n"),
			},
			want: false,
		},
		{
			name: "ChatGPT-User disallowed",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "OAI-SearchBot disallowed with star",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: OAI-SearchBot\nDisallow: /*"),
			},
			want: false,
		},
		{
			name: "Claude-User disallowed case-insensitively with version",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("user-agent: claude-user/1.2\ndisallow: /"),
			},
			want: false,
		},
		{
			name: "Claude-SearchBot disallowed",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: Claude-SearchBot/2.0\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "Perplexity-User disallowed",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: Perplexity-User\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "PerplexityBot disallowed",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: PerplexityBot\nDisallow: /"),
			},
			want: false,
		},
		{
			name: "path-limited allow does not lift disallow root",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /\nAllow: /press/\n"),
			},
			want: false,
		},
		{
			name: "disallow subpath only accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /private/\n"),
			},
			want: true,
		},
		{
			name: "allow root in same group lifts disallow root",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /\nAllow: /\n"),
			},
			want: true,
		},
		{
			name: "merged groups allow root lifts earlier disallow root",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /\n\nUser-agent: ChatGPT-User\nAllow: /\n"),
			},
			want: true,
		},
		{
			name: "merged groups allow for another token does not lift",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /\n\nUser-agent: PerplexityBot\nAllow: /\n"),
			},
			want: false,
		},
		{
			name: "consecutive user-agent lines share group",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: GPTBot\nUser-agent: OAI-SearchBot\nDisallow: /\n"),
			},
			want: false,
		},
		{
			name: "other lines between user-agent lines do not split the group",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: Claude-User\nCrawl-delay: 5\nUser-agent: ExampleBot\nDisallow: /\n"),
			},
			want: false,
		},
		{
			name: "sitemap between user-agent lines does not split the group",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: PerplexityBot\nSitemap: https://example.com/s.xml\nUser-agent: ExampleBot\nDisallow: /\n"),
			},
			want: false,
		},
		{
			name: "user-agent after rule starts new group",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /private/\nUser-agent: GPTBot\nDisallow: /\n"),
			},
			want: true,
		},
		{
			name: "BOM CRLF inline comments and spaces around colon",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("\uFEFFUser-agent : ChatGPT-User/1.0 # bot\r\nDisallow : / # block all\r\n"),
			},
			want: false,
		},
		{
			name: "inline comment containing disallow is ignored",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("# User-agent: ChatGPT-User\n# Disallow: /\n"),
			},
			want: true,
		},
		{
			name: "content-signal ai-input=no blocks",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("Content-Signal: ai-input=no\n"),
			},
			want: false,
		},
		{
			name: "content-signal ai-input=no with spacing and mixed case blocks",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("content-signal : search=yes, ai-input = NO # inline\n"),
			},
			want: false,
		},
		{
			name: "content-signal in comment ignored",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("# Content-Signal: ai-input=no\nUser-agent: *\nAllow: / # Content-Signal: ai-input=no\n"),
			},
			want: true,
		},
		{
			name: "content-signal ai-train=no only accepted",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("Content-Signal: ai-train=no, search=yes, ai-input=yes\n"),
			},
			want: true,
		},
		{
			name: "content-signal ai-input=no-extra does not match",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("Content-Signal: ai-input=no-extra\n"),
			},
			want: true,
		},
		{
			name: "content-signal inside BOM and CRLF",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("\uFEFFContent-Signal : ai-input=no\r\n"),
			},
			want: false,
		},
		{
			name: "commented allow root does not lift disallow root",
			domain: &ScrapingDomain{
				AIUse:               AIUseFollowSite,
				RobotsTxtLastStatus: intPtr(200),
				RobotsTxtFetchedAt:  timePtr(now),
				RobotsTxtContent:    strPtr("User-agent: ChatGPT-User\nDisallow: /\n# Allow: /\n"),
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.domain.AcceptsAutomaticAI(); got != tt.want {
				t.Fatalf("AcceptsAutomaticAI() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRobotsBlocksAutomaticAI_RepeatedLinesStayCheap(t *testing.T) {
	content := strings.Repeat("User-agent: Claude-User\n", 10_000) + strings.Repeat("Disallow: /\n", 20_000)

	start := time.Now()
	if !robotsBlocksAutomaticAI(content) {
		t.Fatal("want the site to turn AI away")
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("reading repeated lines took %s", took)
	}
}
