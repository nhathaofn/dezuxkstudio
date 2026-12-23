package studio

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"app/internal/apperr"
	"app/internal/contracts"
	domainstudio "app/internal/domain/studio"
	"app/internal/progress"
)

// WaitForQueue blocks cleanly using job-completion notifications and configured poll intervals
// until all matching queued/submitted/polling jobs finish (or a bounded timeout expires).
func (s *Service) WaitForQueue(ctx context.Context, p contracts.StudioQueueWaitPayload) (contracts.StudioQueueWaitResult, error) {
	if s.repo == nil {
		return contracts.StudioQueueWaitResult{}, apperr.Unavailable("studio repository unavailable").
			WithMsg("errors.studio.service_unavailable", nil)
	}
	if err := p.Validate(); err != nil {
		return contracts.StudioQueueWaitResult{}, err
	}

	maxWait := s.cfg.QueueWaitMaxDuration
	if maxWait <= 0 {
		maxWait = 10 * time.Minute
	}
	if p.TimeoutSec > 0 {
		reqWait := time.Duration(p.TimeoutSec) * time.Second
		if reqWait < maxWait {
			maxWait = reqWait
		}
	}
	pollInt := s.cfg.QueueWaitPollInterval
	if pollInt <= 0 {
		pollInt = 2 * time.Second
	}

	wantJobIDs := toSet(p.JobIDs)
	ids := make([]string, 0, len(wantJobIDs))
	for id := range wantJobIDs {
		ids = append(ids, id)
	}
	if len(p.JobIDs) > 0 && len(ids) == 0 {
		return contracts.StudioQueueWaitResult{}, apperr.Validation("job IDs must not be blank")
	}
	collect := func(final bool) (contracts.StudioQueueWaitResult, error) {
		counts, jobs, err := s.repo.QueueSnapshot(ctx, strings.TrimSpace(p.ProjectID), strings.TrimSpace(p.EpisodeID), ids, s.cfg.WorkflowPlanJobScanLimit, final)
		if err != nil {
			return contracts.StudioQueueWaitResult{}, err
		}
		if len(ids) > 0 {
			found := 0
			for _, n := range counts {
				found += n
			}
			if found != len(ids) {
				return contracts.StudioQueueWaitResult{}, apperr.Validation("one or more jobs are missing from the requested queue")
			}
		}
		res := contracts.StudioQueueWaitResult{
			SucceededCount: counts[domainstudio.JobSucceeded],
			FailedCount:    counts[domainstudio.JobFailed],
			CanceledCount:  counts[domainstudio.JobCanceled],
			PausedCount:    counts[domainstudio.JobPaused],
			PendingCount:   counts[domainstudio.JobQueued] + counts[domainstudio.JobSubmitted] + counts[domainstudio.JobPolling],
		}
		if jobs != nil {
			res.Jobs = jobsToDTO(jobs)
		}
		res.AllDone = res.PendingCount == 0 && res.PausedCount == 0
		res.Summary = fmt.Sprintf("%d succeeded, %d failed, %d pending, %d paused, %d canceled",
			res.SucceededCount, res.FailedCount, res.PendingCount, res.PausedCount, res.CanceledCount)
		return res, nil
	}

	waitCtx, cancelWait := context.WithTimeout(ctx, maxWait)
	defer cancelWait()

	ch, unsub := s.subscribeQueueWait()
	defer unsub()

	ticker := time.NewTicker(pollInt)
	defer ticker.Stop()

	for {
		res, err := collect(false)
		if err != nil {
			return contracts.StudioQueueWaitResult{}, err
		}
		doneCount := res.SucceededCount + res.FailedCount + res.CanceledCount
		total := doneCount + res.PendingCount + res.PausedCount
		var pct float64
		if total > 0 {
			pct = float64(doneCount) / float64(total) * 100.0
		} else {
			pct = 100.0
		}
		progress.Report(ctx, progress.Update{
			Percent: pct,
			Message: fmt.Sprintf("Waiting for studio queue (%d/%d finished, %d active)…", doneCount, total, res.PendingCount),
			Key:     "studio.progress.queue_wait",
			Params: map[string]string{
				"succeeded": strconv.Itoa(res.SucceededCount),
				"failed":    strconv.Itoa(res.FailedCount),
				"active":    strconv.Itoa(res.PendingCount),
			},
		})
		if res.PendingCount == 0 {
			return res, nil
		}

		select {
		case <-ctx.Done():
			return contracts.StudioQueueWaitResult{}, ctx.Err()
		case <-waitCtx.Done():
			finalRes, ferr := collect(true)
			if ferr != nil {
				return contracts.StudioQueueWaitResult{}, ferr
			}
			finalRes.TimedOut = finalRes.PendingCount > 0
			return finalRes, nil
		case <-ch:
		case <-ticker.C:
		}
	}
}
