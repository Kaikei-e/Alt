package reading_curation_usecase

import (
	"hash/fnv"
	"sort"
	"time"

	"github.com/google/uuid"

	"alt/domain"
)

// RevisitSelectorVersion identifies the selection rules below. Any change to
// them must bump this value so past displays stay reproducible.
const RevisitSelectorVersion int32 = 1

// MaxRevisitItems caps the number of rows selected for one local date.
const MaxRevisitItems = 4

type RevisitReason int

const (
	ReasonSavedDaysAgo RevisitReason = iota + 1
	ReasonOpenQuestion
	ReasonRelatedRecentRead
)

// RevisitCandidate is one non-deleted takeaway offered to the selector.
type RevisitCandidate struct {
	AnnotationID uuid.UUID
	ArticleID    uuid.UUID
	Stance       domain.AnnotationStance
	CreatedAt    time.Time
	HiddenAt     *time.Time
	ResolvedAt   *time.Time
}

// RelatedRecentCandidate is a takeaway on a target article that is connected to
// an article the user read in the last 48 hours.
type RelatedRecentCandidate struct {
	Takeaway        RevisitCandidate
	OriginArticleID uuid.UUID
	OriginTitle     string
}

// RevisitInput is everything the selector depends on. LocalDate is the
// client's calendar date (time-of-day ignored) and UTCOffsetMinutes its fixed
// offset from UTC, used to bucket created_at into the client's calendar days.
// An empty Related slice means the related-read lane is off.
type RevisitInput struct {
	LocalDate        time.Time
	UTCOffsetMinutes int
	Candidates       []RevisitCandidate
	Related          []RelatedRecentCandidate
}

type RevisitSelection struct {
	AnnotationID        uuid.UUID
	ArticleID           uuid.UUID
	Reason              RevisitReason
	DaysSinceSaved      int
	RelatedArticleID    uuid.UUID
	RelatedArticleTitle string
}

// Age bands in whole calendar days: 0-3, 4-14, 15-60, 61+.
func revisitAgeBand(days int) int {
	switch {
	case days <= 3:
		return 0
	case days <= 14:
		return 1
	case days <= 60:
		return 2
	default:
		return 3
	}
}

// revisitDaysSince returns the calendar-day distance between localDate and the
// date of createdAt as seen by a client at the given fixed UTC offset, clamped
// at 0.
func revisitDaysSince(localDate, createdAt time.Time, utcOffsetMinutes int) int {
	l := time.Date(localDate.Year(), localDate.Month(), localDate.Day(), 0, 0, 0, 0, time.UTC)
	c := createdAt.In(time.FixedZone("client", utcOffsetMinutes*60))
	cd := time.Date(c.Year(), c.Month(), c.Day(), 0, 0, 0, 0, time.UTC)
	d := int(l.Sub(cd).Hours() / 24)
	if d < 0 {
		return 0
	}
	return d
}

// fnv1a64 hashes salt+localDate+annotationID with 64-bit FNV-1a.
func fnv1a64(salt, localDate string, id uuid.UUID) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(salt + localDate + id.String()))
	return h.Sum64()
}

// thinThreshold is the largest band that is thinned. Bands with more
// candidates than this are used whole.
const thinThreshold = 2

