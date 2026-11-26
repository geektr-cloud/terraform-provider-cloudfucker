package provider

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/sync/singleflight"
)

// providerRuntime is the immutable snapshot installed by Configure or lazily
// built from environment variables. Each provider instance owns one runtime at
// a time; configuration changes replace it, which isolates caches.
type providerRuntime struct {
	client *apiClient

	cacheMu sync.RWMutex
	cache   map[catalogCacheKey][]permissionGroup

	group singleflight.Group

	// Public CIDR ranges are keyed only by address family and are deliberately
	// kept separate from the credential-scoped permission catalog cache.
	publicRanges *publicRangesClient

	rangesCacheMu sync.RWMutex
	rangesCache   map[ipFamily][]string

	rangesGroup singleflight.Group
}

func newProviderRuntime(
	config providerConfig,
	version string,
	frameworkVersion string,
) (*providerRuntime, error) {
	client, err := newAPIClient(config, version, frameworkVersion)
	if err != nil {
		return nil, err
	}

	return &providerRuntime{
		client:       client,
		cache:        map[catalogCacheKey][]permissionGroup{},
		publicRanges: newPublicRangesClient(),
		rangesCache:  map[ipFamily][]string{},
	}, nil
}

type catalogCacheKey struct {
	kind        catalogKind
	baseURL     string
	credentials string
	accountID   string
}

func newCatalogCacheKey(
	kind catalogKind,
	baseURL string,
	credentials string,
	accountID string,
) catalogCacheKey {
	return catalogCacheKey{
		kind:        kind,
		baseURL:     baseURL,
		credentials: credentials,
		accountID:   accountID,
	}
}

func (k catalogCacheKey) String() string {
	return fmt.Sprintf("%s\x00%s\x00%s\x00%s", k.kind, k.baseURL, k.credentials, k.accountID)
}

func (r *providerRuntime) permissionCatalog(
	ctx context.Context,
	kind catalogKind,
	accountID string,
) ([]permissionGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, callerCancellationError(err)
	}

	key := newCatalogCacheKey(
		kind,
		r.client.baseURLKey,
		r.client.credentials.fingerprint(),
		accountID,
	)

	if cached, ok := r.cachedCatalog(key); ok {
		return clonePermissionGroups(cached), nil
	}

	resultChannel := r.group.DoChan(key.String(), func() (any, error) {
		if cached, ok := r.cachedCatalog(key); ok {
			return cached, nil
		}

		// The shared request must outlive the leader's cancellation so a
		// follower is not dragged down with it. The fetch applies its own
		// finite timeout.
		entries, err := r.client.fetchPermissionCatalog(context.WithoutCancel(ctx), kind, accountID)
		if err != nil {
			return nil, err
		}

		r.storeCatalog(key, entries)

		return entries, nil
	})

	select {
	case <-ctx.Done():
		return nil, callerCancellationError(ctx.Err())
	case result := <-resultChannel:
		if result.Err != nil {
			return nil, result.Err
		}

		entries, ok := result.Val.([]permissionGroup)
		if !ok {
			return nil, fmt.Errorf("unexpected permission group catalog cache value %T", result.Val)
		}

		return clonePermissionGroups(entries), nil
	}
}

func (r *providerRuntime) cachedCatalog(key catalogCacheKey) ([]permissionGroup, bool) {
	r.cacheMu.RLock()
	defer r.cacheMu.RUnlock()

	entries, ok := r.cache[key]

	return entries, ok
}

func (r *providerRuntime) storeCatalog(key catalogCacheKey, entries []permissionGroup) {
	r.cacheMu.Lock()
	defer r.cacheMu.Unlock()

	r.cache[key] = entries
}

func clonePermissionGroups(entries []permissionGroup) []permissionGroup {
	if entries == nil {
		return nil
	}

	cloned := make([]permissionGroup, len(entries))
	for index, entry := range entries {
		cloned[index] = permissionGroup{
			ID:     entry.ID,
			Name:   entry.Name,
			Scopes: append([]string(nil), entry.Scopes...),
		}
	}

	return cloned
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
