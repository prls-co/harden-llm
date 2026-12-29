package batch

import (
	"errors"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

func NewWorker(c client.Client, queue string, a *Activities) (worker.Worker, error) {
	if c == nil || queue == "" || a == nil {
		return nil, errors.New("batch: worker requires Temporal client, task queue, and activities")
	}
	stopTimeout := a.StopTimeout
	if stopTimeout == 0 {
		stopTimeout = MaximumGenerationBudget + 15*time.Second
	} else if stopTimeout < 0 {
		stopTimeout = 0
	}
	w := worker.New(c, queue, worker.Options{
		MaxConcurrentActivityExecutionSize: MaxActiveItems,
		WorkerStopTimeout:                  stopTimeout,
	})
	w.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	w.RegisterActivity(a)
	return w, nil
}
