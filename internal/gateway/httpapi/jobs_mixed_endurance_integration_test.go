//go:build integration && temporalintegration && endurance

package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-520
// Explicit local mixed V3 qualification. All provider calls terminate at the
// process-owned TLS fixture; real CPA credentials and public endpoints are absent.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/internal/livecapacity"
	"github.com/prls-co/harden-llm/stateful/batch"
)

func TestTemporalBatchMixedThousand(t *testing.T) { t.Parallel(); qualifyMixedCPALoad(t, 1000, 200) }
func TestTemporalBatchMixedTenThousand(t *testing.T) {
	t.Parallel()
	qualifyMixedCPALoad(t, 10000, 1000)
}

func qualifyMixedCPALoad(t *testing.T, total, ordinaryCount int) {
	t.Helper()
	var nativeMu sync.Mutex
	nativeIDs := map[string]int{}
	f := newTemporalBatchFixture(t, temporalFixtureOptions{
		stopTimeout: 30 * time.Second,
		handler: func(w http.ResponseWriter, r *http.Request, _ map[string]any, nonce string, _ int32) bool {
			nativeMu.Lock()
			nativeIDs[nonce]++
			nativeMu.Unlock()
			timer := time.NewTimer(5 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				return true
			}
			return false
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	f.ctx = ctx
	f.jobs.JobTimeout = 8 * time.Minute

	keys := []string{f.key, f.otherKey}
	clients := make([]*httpclient.Client, len(keys))
	for i, key := range keys {
		c, err := httpclient.New(httpclient.Config{BaseURL: f.server.URL, APIKey: key, HTTPClient: f.server.Client()})
		if err != nil {
			t.Fatal(err)
		}
		clients[i] = c
	}

	type submittedJob struct {
		owner int
		job   httpclient.JobStatus
		count int
	}
	var wg sync.WaitGroup
	jobCh := make(chan submittedJob, (total-ordinaryCount+999)/1000+4)
	errCh := make(chan error, total+4)
	var ordinaryOK atomic.Int32

	jobSize := min(1000, (total-ordinaryCount)/2)
	for owner := range 2 {
		wg.Add(1)
		go func(owner int) {
			defer wg.Done()
			for base := owner * jobSize; base < total-ordinaryCount; base += 2 * jobSize {
				count := min(jobSize, total-ordinaryCount-base)
				items := make([]httpclient.JobItem, count)
				for i := range items {
					nonce := fmt.Sprintf("nonce-%04d", base+i)
					items[i] = httpclient.JobItem{CustomID: nonce, Request: livecapacity.BatchRequestBody(nonce, false)}
				}
				st, err := clients[owner].SubmitJob(ctx, fmt.Sprintf("mixed-v3-%d-%d", total, base), items)
				if err != nil {
					errCh <- err
					return
				}
				jobCh <- submittedJob{owner: owner, job: st, count: count}
			}
		}(owner)
	}
	for i := range ordinaryCount {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			nonce := fmt.Sprintf("nonce-%04d", total-ordinaryCount+i)
			payload, _ := json.Marshal(map[string]any{"model": "gpt-6-luna", "input": nonce})
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, f.server.URL+"/v1/responses", bytes.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+keys[i%2])
			req.Header.Set("Content-Type", "application/json")
			resp, err := f.server.Client().Do(req)
			if err != nil {
				errCh <- err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("ordinary %s status=%d", nonce, resp.StatusCode)
				return
			}
			ordinaryOK.Add(1)
		}(i)
	}

	wg.Wait()
	close(jobCh)
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	for j := range jobCh {
		owner := clients[j.owner]
		st, err := owner.WaitJob(ctx, j.job.JobID, nil)
		if err != nil || st.Counts.Succeeded != j.count || st.Counts.Failed != 0 {
			t.Fatalf("durable job failed under mixed load: counts=%+v err=%v", st.Counts, err)
		}
		var raw bytes.Buffer
		if err := owner.DownloadJobResult(ctx, j.job.JobID, &raw); err != nil {
			t.Fatal(err)
		}
		scan := bufio.NewScanner(&raw)
		scan.Buffer(make([]byte, 4096), 16<<20)
		for scan.Scan() {
			var row batch.Result
			if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
				t.Fatal(err)
			}
			if row.Error != nil || seen[row.CustomID] {
				t.Fatalf("bad or duplicate mixed result: %+v", row)
			}
			seen[row.CustomID] = true
		}
		if err := scan.Err(); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != total-ordinaryCount || int(ordinaryOK.Load()) != ordinaryCount || f.calls.Load() != int32(total) || f.peak.Load() > 128 {
		t.Fatalf("mixed scale invariant failed: durable=%d ordinary=%d calls=%d peak=%d", len(seen), ordinaryOK.Load(), f.calls.Load(), f.peak.Load())
	}
}
