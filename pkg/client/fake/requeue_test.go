// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	api "github.com/SlinkyProject/slurm-client/api/v0045"
	"github.com/SlinkyProject/slurm-client/pkg/client"
	"github.com/SlinkyProject/slurm-client/pkg/client/interceptor"
	apierrors "github.com/SlinkyProject/slurm-client/pkg/errors"
	"github.com/SlinkyProject/slurm-client/pkg/object"
)

func TestRequeue(t *testing.T) {
	job := &api.V0045JobInfo{JobId: ptr.To(int32(42)), Name: ptr.To("stored")}
	c := NewClientBuilder().WithObjects(job).Build()
	input := &api.V0045JobInfo{JobId: ptr.To(int32(42))}
	require.NoError(t, c.RequeueJob(t.Context(), input, &client.RequeueOptions{SkipReadAfterRequeue: true}))
	require.Nil(t, input.Name)
	require.NoError(t, c.RequeueJob(t.Context(), input))
	require.Equal(t, "stored", *input.Name)
	require.ErrorIs(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{JobId: ptr.To(int32(99))}), apierrors.ErrNotFound)
	require.Error(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{}))
	require.Error(t, c.RequeueJob(t.Context(), input, &client.RequeueOptions{SpecialExit: true}))
}

func TestRequeueInterceptor(t *testing.T) {
	wantErr := errors.New("requeue refused")
	c := NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		RequeueJob: func(_ context.Context, job *api.V0045JobInfo, opts ...client.RequeueOption) error {
			require.Equal(t, object.ObjectKey("42"), job.GetKey())
			require.True(t, (&client.RequeueOptions{}).ApplyOptions(opts).Hold)
			return wantErr
		},
	}).Build()
	require.ErrorIs(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{JobId: ptr.To(int32(42))}, &client.RequeueOptions{Hold: true}), wantErr)
}
