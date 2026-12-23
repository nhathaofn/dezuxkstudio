package studio

import (
	"app/internal/apperr"
	d "app/internal/domain/studio"
	"context"
	"testing"
)

type dedupRepo struct {
	d.Repository
	jobs map[string]d.Job
}

func (r *dedupRepo) GetJobByIdempotencyKey(_ context.Context, k string) (d.Job, error) {
	if j, ok := r.jobs[k]; ok {
		return j, nil
	}
	return d.Job{}, apperr.New(apperr.CodeNotFound, "missing")
}
func (r *dedupRepo) CreateJob(_ context.Context, j d.Job) (d.Job, error) {
	j.ID = j.IdempotencyKey
	r.jobs[j.IdempotencyKey] = j
	return j, nil
}
func TestFailedDedup(t *testing.T) {
	r := &dedupRepo{jobs: map[string]d.Job{"k": {ID: "old", Status: d.JobFailed}}}
	s := Service{repo: r}
	for i := range 3 {
		_, created, e := s.createIdempotentJob(t.Context(), d.Job{IdempotencyKey: "k", Status: d.JobQueued}, false)
		if e != nil || created != (i == 0) {
			t.Fatal(i, created, e)
		}
	}
}
