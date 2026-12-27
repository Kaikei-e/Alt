package usecase

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"rag-orchestrator/internal/domain"
)

// questionTimeZone is where the reader's "today" begins and ends.
var questionTimeZone = time.FixedZone("JST", 9*60*60)

// questionPeriodPattern matches one period expression with the words around it
// that change its meaning. "Today" is only a date when it is not part of a
// name ("USA Today"), hence the case-sensitive alternatives.
var questionPeriodPattern = regexp.MustCompile(
	`(一昨日|おととい|昨日|今日|本日|今週|先週|今月|先月)(から|以降|以来|まで|以前|より|に比べ|と比べ)?` +
		`|(?:過去|直近|ここ)\s*([0-9０-９]{1,3})\s*(日|週|[かヶカヵケ箇]月)` +
		`|(since\s+)?(?:\b(today|yesterday)\b|^(Today|Yesterday)\b|\b((?i:this|last)\s+(?:week|month))\b)` +
		`|\b(?i:past|last)\s+([0-9]{1,3})\s+(day|week|month)s?\b`)

// unlimitedIntents need articles from outside the period a question mentions.
var unlimitedIntents = []IntentType{
	IntentCausalExplanation, IntentComparison, IntentFactCheck, IntentArticleScoped,
}

// questionPeriod returns the span of publication time a question asks about,
// or nil when it names none, or more than one.
func questionPeriod(question string, intent IntentType, now time.Time) *domain.Period {
	if slices.Contains(unlimitedIntents, intent) {
		return nil
	}
	matches := questionPeriodPattern.FindAllStringSubmatch(question, -1)
	if len(matches) != 1 {
		return nil
	}
	m := matches[0]

	if m[3] != "" {
		return spanBefore(now, m[3], m[4])
	}
	if m[9] != "" {
		return spanBefore(now, m[9], m[10])
	}

	openEnded := m[5] != ""
	switch m[2] {
	case "":
	case "から", "以降", "以来":
		openEnded = true
	default:
		return nil
	}
	period := calendarPeriod(strings.ToLower(m[1]+m[6]+m[7]+strings.Join(strings.Fields(m[8]), " ")), now)
	if openEnded || period.To.After(now) {
		period.To = now
	}
	return &period
}

func calendarPeriod(name string, now time.Time) domain.Period {
	local := now.In(questionTimeZone)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, questionTimeZone)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	first := today.AddDate(0, 0, 1-today.Day())

	switch name {
	case "今日", "本日", "today":
		return domain.Period{From: today, To: today.AddDate(0, 0, 1)}
	case "昨日", "yesterday":
		return domain.Period{From: today.AddDate(0, 0, -1), To: today}
	case "一昨日", "おととい":
		return domain.Period{From: today.AddDate(0, 0, -2), To: today.AddDate(0, 0, -1)}
	case "今週", "this week":
		return domain.Period{From: monday, To: monday.AddDate(0, 0, 7)}
	case "先週", "last week":
		return domain.Period{From: monday.AddDate(0, 0, -7), To: monday}
	case "今月", "this month":
		return domain.Period{From: first, To: first.AddDate(0, 1, 0)}
	case "先月", "last month":
		return domain.Period{From: first.AddDate(0, -1, 0), To: first}
	default:
		panic("questionPeriod: pattern names a period calendarPeriod does not know: " + name)
	}
}

// spanBefore returns the count units that end now, or nil for a count of zero.
func spanBefore(now time.Time, count, unit string) *domain.Period {
	n, err := strconv.Atoi(strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return r - '０' + '0'
		}
		return r
	}, count))
	if err != nil || n == 0 {
		return nil
	}
	from := now.AddDate(0, -n, 0)
	switch unit {
	case "日", "day":
		from = now.AddDate(0, 0, -n)
	case "週", "week":
		from = now.AddDate(0, 0, -7*n)
	}
	return &domain.Period{From: from, To: now}
}