// SelectRevisit is a pure, versioned (RevisitSelectorVersion) function.
//
// Rules, in order:
//  1. Hidden candidates are dropped.
//  2. At most one unresolved QUESTION leads (OPEN_QUESTION); among open
//     questions the lowest FNV-1a(local_date+annotation_id) wins, so the
//     choice rotates daily.
//  3. At most one related-read takeaway follows (RELATED_RECENT_READ): the
//     first Related entry, in the order given, that is not hidden and does not
//     repeat an article or annotation already chosen.
//  4. Remaining slots are filled from four age bands. Within a band items are
//     ordered by FNV-1a(local_date+annotation_id). A band holding at most
//     thinThreshold items keeps each item only on days where
//     FNV-1a("thin:"+local_date+annotation_id) is even, so a lone item does
//     not appear every day. Bands are drawn round-robin from the oldest band
//     to the newest.
//  5. One takeaway per article; at most MaxRevisitItems rows.
//  6. If the steps above select nothing while a non-hidden takeaway exists, the
//     one with the lowest FNV-1a(local_date+annotation_id) is shown
//     (SAVED_DAYS_AGO), so thinning never empties a day.
func SelectRevisit(in RevisitInput) []RevisitSelection {
	localDate := in.LocalDate.Format("2006-01-02")
	var out []RevisitSelection
	usedArticles := map[uuid.UUID]bool{}
	usedAnnotations := map[uuid.UUID]bool{}

	take := func(c RevisitCandidate, reason RevisitReason, relID uuid.UUID, relTitle string) {
		usedArticles[c.ArticleID] = true
		usedAnnotations[c.AnnotationID] = true
		out = append(out, RevisitSelection{
			AnnotationID:        c.AnnotationID,
			ArticleID:           c.ArticleID,
			Reason:              reason,
			DaysSinceSaved:      revisitDaysSince(in.LocalDate, c.CreatedAt, in.UTCOffsetMinutes),
			RelatedArticleID:    relID,
			RelatedArticleTitle: relTitle,
		})
	}

	visible := make([]RevisitCandidate, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		if c.HiddenAt == nil {
			visible = append(visible, c)
		}
	}

	var openQuestion *RevisitCandidate
	for i := range visible {
		c := visible[i]
		if c.Stance != domain.StanceQuestion || c.ResolvedAt != nil {
			continue
		}
		if openQuestion == nil || lessByHash("", localDate, c, *openQuestion) {
			openQuestion = &visible[i]
		}
	}
	if openQuestion != nil {
		take(*openQuestion, ReasonOpenQuestion, uuid.Nil, "")
	}

	for _, r := range in.Related {
		t := r.Takeaway
		if t.HiddenAt != nil || usedArticles[t.ArticleID] || usedAnnotations[t.AnnotationID] {
			continue
		}
		take(t, ReasonRelatedRecentRead, r.OriginArticleID, r.OriginTitle)
		break
	}

	var bands [4][]RevisitCandidate
	for _, c := range visible {
		if usedAnnotations[c.AnnotationID] {
			continue
		}
		b := revisitAgeBand(revisitDaysSince(in.LocalDate, c.CreatedAt, in.UTCOffsetMinutes))
		bands[b] = append(bands[b], c)
	}
	for b := range bands {
		items := bands[b]
		if len(items) <= thinThreshold {
			kept := items[:0:0]
			for _, c := range items {
				if fnv1a64("thin:", localDate, c.AnnotationID)%2 == 0 {
					kept = append(kept, c)
				}
			}
			items = kept
		}
		sort.SliceStable(items, func(i, j int) bool { return lessByHash("", localDate, items[i], items[j]) })
		bands[b] = items
	}

	for round := 0; len(out) < MaxRevisitItems; round++ {
		progressed := false
		for b := len(bands) - 1; b >= 0 && len(out) < MaxRevisitItems; b-- {
			items := bands[b]
			// advance past items whose article is already taken
			for len(items) > 0 && usedArticles[items[0].ArticleID] {
				items = items[1:]
			}
			bands[b] = items
			if len(items) == 0 {
				continue
			}
			take(items[0], ReasonSavedDaysAgo, uuid.Nil, "")
			bands[b] = items[1:]
			progressed = true
		}
		if !progressed {
			break
		}
	}

	if len(out) == 0 && len(visible) > 0 {
		// Thinning must not blank a day while eligible takeaways exist.
		pick := visible[0]
		for _, c := range visible[1:] {
			if lessByHash("", localDate, c, pick) {
				pick = c
			}
		}
		take(pick, ReasonSavedDaysAgo, uuid.Nil, "")
	}
	return out
}

func lessByHash(salt, localDate string, a, b RevisitCandidate) bool {
	ha, hb := fnv1a64(salt, localDate, a.AnnotationID), fnv1a64(salt, localDate, b.AnnotationID)
	if ha != hb {
		return ha < hb
	}
	return a.AnnotationID.String() < b.AnnotationID.String()
}
