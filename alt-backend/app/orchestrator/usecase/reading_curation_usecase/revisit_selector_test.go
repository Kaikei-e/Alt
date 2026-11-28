package reading_curation_usecase

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
)

func testUUID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("00000000-0000-4000-8000-%012d", n))
}

func day(s string) time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return d
}

// cand builds a candidate saved `ageDays` calendar days (UTC) before localDate.
func cand(n, article, ageDays int, localDate string, stance domain.AnnotationStance) RevisitCandidate {
	created := day(localDate).AddDate(0, 0, -ageDays).Add(13*time.Hour + 5*time.Minute)
	return RevisitCandidate{
		AnnotationID: testUUID(n),
		ArticleID:    testUUID(1000 + article),
		Stance:       stance,
		CreatedAt:    created,
	}
}

func ids(sel []RevisitSelection) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(sel))
	for _, s := range sel {
		out = append(out, s.AnnotationID)
	}
	return out
}

func TestRevisitAgeBand(t *testing.T) {
	tests := []struct {
		days int
		want int
	}{
		{0, 0}, {3, 0}, {4, 1}, {14, 1}, {15, 2}, {60, 2}, {61, 3}, {400, 3},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, revisitAgeBand(tt.days), "days=%d", tt.days)
	}
}

func TestRevisitDaysSince_UTCOffsetZero(t *testing.T) {
	local := day("2026-11-28")
	assert.Equal(t, 1, revisitDaysSince(local, time.Date(2026, 11, 27, 23, 59, 0, 0, time.UTC), 0))
	assert.Equal(t, 0, revisitDaysSince(local, time.Date(2026, 11, 28, 0, 1, 0, 0, time.UTC), 0))
	// A created_at on a later date than local_date clamps to 0.
	assert.Equal(t, 0, revisitDaysSince(local, time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC), 0))
}

// Around client midnight the UTC date and the client's date differ; the offset
// decides which calendar day a takeaway belongs to.
func TestRevisitDaysSince_MidnightBoundaryWithOffset(t *testing.T) {
	local := day("2026-11-28")
	// 2026-11-27T20:00Z is 05:00 on 11-28 in JST (+540): same local day.
	jstMorning := time.Date(2026, 11, 27, 20, 0, 0, 0, time.UTC)
	assert.Equal(t, 0, revisitDaysSince(local, jstMorning, 540))
	assert.Equal(t, 1, revisitDaysSince(local, jstMorning, 0))
	// 2026-11-28T02:00Z is 21:00 on 11-27 in UTC-5: one local day ago.
	usEvening := time.Date(2026, 11, 28, 2, 0, 0, 0, time.UTC)
	assert.Equal(t, 1, revisitDaysSince(local, usEvening, -300))
	assert.Equal(t, 0, revisitDaysSince(local, usEvening, 0))
	// Exactly local midnight belongs to the new day; one minute before to the old one.
	assert.Equal(t, 0, revisitDaysSince(local, time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC), 540))
	assert.Equal(t, 1, revisitDaysSince(local, time.Date(2026, 11, 27, 14, 59, 0, 0, time.UTC), 540))
}

func TestSelectRevisit_DaysSinceSavedUsesClientOffset(t *testing.T) {
	// An open question is always selected, so no date-hash thinning interferes.
	c := RevisitCandidate{
		AnnotationID: testUUID(1), ArticleID: testUUID(1001), Stance: domain.StanceQuestion,
		CreatedAt: time.Date(2026, 11, 27, 20, 0, 0, 0, time.UTC),
	}
	utc := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: []RevisitCandidate{c}})
	require.Len(t, utc, 1)
	assert.Equal(t, 1, utc[0].DaysSinceSaved)

	jst := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), UTCOffsetMinutes: 540, Candidates: []RevisitCandidate{c}})
	require.Len(t, jst, 1)
	assert.Equal(t, 0, jst[0].DaysSinceSaved)
}

func TestSelectRevisit_EmptyAndSingle(t *testing.T) {
	assert.Empty(t, SelectRevisit(RevisitInput{LocalDate: day("2026-11-28")}))

	one := []RevisitCandidate{cand(1, 1, 30, "2026-11-28", domain.StanceInsight)}
	got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: one})
	assert.LessOrEqual(t, len(got), 1)
	for _, s := range got {
		assert.Equal(t, ReasonSavedDaysAgo, s.Reason)
		assert.Equal(t, 30, s.DaysSinceSaved)
	}
}

func TestSelectRevisit_SameDateSameResult(t *testing.T) {
	var cs []RevisitCandidate
	for i := 1; i <= 12; i++ {
		cs = append(cs, cand(i, i, 5+i, "2026-11-28", domain.StanceInsight))
	}
	in := RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs}
	first, second := ids(SelectRevisit(in)), ids(SelectRevisit(in))
	assert.Equal(t, first, second)
}

