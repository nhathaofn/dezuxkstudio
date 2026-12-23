package provider

import (
	"context"
	"sync"
	"time"

	"app/internal/apperr"
	domain "app/internal/domain/provider"
	"app/internal/safego"
)

// Automatic verification. Whenever a key is saved, changed or made active (and when a custom provider is
// saved or edited) the service checks it in the background: is the key alive and, if the provider's API
// lists models, which ones. The result lands in the same places the manual Test / Refresh buttons use
// (health + model list) and each change is pushed to the UI, so nobody has to press a button.
//
// Nothing here knows a provider by name: what is checked, and whether models can be listed, comes from
// the registry (Meta.Probe), so every provider added to the registry later gets it for free.

type autoCheck struct {
	mu       sync.Mutex
	running  map[string]bool // owner id (credential or custom provider) -> a check is in flight
	rerun    map[string]bool // changed again while checking: check once more with the new data
	wg       sync.WaitGroup
	ctx      context.Context
	cancel   context.CancelFunc
	finished func() // test hook: called after each completed check
}

func newAutoCheck() *autoCheck {
	ctx, cancel := context.WithCancel(context.Background())
	return &autoCheck{running: map[string]bool{}, rerun: map[string]bool{}, ctx: ctx, cancel: cancel}
}

// Close stops background checks and waits for them. Call it before closing the database.
func (s *Service) Close() {
	s.auto.mu.Lock()
	s.auto.cancel()
	s.auto.mu.Unlock()
	s.auto.wg.Wait()
}

// Wait blocks until every background check has finished.
func (s *Service) Wait() { s.auto.wg.Wait() }

// isChecking reports whether a background check of id is in flight.
func (s *Service) isChecking(id string) bool {
	s.auto.mu.Lock()
	defer s.auto.mu.Unlock()
	return s.auto.running[id]
}

// startAutoCheck verifies a credential or custom provider in the background.
func (s *Service) startAutoCheck(id string) {
	if !s.autoOn {
		return
	}
	s.auto.mu.Lock()
	if s.auto.ctx.Err() != nil {
		s.auto.mu.Unlock()
		return
	}
	if s.auto.running[id] {
		s.auto.rerun[id] = true // data changed while a check runs: go again afterwards
		s.auto.mu.Unlock()
		return
	}
	s.auto.running[id] = true
	s.auto.wg.Add(1)
	s.auto.mu.Unlock()
	s.changed() // the UI shows "checking" right away

	safego.Go("provider-auto-check", func() {
		defer s.auto.wg.Done()
		for {
			s.checkAndRefresh(s.auto.ctx, id)
			s.auto.mu.Lock()
			if s.auto.rerun[id] && s.auto.ctx.Err() == nil {
				s.auto.rerun[id] = false
				s.auto.mu.Unlock()
				continue
			}
			delete(s.auto.running, id)
			delete(s.auto.rerun, id)
			s.auto.mu.Unlock()
			break
		}
		if s.auto.ctx.Err() == nil {
			s.changed()
		}
		if s.auto.finished != nil {
			s.auto.finished()
		}
	})
}

// checkAndRefresh tests a credential (or custom provider) and, when it works, refreshes the model list
// from the provider's API. New models are added without touching the user's choices (MergeDiscovered).
// Only the provider's active key is used to list models; any other saved key is just tested.
func (s *Service) checkAndRefresh(ctx context.Context, id string) {
	if c, err := s.repo.GetCredential(ctx, id); err == nil {
		res, err := s.TestCredential(ctx, id)
		if err != nil || !res.OK() || !c.Active {
			return
		}
		if m, ok := domain.Lookup(c.ProviderID); ok && m.Discoverable() {
			if _, err := s.DiscoverBuiltinModels(ctx, c.ProviderID); err != nil && ctx.Err() == nil {
				_ = s.repo.SetCredentialHealth(ctx, id, modelsFailed(err))
			}
		}
		return
	}
	if rc, err := s.ResolveCustom(ctx, id); err == nil || isSecretMissing(err) {
		var res TestResult
		var found []DiscoveredModel
		switch {
		case isSecretMissing(err):
			res = TestResult{Outcome: domain.OutcomeSecretMissing, Detail: "the stored key is gone; enter it again"}
		default:
			// Custom connectivity test IS model discovery, so run discover once and use the result
			// for both health and model merging.
			res, err = s.run(ctx, []string{rc.APIKey}, func(ctx context.Context) ([]string, error) {
				var derr error
				found, derr = s.discover(ctx, rc.Provider.DiscoveryFormat, rc.Provider.BaseURL, rc.APIKey)
				return discoveredIDs(found), derr
			})
			if err != nil {
				return
			}
		}
		s.recordHealth(ctx, func(h domain.Health) error { return s.repo.SetCustomHealth(ctx, id, h) }, res)
		if res.OK() {
			var add []domain.Model
			for _, d := range found {
				add = append(add, d.AsModel())
			}
			unlock := s.lockOwner(id)
			fresh, getErr := s.repo.GetCustom(ctx, id)
			baseModels := rc.Provider.Models
			if getErr == nil {
				baseModels = fresh.Models
			}
			_, err := s.SetModels(ctx, id, domain.MergeDiscovered(baseModels, add))
			unlock()
			if err != nil && ctx.Err() == nil {
				_ = s.repo.SetCustomHealth(ctx, id, modelsFailed(err))
			}
		}
	}
}

// modelsFailed is the health of a key that works but whose model list could not be loaded. It is not
// "dead": the key is fine, so the user is told what is missing instead of seeing an empty list in silence.
func modelsFailed(err error) domain.Health {
	return domain.Health{Outcome: OutcomeModelsFailed, Detail: apperr.From(err).Message, TestedAt: time.Now()}
}
