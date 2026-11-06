// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	api "github.com/SlinkyProject/slurm-client/api/v0045"
	v0045 "github.com/SlinkyProject/slurm-client/pkg/client/api/v0045"
	"github.com/SlinkyProject/slurm-client/pkg/client/token"
	apierrors "github.com/SlinkyProject/slurm-client/pkg/errors"
	"github.com/SlinkyProject/slurm-client/pkg/object"
)

type requeueTransport func(*http.Request) (*http.Response, error)

func (f requeueTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRequeueJob(t *testing.T) {
	transportErr := errors.New("transport failed")
	arrayID := &api.V0045Uint32NoValStruct{Set: ptr.To(true), Number: ptr.To(int32(42))}
	for _, tt := range []struct {
		name         string
		status       int
		body         string
		skip         bool
		transportErr error
		wantErr      bool
		wantCode     int32
		job          *api.V0045JobInfo
		selector     string
	}{
		{name: "refreshes job", status: 200, body: `{"status":[[{"job_id":42,"error_code":0}]]}`},
		{name: "refreshes array task zero", status: 200, body: `{"status":[]}`, selector: "42_0", job: &api.V0045JobInfo{
			JobId: ptr.To(int32(42)), ArrayJobId: arrayID,
			ArrayTaskId: &api.V0045Uint32NoValStruct{Set: ptr.To(true), Number: ptr.To(int32(0))},
		}},
		{name: "uses numeric selector for whole array", status: 200, body: `{"status":[]}`, job: &api.V0045JobInfo{
			JobId: ptr.To(int32(42)), ArrayJobId: arrayID,
			ArrayTaskId: &api.V0045Uint32NoValStruct{Set: ptr.To(false), Number: ptr.To(int32(0))},
		}},
		{name: "skip readback", status: 200, body: `{"status":[]}`, skip: true},
		{name: "transport error", transportErr: transportErr, wantErr: true},
		{name: "HTTP error", status: 403, body: `{}`, wantErr: true},
		{name: "Slurm error on HTTP success", status: 200, body: `{"errors":[{"error":"denied","error_number":2045}],"status":[]}`, wantErr: true, wantCode: 2045},
		{name: "per job error", status: 200, body: `{"status":[[{"job_id":42,"error_code":2045,"error":"denied","why":"invalid account"}]]}`, wantErr: true, wantCode: 2045},
		{name: "Slurm HTTP error", status: 400, body: `{"errors":[{"error":"denied","error_number":2045}]}`, wantErr: true, wantCode: 2045},
		{name: "missing JSON", status: 200, body: `null`, wantErr: true},
		{name: "malformed JSON", status: 200, body: `{`, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reads := 0
			selector := cmp.Or(tt.selector, "42")
			c, err := NewClient(&Config{Server: "http://slurm/", TokenProvider: token.StaticProvider("secret"), HTTPClient: &http.Client{Transport: requeueTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "secret", r.Header.Get("X-SLURM-USER-TOKEN"))
				if r.Method == http.MethodGet {
					reads++
					require.Equal(t, "/slurm/v0.0.45/job/"+selector, r.URL.Path)
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"jobs":[{"job_id":42,"name":"requeued"}]}`))}, nil
				}
				require.Equal(t, http.MethodPost, r.Method)
				require.Equal(t, "/slurm/v0.0.45/jobs/requeue", r.URL.Path)
				var payload map[string]any
				require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
				require.Equal(t, []any{selector}, payload["jobs"])
				require.Equal(t, []any{"Hold", "Incomplete", "SpecialExit"}, payload["flags"])
				if tt.transportErr != nil {
					return nil, tt.transportErr
				}
				return &http.Response{StatusCode: tt.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})}})
			require.NoError(t, err)
			job := cmp.Or(tt.job, &api.V0045JobInfo{JobId: ptr.To(int32(42))})
			err = c.RequeueJob(context.Background(), job, &RequeueOptions{Hold: true, Incomplete: true, SpecialExit: true, SkipReadAfterRequeue: tt.skip})
			if tt.wantErr {
				require.Error(t, err)
				if tt.transportErr != nil {
					require.ErrorIs(t, err, tt.transportErr)
				}
				if tt.wantCode != 0 {
					var se *apierrors.SlurmError
					require.ErrorAs(t, err, &se)
					require.Equal(t, tt.wantCode, se.Number)
				}
			} else {
				require.NoError(t, err)
			}
			if !tt.wantErr && !tt.skip {
				require.Equal(t, 1, reads)
				require.Equal(t, "requeued", ptr.Deref(job.Name, ""))
			} else {
				require.Zero(t, reads)
			}
		})
	}
}

type requeueAPI struct{ v0045.ClientInterface }

func (requeueAPI) RequeueJobInfo(context.Context, api.V0045OpenapiJobsRequeueQuery) error {
	return nil
}

func TestRequeueJobReadFailureAndOptionPrecedence(t *testing.T) {
	readErr := errors.New("read failed")
	job := &api.V0045JobInfo{JobId: ptr.To(int32(42)), Name: ptr.To("original")}
	reads := 0
	c := &client{v0045Client: requeueAPI{}, resources: map[object.ObjectType]resource{job.GetType(): {
		get: func(context.Context, object.ObjectKey, object.Object) error { reads++; return readErr },
	}}}
	require.NoError(t, c.RequeueJob(t.Context(), job, &RequeueOptions{SkipReadAfterRequeue: true}))
	require.Zero(t, reads)
	require.ErrorIs(t, c.RequeueJob(t.Context(), job, &RequeueOptions{SkipReadAfterRequeue: true}, &RequeueOptions{}), readErr)
	require.Equal(t, 1, reads)
	require.Equal(t, "original", *job.Name)
}

func TestRequeueJobValidation(t *testing.T) {
	c, err := NewClient(&Config{Server: "http://slurm/", TokenProvider: token.StaticProvider("secret"), HTTPClient: &http.Client{Transport: requeueTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected request")
		return nil, errors.New("unexpected request")
	})}})
	require.NoError(t, err)
	require.Error(t, c.RequeueJob(t.Context(), nil))
	require.Error(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{}))
	require.Error(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{JobId: ptr.To(int32(-1))}))
	require.Error(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{
		JobId: ptr.To(int32(42)), ArrayTaskId: &api.V0045Uint32NoValStruct{Set: ptr.To(true), Number: ptr.To(int32(0))},
	}))
	require.Error(t, c.RequeueJob(t.Context(), &api.V0045JobInfo{JobId: ptr.To(int32(42))}, &RequeueOptions{SpecialExit: true}))
}

type requeueReader struct{ emptyClient }

func (*requeueReader) Get(_ context.Context, key object.ObjectKey, obj object.Object, _ ...GetOption) error {
	if err := obj.SetKey(key); err != nil {
		return err
	}
	obj.(*api.V0045JobInfo).Name = ptr.To("requeued")
	return nil
}

func TestRequeueJobRefreshesCache(t *testing.T) {
	job := &api.V0045JobInfo{JobId: ptr.To(int32(42)), Name: ptr.To("original")}
	i := newInformer(job.GetType(), &requeueReader{}, defaultSyncPeriod).(*informerCache)
	stop := make(chan struct{})
	defer close(stop)
	go i.Run(stop)
	require.Eventually(t, i.HasStarted, time.Second, time.Millisecond)
	i.mu.Lock()
	i.processObject(job)
	i.dirty = false
	i.mu.Unlock()
	c := &client{v0045Client: requeueAPI{}, informers: map[object.ObjectType]InformerCache{job.GetType(): i}, resources: map[object.ObjectType]resource{job.GetType(): {
		cacheable: true,
	}}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.NoError(t, c.RequeueJob(ctx, job, &RequeueOptions{SkipReadAfterRequeue: true}))
	cached := &api.V0045JobInfo{}
	require.NoError(t, c.Get(ctx, job.GetKey(), cached))
	require.Equal(t, "original", *cached.Name)
	require.NoError(t, c.RequeueJob(ctx, job))
	require.Equal(t, "requeued", *job.Name)
	require.NoError(t, c.Get(ctx, job.GetKey(), cached))
	require.Equal(t, "requeued", *cached.Name)
}
