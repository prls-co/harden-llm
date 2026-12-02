package runtime

import (
	"context"
	"errors"
	"strings"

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

func (options CacheOptions) validateStore() error {
	if options.Mode != cachekey.ModeOff && options.Store == nil {
		return errors.New("runtime cache is required when cache mode is active")
	}
	return nil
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
	record.Cache.Status, record.Cache.Served = CacheStatusHit, true
}

func (record *CallRecord) rememberBranchCache(branch string, target ExecutionTarget) {
	record.Diagnostics.BranchCaches = append(record.Diagnostics.BranchCaches, BranchCache{
		Branch: branch, GenerationTarget: target, Cache: record.Cache,
	})
}

func (run *executionRun) writeCachedResult(result ProviderResult, generationTarget ExecutionTarget, completedBy string) {
	record := run.record
	if record.Cache.Mode == cachekey.ModeOff {
		return
	}
	cacheContext, finish := startCache(run.ctx, run.baseCall.Observer, "write")
	err := run.invocation.Cache.Store.Set(cacheContext, record.Cache.OperationHash, record.Cache.Version, CachedResult{
		ProjectionCallID: record.CallID, ResponseCreatedAt: record.ResponseCreatedAt, ProviderResult: result,
		Producer: *record.ResultSource.Producer, GenerationTarget: generationTarget, CompletedBy: completedBy,
	})
	if err != nil {
		record.Cache.Status = CacheStatusWriteFailed
		finish(record.Cache.Status, err)
		return
	}
	finish(record.Cache.Status, nil)
	record.Cache.Written = true
}

func (record *CallRecord) setGenerationHash(operation cachekey.Operation, trackBranchHashes bool) error {
	if record.Cache.Mode == cachekey.ModeOff {
		return nil
	}
	hash, err := cachekey.Hash(operation, record.Cache.Version)
	if err != nil {
		return err
	}
	record.Cache.OperationHash = hash
	if trackBranchHashes {
		if record.Branch == BranchOriginal {
			record.Cache.OriginalOperationHash = hash
		} else {
			record.Cache.RerunOperationHash = hash
		}
	}
	return nil
}

// lookupCache runs after the active generation hash is known. Repair attempts
// leave that identity untouched, so both execution paths replay the same data.
func (run *executionRun) lookupCache(connection Connection, target ExecutionTarget, call Call, prepared PreparedOperation) (bool, error) {
	record := run.record
	switch record.Cache.Mode {
	case cachekey.ModeOff:
		return false, nil
	case cachekey.ModeRefresh:
		record.Cache.Status = CacheStatusRefresh
	default:
		cacheContext, finish := startCache(run.ctx, call.Observer, "lookup")
		cached, found, err := run.invocation.Cache.Store.Get(cacheContext, record.Cache.OperationHash, record.Cache.Version)
		if stopped := executionContextError(run.ctx, run.config.Now()); stopped != nil {
			err = stopped
		}
		if err == nil && found {
			err = validateCachedHit(cacheContext, connection, target, call, prepared, &cached)
			if stopped := executionContextError(run.ctx, run.config.Now()); stopped != nil {
				err = stopped
			}
		}
		if err != nil {
			finish("unknown", err)
			return false, err
		}
		if found {
			record.serveCached(cached)
			finish(CacheStatusHit, nil)
		} else {
			finish(CacheStatusMiss, nil)
			record.Cache.Status = CacheStatusMiss
		}
	}
	record.rememberBranchCache(record.Branch, target)
	return record.Cache.Served, nil
}

func validateCachedHit(ctx context.Context, connection Connection, target ExecutionTarget, call Call, prepared PreparedOperation, cached *CachedResult) error {
	if validateCacheProvenance(*cached, target, call.CallType) != nil {
		return ErrCacheIntegrity
	}
	policy := admissionPolicy{
		repair:         cached.CompletedBy == CompletedByRepair,
		nativeEligible: cached.CompletedBy == CompletedByGeneration && PermitsNativeResponse(prepared),
	}
	if admitObservedResult(ctx, connection, cached.Producer, call, &cached.ProviderResult, policy) != nil {
		return ErrCacheIntegrity
	}
	return nil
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
	case CompletedByGeneration:
		return validateCacheProducer(cached.Producer, generation)
	case CompletedByRepair:
		if callType == CallTypeStructured && completeTarget(cached.GenerationTarget) && completeTarget(cached.Producer) {
			return nil
		}
	}
	return ErrCacheIntegrity
}

func validateCacheProducer(producer, expected ExecutionTarget) error {
	// Connections that represent the same semantic target may share a domain.
	sameTarget := producer.Provider == expected.Provider &&
		producer.Protocol == expected.Protocol &&
		producer.Endpoint == expected.Endpoint &&
		producer.ModelID == expected.ModelID
	if strings.TrimSpace(producer.ConnectionID) == "" || !sameTarget {
		return ErrCacheIntegrity
	}
	return nil
}

func completeTarget(target ExecutionTarget) bool {
	return strings.TrimSpace(target.ConnectionID) != "" &&
		strings.TrimSpace(target.Provider) != "" &&
		strings.TrimSpace(target.Protocol) != "" &&
		strings.TrimSpace(target.Endpoint) != "" &&
		strings.TrimSpace(target.ModelID) != ""
}
