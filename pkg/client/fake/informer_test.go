// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"runtime"
	"testing"

	api "github.com/SlinkyProject/slurm-client/api/v0044"
)

// TestFakeInformerHasStartedConcurrentWithRun polls HasStarted while Run
// flips the startup state, as callers waiting for informer startup do. It
// relies on the race detector to catch unsynchronized access.
func TestFakeInformerHasStartedConcurrentWithRun(t *testing.T) {
	i := NewClientBuilder().Build().GetInformer((&api.V0044JobInfo{}).GetType())
	if i.HasStarted() {
		t.Fatal("informer started before Run")
	}
	stopCh := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		i.Run(stopCh)
	}()
	for !i.HasStarted() {
		runtime.Gosched()
	}
	close(stopCh)
	<-done
	if i.HasStarted() {
		t.Fatal("informer still started after Run returned")
	}
}