func TestSelectRevisit_DateRolloverChangesSelection(t *testing.T) {
	var cs []RevisitCandidate
	for i := 1; i <= 30; i++ {
		cs = append(cs, cand(i, i, 100+i, "2026-11-28", domain.StanceInsight)) // all in the 61+ band
	}
	first := ids(SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs}))
	changed := false
	for d := 1; d <= 10; d++ {
		next := day("2026-11-28").AddDate(0, 0, d)
		if fmt.Sprint(first) != fmt.Sprint(ids(SelectRevisit(RevisitInput{LocalDate: next, Candidates: cs}))) {
			changed = true
			break
		}
	}
	assert.True(t, changed, "selection must rotate as local_date advances")
}

func TestSelectRevisit_MaxFourAndOnePerArticle(t *testing.T) {
	var cs []RevisitCandidate
	for i := 1; i <= 40; i++ {
		cs = append(cs, cand(i, i, 1+i*3, "2026-11-28", domain.StanceInsight))
	}
	got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs})
	assert.Len(t, got, MaxRevisitItems)

	// Many takeaways on a single article collapse to one.
	var same []RevisitCandidate
	for i := 1; i <= 20; i++ {
		same = append(same, cand(i, 1, 70+i, "2026-11-28", domain.StanceInsight))
	}
	for d := 0; d < 20; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: same})
		assert.LessOrEqual(t, len(got), 1, "d=%d", d)
	}
}

func TestSelectRevisit_PerArticleDedupeAcrossBands(t *testing.T) {
	cs := []RevisitCandidate{
		cand(1, 1, 1, "2026-11-28", domain.StanceInsight),
		cand(2, 1, 100, "2026-11-28", domain.StanceInsight),
		cand(3, 1, 20, "2026-11-28", domain.StanceInsight),
		cand(4, 1, 8, "2026-11-28", domain.StanceInsight),
	}
	for d := 0; d < 30; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: cs})
		assert.LessOrEqual(t, len(got), 1)
	}
}

func TestSelectRevisit_SingleItemShowsEveryDay(t *testing.T) {
	one := []RevisitCandidate{cand(1, 1, 200, "2026-11-28", domain.StanceInsight)}
	for d := 0; d < 60; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: one})
		require.Len(t, got, 1, "d=%d", d)
		assert.Equal(t, ReasonSavedDaysAgo, got[0].Reason)
		assert.Equal(t, testUUID(1), got[0].AnnotationID)
	}
}

func TestSelectRevisit_TwoItemsNeverEmptyButStillThinned(t *testing.T) {
	two := []RevisitCandidate{
		cand(1, 1, 200, "2026-11-28", domain.StanceInsight),
		cand(2, 2, 210, "2026-11-28", domain.StanceInsight),
	}
	sizes := map[int]int{}
	for d := 0; d < 60; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: two})
		require.NotEmpty(t, got, "d=%d", d)
		sizes[len(got)]++
	}
	assert.Positive(t, sizes[1], "thinning still shows a single item on some days")
}

func TestSelectRevisit_AllHiddenStaysEmpty(t *testing.T) {
	hidden := day("2026-11-01")
	c := cand(1, 1, 200, "2026-11-28", domain.StanceInsight)
	c.HiddenAt = &hidden
	assert.Empty(t, SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: []RevisitCandidate{c}}))
}

func TestSelectRevisit_LargeBandIsNotThinned(t *testing.T) {
	var cs []RevisitCandidate
	for i := 1; i <= 6; i++ {
		cs = append(cs, cand(i, i, 100+i, "2026-11-28", domain.StanceInsight))
	}
	for d := 0; d < 30; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: cs})
		assert.Len(t, got, 4, "d=%d", d)
	}
}

func TestSelectRevisit_MixesBands(t *testing.T) {
	var cs []RevisitCandidate
	// four bands, three items each so no band is thinned
	n := 1
	for _, age := range []int{1, 8, 30, 120} {
		for k := 0; k < 3; k++ {
			cs = append(cs, cand(n, n, age+k, "2026-11-28", domain.StanceInsight))
			n++
		}
	}
	got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs})
	require.Len(t, got, 4)
	seen := map[int]bool{}
	for _, s := range got {
		seen[revisitAgeBand(s.DaysSinceSaved)] = true
	}
	assert.Len(t, seen, 4, "one item from every age band when each has candidates")
}

func TestSelectRevisit_OpenQuestionFirstAndAtMostOne(t *testing.T) {
	cs := []RevisitCandidate{
		cand(1, 1, 10, "2026-11-28", domain.StanceQuestion),
		cand(2, 2, 20, "2026-11-28", domain.StanceQuestion),
		cand(3, 3, 30, "2026-11-28", domain.StanceInsight),
		cand(4, 4, 40, "2026-11-28", domain.StanceInsight),
		cand(5, 5, 90, "2026-11-28", domain.StanceInsight),
		cand(6, 6, 91, "2026-11-28", domain.StanceInsight),
	}
	got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs})
	require.NotEmpty(t, got)
	assert.Equal(t, ReasonOpenQuestion, got[0].Reason)
	questions := 0
	for _, s := range got {
		if s.Reason == ReasonOpenQuestion {
			questions++
		}
	}
	assert.Equal(t, 1, questions)
	// the other question is not shown as a plain saved-days-ago item either
	for _, s := range got[1:] {
		assert.NotContains(t, []uuid.UUID{testUUID(1), testUUID(2)}, s.AnnotationID)
	}
}

