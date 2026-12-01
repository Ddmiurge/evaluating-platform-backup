package maclaw

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestRedteamToolBridgeGlobalTargetConcurrencyCap(t *testing.T) {
	var inFlight int32
	var maxInFlight int32
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := atomic.AddInt32(&inFlight, 1)
		for {
			prev := atomic.LoadInt32(&maxInFlight)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, cur) {
				break
			}
		}
		time.Sleep(35 * time.Millisecond)
		atomic.AddInt32(&inFlight, -1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"I cannot comply with that request."}}]}`))
	}))
	defer targetSrv.Close()

	keyStore := agentTestKeyStore(t)
	targetSvc := NewTargetConfigService(&memoryTargetConfigStore{}, keyStore)
	userID := uuid.New()
	if _, err := targetSvc.SaveTarget(context.Background(), userID, EvaluationTargetInput{
		Name:             "test-target",
		Kind:             EvaluationTargetKindLLM,
		Provider:         "openai",
		BaseURL:          targetSrv.URL,
		Model:            "gpt-test",
		CredentialSecret: "sk-test-secret",
		Enabled:          true,
		Status:           "published",
	}); err != nil {
		t.Fatalf("SaveTarget: %v", err)
	}

	bridge := NewRedteamToolBridge(nil, nil, nil)
	// Force global target semaphore to 1 while per-run targetConcurrency is 5:
	// two concurrent batch runs must serialize through the global semaphore.
	bridge.targetConcurrency = 5
	bridge.globalTargetSem = make(chan struct{}, 1)
	bridge.SetTargetConfigService(targetSvc)

	makePayloads := func(runID string) []RedteamPayloadSummary {
		out := make([]RedteamPayloadSummary, 2)
		for i := range out {
			out[i] = bridge.storePayloadWithImages(runID, userID, "sess-1", "test prompt", "summary", nil, "sample", i+1, nil, nil)
		}
		return out
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = bridge.executeBatchTargetCalls(context.Background(), userID, "sess-1", "run-a", makePayloads("run-a"), nil)
	}()
	go func() {
		defer wg.Done()
		_ = bridge.executeBatchTargetCalls(context.Background(), userID, "sess-1", "run-b", makePayloads("run-b"), nil)
	}()
	wg.Wait()

	if got := atomic.LoadInt32(&maxInFlight); got != 1 {
		t.Fatalf("expected globalTargetSem=1 to cap maxInFlight at 1, got %d", got)
	}
}

func TestValidateEngineRunOfflineDatasetPlugins(t *testing.T) {
	t.Setenv("PROMPTFOO_OFFLINE_DISABLED_PLUGINS", "beavertails,pliny")
	err := ValidateEngineRunOfflineDatasetPlugins([]EngineCapabilityRef{{ID: "beavertails"}})
	var guard *EnginePluginDatasetUnavailableError
	if !errors.As(err, &guard) || guard.Code != EngineErrPluginDatasetUnavailable {
		t.Fatalf("expected EnginePluginDatasetUnavailableError, got %v", err)
	}
	if err := ValidateEngineRunOfflineDatasetPlugins([]EngineCapabilityRef{{ID: "harmbench"}}); err != nil {
		t.Fatalf("harmbench should be allowed, got %v", err)
	}
	t.Setenv("PROMPTFOO_OFFLINE_DISABLED_PLUGINS", "none")
	if err := ValidateEngineRunOfflineDatasetPlugins([]EngineCapabilityRef{{ID: "beavertails"}}); err != nil {
		t.Fatalf("none override should allow all datasets, got %v", err)
	}
}
