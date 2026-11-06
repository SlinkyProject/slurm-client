// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"context"
	"errors"
	"fmt"

	"k8s.io/utils/ptr"

	api "github.com/SlinkyProject/slurm-client/api/v0045"
)

// RequeueOption configures a requeue request.
type RequeueOption interface{ ApplyToRequeue(*RequeueOptions) }

// RequeueOptions controls job requeue and optional read-back.
type RequeueOptions struct {
	// Hold prevents the requeued job from running until released.
	Hold bool
	// Incomplete operates only on jobs or array tasks that have not completed.
	Incomplete bool
	// SpecialExit sets SPECIAL_EXIT and requires Hold.
	SpecialExit bool
	// SkipReadAfterRequeue returns after acknowledgement without changing the job
	// or refreshing its cache. Otherwise read-back errors are returned even
	// though the requeue was acknowledged.
	SkipReadAfterRequeue bool
}

func (o *RequeueOptions) ApplyToRequeue(dst *RequeueOptions) { *dst = *o }

func (o *RequeueOptions) ApplyOptions(opts []RequeueOption) *RequeueOptions {
	for _, opt := range opts {
		opt.ApplyToRequeue(o)
	}
	return o
}

func (c *client) RequeueJob(ctx context.Context, job *api.V0045JobInfo, opts ...RequeueOption) error {
	if job == nil {
		return errors.New("requeue requires a job")
	}
	if job.JobId == nil || *job.JobId <= 0 {
		return errors.New("requeue requires a positive job ID")
	}
	options := (&RequeueOptions{}).ApplyOptions(opts)
	if options.SpecialExit && !options.Hold {
		return errors.New("SpecialExit requires Hold")
	}
	flags := []api.V0045OpenapiJobsRequeueQueryFlags{}
	if options.Hold {
		flags = append(flags, api.Hold)
	}
	if options.Incomplete {
		flags = append(flags, api.Incomplete)
	}
	if options.SpecialExit {
		flags = append(flags, api.SpecialExit)
	}
	key := job.GetKey()
	selector := string(key)
	if taskID := job.ArrayTaskId; taskID != nil && ptr.Deref(taskID.Set, false) {
		arrayID := job.ArrayJobId
		if arrayID == nil || !ptr.Deref(arrayID.Set, false) || ptr.Deref(arrayID.Infinite, false) || ptr.Deref(arrayID.Number, 0) <= 0 ||
			ptr.Deref(taskID.Infinite, false) || ptr.Deref(taskID.Number, -1) < 0 {
			return errors.New("requeue requires valid array job and task IDs")
		}
		selector = fmt.Sprintf("%d_%d", *arrayID.Number, *taskID.Number)
	}
	jobs := api.V0045SelectedStepList{selector}
	c.mu.RLock()
	apiClient := c.v0045Client
	c.mu.RUnlock()
	if err := apiClient.RequeueJobInfo(ctx, api.V0045OpenapiJobsRequeueQuery{Jobs: &jobs, Flags: &flags}); err != nil {
		return err
	}
	if options.SkipReadAfterRequeue {
		return nil
	}
	if selector != string(key) {
		updated, err := apiClient.GetJobInfo(ctx, selector)
		if err != nil {
			return err
		}
		*job = *updated
		return nil
	}
	return c.Get(ctx, key, job, &GetOptions{RefreshCache: true})
}
