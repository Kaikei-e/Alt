package job

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Job defines a periodic background job.
type Job struct {
	Name     string
	Interval time.Duration
	Timeout  time.Duration
	// Fn must return an error when there was work and none of it got done. nil
	// counts as progress, which is what ScheduledJobNotProgressing watches.
	Fn           func(ctx context.Context) error
	NextInterval func() time.Duration
}

// maxSilence is how long the job may go without progress: two missed runs.
func (j Job) maxSilence() time.Duration {
	return 2*j.Interval + j.Timeout
}

// JobScheduler manages periodic background jobs with context-aware shutdown.
type JobScheduler struct {
	jobs         []Job
	wg           sync.WaitGroup
	lastProgress metric.Float64Gauge
	maxSilence   metric.Float64Gauge
}

// NewJobScheduler creates a new scheduler.
func NewJobScheduler() *JobScheduler {
	meter := otel.Meter("alt.job-scheduler")
	lastProgress, _ := meter.Float64Gauge("alt_job_last_progress_timestamp_seconds",
		metric.WithDescription("Wall-clock time of the job's last run that handled something or found nothing waiting"))
	maxSilence, _ := meter.Float64Gauge("alt_job_max_silence_seconds",
		metric.WithDescription("How old the job's last progress may get before it counts as stopped"))
	return &JobScheduler{lastProgress: lastProgress, maxSilence: maxSilence}
}

// Add registers a job to be run when Start is called.
func (s *JobScheduler) Add(j Job) {
	s.jobs = append(s.jobs, j)
}

// JobNames returns the names of the registered jobs in registration order.
// Which jobs a binary registers is itself a decision worth asserting on — the
// harvester deliberately omits some (see RegisterHarvesterJobs) — and there is
// otherwise no way to observe the registration without running the jobs.
func (s *JobScheduler) JobNames() []string {
	names := make([]string, 0, len(s.jobs))
	for _, j := range s.jobs {
		names = append(names, j.Name)
	}
	return names
}

// Start launches all registered jobs as goroutines. Each job runs immediately
// on start, then repeats at its configured interval. All jobs stop when ctx
// is cancelled.
func (s *JobScheduler) Start(ctx context.Context) {
	for _, j := range s.jobs {
		s.maxSilence.Record(ctx, j.maxSilence().Seconds(), jobNameAttr(j))
		s.wg.Add(1)
		go s.runJob(ctx, j)
	}
}

func (s *JobScheduler) runJob(ctx context.Context, j Job) {
	defer s.wg.Done()

	// Run immediately on start
	s.executeJob(ctx, j)

	if j.NextInterval != nil {
		timer := time.NewTimer(j.NextInterval())
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				slog.InfoContext(ctx, "job stopping", "job", j.Name)
				return
			case <-timer.C:
				s.executeJob(ctx, j)
				timer.Reset(j.NextInterval())
			}
		}
	}

	ticker := time.NewTicker(j.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "job stopping", "job", j.Name)
			return
		case <-ticker.C:
			s.executeJob(ctx, j)
		}
	}
}

func (s *JobScheduler) executeJob(ctx context.Context, j Job) {
	// Check if parent context is already cancelled
	if ctx.Err() != nil {
		return
	}

	// A panic in j.Fn (e.g. a Rule-8 nil-guard panic, or an unexpected nil
	// dereference) must not take the whole process down with it — that
	// would crash every other scheduled job along with it, with no restart.
	// Recovering here keeps the scheduler alive for the next tick and for
	// every other registered job; it does not paper over the underlying bug
	// (still logged at Error level), and it does not by itself fix any
	// outbox row left in a non-terminal state by the aborted job body.
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "job panicked", "job", j.Name, "panic", r)
		}
	}()

	jobCtx, cancel := context.WithTimeout(ctx, j.Timeout)
	defer cancel()

	if err := j.Fn(jobCtx); err != nil {
		slog.ErrorContext(ctx, "job failed", "job", j.Name, "error", err)
		return
	}
	s.lastProgress.Record(ctx, float64(time.Now().Unix()), jobNameAttr(j))
}

func jobNameAttr(j Job) metric.MeasurementOption {
	return metric.WithAttributes(attribute.String("job_name", j.Name))
}

// Shutdown blocks until all running jobs complete.
func (s *JobScheduler) Shutdown() {
	s.wg.Wait()
}
