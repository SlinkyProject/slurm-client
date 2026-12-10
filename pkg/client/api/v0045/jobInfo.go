// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package v0045

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"k8s.io/utils/ptr"

	api "github.com/SlinkyProject/slurm-client/api/v0045"
	apierrors "github.com/SlinkyProject/slurm-client/pkg/errors"
)

type JobInfoInterface interface {
	RequeueJobInfo(ctx context.Context, req api.V0045OpenapiJobsRequeueQuery) error
	CreateJobInfo(ctx context.Context, req any) (*int32, error)
	DeleteJobInfo(ctx context.Context, jobId string) error
	UpdateJobInfo(ctx context.Context, jobId string, req any) error
	GetJobInfo(ctx context.Context, jobId string) (*api.V0045JobInfo, error)
	ListJobInfo(ctx context.Context) (*api.V0045JobInfoObjectList, error)
}

var _ JobInfoInterface = &SlurmClient{}

// CreateJobInfo implements ClientInterface
func (c *SlurmClient) CreateJobInfo(ctx context.Context, req any) (*int32, error) {
	r, ok := req.(api.V0045JobSubmitReq)
	if !ok {
		return nil, errors.New("expected req to be V0045JobSubmitReq")
	}

	body := api.SlurmV0045PostJobSubmitJSONRequestBody(r)
	res, err := c.SlurmV0045PostJobSubmitWithResponse(ctx, body)
	if err != nil {
		return nil, err
	}

	if res.StatusCode() != http.StatusOK {
		errs := []error{errors.New(http.StatusText(res.StatusCode()))}
		if res.JSONDefault != nil {
			errs = append(errs, getOpenapiErrors(res.JSONDefault.Errors)...)
		}
		return nil, errors.Join(errs...)
	}

	return res.JSON200.JobId, nil
}

// DeleteJobInfo implements ClientInterface
func (c *SlurmClient) DeleteJobInfo(ctx context.Context, jobId string) error {
	params := &api.SlurmV0045DeleteJobParams{}
	res, err := c.SlurmV0045DeleteJobWithResponse(ctx, jobId, params)
	if err != nil {
		return err
	}

	if res.StatusCode() != http.StatusOK {
		errs := []error{errors.New(http.StatusText(res.StatusCode()))}
		if res.JSONDefault != nil {
			errs = append(errs, getOpenapiErrors(res.JSONDefault.Errors)...)
		}
		return errors.Join(errs...)
	}

	return nil
}

// UpdateJobInfo implements ClientInterface
func (c *SlurmClient) UpdateJobInfo(ctx context.Context, jobId string, req any) error {
	r, ok := req.(api.V0045JobDescMsg)
	if !ok {
		return errors.New("expected req to be V0045JobDescMsg")
	}

	body := api.SlurmV0045PostJobJSONRequestBody(r)
	res, err := c.SlurmV0045PostJobWithResponse(ctx, jobId, body)
	if err != nil {
		return err
	}

	if res.StatusCode() != http.StatusOK {
		errs := []error{errors.New(http.StatusText(res.StatusCode()))}
		if res.JSONDefault != nil {
			errs = append(errs, getOpenapiErrors(res.JSONDefault.Errors)...)
		}
		return errors.Join(errs...)
	}

	return nil
}

// GetJobInfo implements ClientInterface
func (c *SlurmClient) GetJobInfo(ctx context.Context, jobId string) (*api.V0045JobInfo, error) {
	// Explicit ALL avoids the server's implicit per-node/core DETAIL payload.
	params := &api.SlurmV0045GetJobParams{Flags: ptr.To(api.SlurmV0045GetJobParamsFlagsALL)}
	res, err := c.SlurmV0045GetJobWithResponse(ctx, jobId, params)
	if err != nil {
		return nil, err
	}

	if res.StatusCode() != http.StatusOK {
		errs := []error{apierrors.NewHTTPError(res.StatusCode())}
		if res.JSONDefault != nil {
			errs = append(errs, getOpenapiErrors(res.JSONDefault.Errors)...)
		}
		return nil, errors.Join(errs...)
	}

	if len(res.JSON200.Jobs) == 0 {
		return nil, apierrors.ErrNotFound
	}

	out := res.JSON200.Jobs[0]
	return &out, nil
}

// ListJobInfo implements ClientInterface
func (c *SlurmClient) ListJobInfo(ctx context.Context) (*api.V0045JobInfoObjectList, error) {
	// Explicit ALL avoids the server's implicit per-node/core DETAIL payload.
	params := &api.SlurmV0045GetJobsParams{Flags: ptr.To(api.SlurmV0045GetJobsParamsFlagsALL)}
	res, err := c.SlurmV0045GetJobsWithResponse(ctx, params)
	if err != nil {
		return nil, err
	}

	if res.StatusCode() != http.StatusOK {
		errs := []error{errors.New(http.StatusText(res.StatusCode()))}
		if res.JSONDefault != nil {
			errs = append(errs, getOpenapiErrors(res.JSONDefault.Errors)...)
		}
		return nil, errors.Join(errs...)
	}

	return &api.V0045JobInfoObjectList{Items: res.JSON200.Jobs}, nil
}

// RequeueJobInfo requests batch requeue and checks both request and per-job errors.
func (c *SlurmClient) RequeueJobInfo(ctx context.Context, req api.V0045OpenapiJobsRequeueQuery) error {
	res, err := c.SlurmV0045PostJobsRequeueWithResponse(ctx, req)
	if err != nil {
		return err
	}
	if res == nil || res.HTTPResponse == nil {
		return errors.New("missing requeue response")
	}
	var errs []error
	body := res.JSON200
	if res.StatusCode() != http.StatusOK {
		errs = append(errs, apierrors.NewHTTPError(res.StatusCode()))
		body = res.JSONDefault
	}
	if body == nil {
		return errors.Join(append(errs, errors.New("missing JSON requeue response"))...)
	}
	errs = append(errs, getOpenapiErrors(body.Errors)...)
	if body.Status == nil && len(errs) == 0 {
		return errors.New("missing requeue status")
	}
	for _, batch := range body.Status {
		for _, status := range batch {
			if status.ErrorCode == nil || *status.ErrorCode == 0 {
				continue
			}
			message := fmt.Sprintf("requeue failed for job %d", ptr.Deref(status.JobId, 0))
			if status.Error != nil && *status.Error != "" {
				message = *status.Error
			}
			errs = append(errs, &apierrors.SlurmError{Number: *status.ErrorCode, Source: "jobs/requeue", Message: message, Description: ptr.Deref(status.Why, "")})
		}
	}
	return errors.Join(errs...)
}
