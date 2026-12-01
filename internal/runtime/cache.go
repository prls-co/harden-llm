package runtime

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/prls-co/harden-llm/internal/cachekey"
)

// ErrCacheIntegrity is the bounded error returned when a persisted cache
// record cannot be trusted. It intentionally carries no stored payload or
// validation detail.
var ErrCacheIntegrity = errors.New("CACHE_INTEGRITY")

type CacheOptions struct {
	Store   Cache
	Mode    cachekey.Mode
	Version string
}

type Cache interface {
	Get(ctx context.Context, operationHash, cacheVersion string) (CachedResult, bool, error)
	Set(ctx context.Context, operationHash, cacheVersion string, result CachedResult) error
}

type CachedResult struct {
	ProjectionCallID  string `json:"projectionCallId,omitempty"`
	ResponseCreatedAt int64  `json:"responseCreatedAt"`
	ProviderResult
	Producer         ExecutionTarget `json:"producer"`
	GenerationTarget ExecutionTarget `json:"generationTarget,omitempty"`
	CompletedBy      string          `json:"completedBy,omitempty"`
}

// serveCached restores the producing response while keeping this execution's identity and accounting.
func (record *CallRecord) serveCached(cached CachedResult) {
	record.setResultPayload(cached.ProviderResult)
	record.ProjectionCallID = cached.ProjectionCallID
	record.ResponseCreatedAt = cached.ResponseCreatedAt
	record.ResultSource = ResultSource{Kind: ResultSourceCache, Producer: &cached.Producer}
	record.Cache.Status, record.Cache.Served = "hit", true
}

func (record *CallRecord) rememberBranchCache(branch string, target ExecutionTarget) {
	record.Diagnostics.BranchCaches = append(record.Diagnostics.BranchCaches, BranchCache{
		Branch: branch, GenerationTarget: target, Cache: record.Cache,
	})
}

func (record *CallRecord) writeCachedResult(ctx context.Context, cache Cache, observer Observer, result ProviderResult, generationTarget ExecutionTarget, completedBy string) {
	if record.Cache.Mode == cachekey.ModeOff {
		return
	}
	cacheContext, finish := startCache(ctx, observer, "write")
	err := cache.Set(cacheContext, record.Cache.OperationHash, record.Cache.Version, CachedResult{
		ProjectionCallID: record.CallID, ResponseCreatedAt: record.ResponseCreatedAt, ProviderResult: result,
		Producer: *record.ResultSource.Producer, GenerationTarget: generationTarget, CompletedBy: completedBy,
	})
	if err != nil {
		record.Cache.Status = "write_failed"
		finish(record.Cache.Status, err)
		return
	}
	finish(record.Cache.Status, nil)
	record.Cache.Written = true
}

// lookupCache runs after the active generation hash is known. Repair attempts
// leave that identity untouched, so both execution paths replay the same data.
func (record *CallRecord) lookupCache(ctx context.Context, cache Cache, connection Connection, target ExecutionTarget, call Call, prepared PreparedOperation, now func() time.Time) (bool, error) {
	switch record.Cache.Mode {
	case cachekey.ModeOff:
		return false, nil
	case cachekey.ModeRefresh:
		record.Cache.Status = "refresh"
	default:
		cacheContext, finish := startCache(ctx, call.Observer, "lookup")
		cached, found, err := cache.Get(cacheContext, record.Cache.OperationHash, record.Cache.Version)
		if stopped := executionContextError(ctx, now()); stopped != nil {
			err = stopped
		}
		if err == nil && found {
			if validateCacheProvenance(cached, target, call.CallType) != nil ||
				admitObservedResult(cacheContext, connection, cached.Producer, call, &cached.ProviderResult, cached.CompletedBy == "repair", cached.CompletedBy == "generation" && PermitsNativeResponse(prepared)) != nil {
				err = ErrCacheIntegrity
			}
			if stopped := executionContextError(ctx, now()); stopped != nil {
				err = stopped
			}
		}
		if err != nil {
			finish("unknown", err)
			return false, err
		}
		if found {
			record.serveCached(cached)
			finish("hit", nil)
		} else {
			finish("miss", nil)
			record.Cache.Status = "miss"
		}
	}
	record.rememberBranchCache(record.Branch, target)
	return record.Cache.Served, nil
}

func validateCacheProvenance(cached CachedResult, generation ExecutionTarget, callType string) error {
	// Historical v2 projections only stored the producer.
	if cached.GenerationTarget == (ExecutionTarget{}) && cached.CompletedBy == "" {
		return validateCacheProducer(cached.Producer, generation)
	}
	if err := validateCacheProducer(cached.GenerationTarget, generation); err != nil {
		return err
	}
	switch cached.CompletedBy {
	case "generation":
		return validateCacheProducer(cached.Producer, generation)
	case "repair":
		if callType == "structured" && completeTarget(cached.GenerationTarget) && completeTarget(cached.Producer) {
			return nil
		}
	}
	return ErrCacheIntegrity
}

func validateCacheProducer(producer, expected ExecutionTarget) error {
	// Connections that represent the same semantic target may share a domain.
	if strings.TrimSpace(producer.ConnectionID) == "" || producer.Provider != expected.Provider || producer.Protocol != expected.Protocol || producer.Endpoint != expected.Endpoint || producer.ModelID != expected.ModelID {
		return ErrCacheIntegrity
	}
	return nil
}

func completeTarget(target ExecutionTarget) bool {
	return strings.TrimSpace(target.ConnectionID) != "" && strings.TrimSpace(target.Provider) != "" &&
		strings.TrimSpace(target.Protocol) != "" && strings.TrimSpace(target.Endpoint) != "" && strings.TrimSpace(target.ModelID) != ""
}
