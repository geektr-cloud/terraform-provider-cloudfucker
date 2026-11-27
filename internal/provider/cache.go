package provider

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/sync/singleflight"
)

// providerRuntime owns the public CIDR cache and request coalescing for one
// provider instance. Each provider instance owns one runtime; Configure
// replaces it, which isolates caches.
type providerRuntime struct {
	publicRanges *publicRangesClient

	rangesCacheMu sync.RWMutex
	rangesCache   map[ipFamily][]string

	rangesGroup singleflight.Group
}

func newProviderRuntime() *providerRuntime {
	return &providerRuntime{
		publicRanges: newPublicRangesClient(),
		rangesCache:  map[ipFamily][]string{},
	}
}

// publicCIDRs returns the cached public ranges for one address family, or
// fetches and caches them on a miss. Errors are never cached, and every caller
// receives its own slice so callers cannot mutate shared cached data.
func (r *providerRuntime) publicCIDRs(ctx context.Context, family ipFamily) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, callerCancellationError(err)
	}

	if cached, ok := r.cachedPublicCIDRs(family); ok {
		return cloneStrings(cached), nil
	}

	resultChannel := r.rangesGroup.DoChan(string(family), func() (any, error) {
		if cached, ok := r.cachedPublicCIDRs(family); ok {
			return cached, nil
		}

		if r.publicRanges == nil {
			return nil, fmt.Errorf("public %s CIDR list client is not configured", family.description())
		}

		// Keep serving followers after the leader's context is cancelled. The
		// public ranges client applies its own finite timeout.
		prefixes, err := r.publicRanges.fetch(context.WithoutCancel(ctx), family)
		if err != nil {
			return nil, err
		}

		r.storePublicCIDRs(family, prefixes)

		return prefixes, nil
	})

	select {
	case <-ctx.Done():
		return nil, callerCancellationError(ctx.Err())
	case result := <-resultChannel:
		if result.Err != nil {
			return nil, result.Err
		}

		prefixes, ok := result.Val.([]string)
		if !ok {
			return nil, fmt.Errorf("unexpected public CIDR cache value %T", result.Val)
		}

		return cloneStrings(prefixes), nil
	}
}

func (r *providerRuntime) cachedPublicCIDRs(family ipFamily) ([]string, bool) {
	r.rangesCacheMu.RLock()
	defer r.rangesCacheMu.RUnlock()

	prefixes, ok := r.rangesCache[family]

	return prefixes, ok
}

func (r *providerRuntime) storePublicCIDRs(family ipFamily, prefixes []string) {
	r.rangesCacheMu.Lock()
	defer r.rangesCacheMu.Unlock()

	r.rangesCache[family] = prefixes
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}

	cloned := make([]string, len(values))
	copy(cloned, values)

	return cloned
}

func callerCancellationError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("request timed out: %w", context.DeadlineExceeded)
	}

	return fmt.Errorf("request was cancelled: %w", context.Canceled)
}