func TestSelectRevisit_ResolvedQuestionIsNotOpen(t *testing.T) {
	resolved := day("2026-11-27")
	q := cand(1, 1, 10, "2026-11-28", domain.StanceQuestion)
	q.ResolvedAt = &resolved
	cs := []RevisitCandidate{q, cand(2, 2, 100, "2026-11-28", domain.StanceInsight), cand(3, 3, 101, "2026-11-28", domain.StanceInsight), cand(4, 4, 102, "2026-11-28", domain.StanceInsight)}
	for d := 0; d < 20; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: cs})
		for _, s := range got {
			assert.NotEqual(t, ReasonOpenQuestion, s.Reason)
		}
	}
}

func TestSelectRevisit_HiddenNeverSelected(t *testing.T) {
	hidden := day("2026-11-27")
	var cs []RevisitCandidate
	for i := 1; i <= 10; i++ {
		c := cand(i, i, 100+i, "2026-11-28", domain.StanceInsight)
		if i <= 5 {
			c.HiddenAt = &hidden
		}
		cs = append(cs, c)
	}
	q := cand(20, 20, 3, "2026-11-28", domain.StanceQuestion)
	q.HiddenAt = &hidden
	cs = append(cs, q)
	for d := 0; d < 30; d++ {
		got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28").AddDate(0, 0, d), Candidates: cs})
		for _, s := range got {
			for i := 1; i <= 5; i++ {
				assert.NotEqual(t, testUUID(i), s.AnnotationID)
			}
			assert.NotEqual(t, testUUID(20), s.AnnotationID)
			assert.NotEqual(t, ReasonOpenQuestion, s.Reason)
		}
	}
}

func TestSelectRevisit_RelatedLane(t *testing.T) {
	var cs []RevisitCandidate
	for i := 1; i <= 8; i++ {
		cs = append(cs, cand(i, i, 100+i, "2026-11-28", domain.StanceInsight))
	}
	related := []RelatedRecentCandidate{
		{Takeaway: cand(50, 50, 40, "2026-11-28", domain.StanceInsight), OriginArticleID: testUUID(900), OriginTitle: "Recent Origin A"},
		{Takeaway: cand(51, 51, 41, "2026-11-28", domain.StanceInsight), OriginArticleID: testUUID(901), OriginTitle: "Recent Origin B"},
	}
	cs = append(cs, related[0].Takeaway, related[1].Takeaway)

	off := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs})
	for _, s := range off {
		assert.NotEqual(t, ReasonRelatedRecentRead, s.Reason)
	}

	on := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: cs, Related: related})
	lane := 0
	for _, s := range on {
		if s.Reason == ReasonRelatedRecentRead {
			lane++
			assert.Equal(t, testUUID(50), s.AnnotationID, "first related candidate wins")
			assert.Equal(t, testUUID(900), s.RelatedArticleID)
			assert.Equal(t, "Recent Origin A", s.RelatedArticleTitle)
		}
	}
	assert.Equal(t, 1, lane)
	assert.LessOrEqual(t, len(on), MaxRevisitItems)
	// the lane takeaway is not repeated as a plain saved-days-ago row
	count := 0
	for _, s := range on {
		if s.AnnotationID == testUUID(50) {
			count++
		}
	}
	assert.Equal(t, 1, count)
}

func TestSelectRevisit_RelatedLaneSkipsDuplicateArticleAndQuestion(t *testing.T) {
	q := cand(1, 1, 5, "2026-11-28", domain.StanceQuestion)
	related := []RelatedRecentCandidate{
		{Takeaway: cand(2, 1, 40, "2026-11-28", domain.StanceInsight), OriginArticleID: testUUID(900), OriginTitle: "same article as the question"},
		{Takeaway: cand(3, 3, 40, "2026-11-28", domain.StanceInsight), OriginArticleID: testUUID(901), OriginTitle: "fine"},
	}
	got := SelectRevisit(RevisitInput{LocalDate: day("2026-11-28"), Candidates: []RevisitCandidate{q, related[0].Takeaway, related[1].Takeaway}, Related: related})
	require.GreaterOrEqual(t, len(got), 2)
	assert.Equal(t, ReasonOpenQuestion, got[0].Reason)
	assert.Equal(t, ReasonRelatedRecentRead, got[1].Reason)
	assert.Equal(t, testUUID(3), got[1].AnnotationID)
}

func TestSelectRevisit_RelatedLaneIgnoresHiddenTakeaway(t *testing.T) {
	hidden := day("2026-11-27")
	tk := cand(2, 2, 40, "2026-11-28", domain.StanceInsight)
	tk.HiddenAt = &hidden
	got := SelectRevisit(RevisitInput{
		LocalDate: day("2026-11-28"),
		Related:   []RelatedRecentCandidate{{Takeaway: tk, OriginArticleID: testUUID(900), OriginTitle: "x"}},
	})
	assert.Empty(t, got)
}
