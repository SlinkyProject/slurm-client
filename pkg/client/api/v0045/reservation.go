// SPDX-FileCopyrightText: Copyright (C) SchedMD LLC.
// SPDX-License-Identifier: Apache-2.0

package v0045

import (
	"context"
	"errors"
	"net/http"

	"k8s.io/utils/ptr"

	api "github.com/SlinkyProject/slurm-client/api/v0045"
	apierrors "github.com/SlinkyProject/slurm-client/pkg/errors"
)

type ReservationInterface interface {
	CreateReservationInfo(ctx context.Context, req any) (string, error)
	UpdateReservationInfo(ctx context.Context, name string, req any) error
	DeleteReservationInfo(ctx context.Context, name string) error
	GetReservationInfo(ctx context.Context, name string) (*api.V0045ReservationInfo, error)
	ListReservationInfo(ctx context.Context) (*api.V0045ReservationInfoObjectList, error)
}

var _ ReservationInterface = &SlurmClient{}

// CreateReservationInfo implements ClientInterface
func (c *SlurmClient) CreateReservationInfo(ctx context.Context, req any) (string, error) {
	r, ok := req.(api.V0045ReservationDescMsg)
	if !ok {
		return "", errors.New("expected req to be V0045ReservationDescMsg")
	}

	// Slurm rejects a nil name with HTTP 422. For an empty name it creates the
	// reservation under a generated name but still returns "" in the response,
	// so the caller would have no way to find it.
	name := ptr.Deref(r.Name, "")
	if name == "" {
		return "", errors.New("reservation name is required")
	}

	body := api.SlurmV0045PostReservationJSONRequestBody(r)
	res, err := c.SlurmV0045PostReservationWithResponse(ctx, body)
	if err != nil {
		return "", err
	}

	if res.StatusCode() != http.StatusOK {
		errs := []error{errors.New(http.StatusText(res.StatusCode()))}
		if res.JSONDefault != nil {
			errs = append(errs, getOpenapiErrors(res.JSONDefault.Errors)...)
		}
		return "", errors.Join(errs...)
	}

	return name, nil
}

// DeleteReservationInfo implements ClientInterface
func (c *SlurmClient) DeleteReservationInfo(ctx context.Context, name string) error {
	res, err := c.SlurmV0045DeleteReservationWithResponse(ctx, name)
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

// UpdateReservationInfo implements ClientInterface
func (c *SlurmClient) UpdateReservationInfo(ctx context.Context, name string, req any) error {
	r, ok := req.(api.V0045ReservationDescMsg)
	if !ok {
		return errors.New("expected req to be V0045ReservationDescMsg")
	}

	// endpoint does not use ID parameter, but make it uniform with the rest that do
	r.Name = &name

	body := api.SlurmV0045PostReservationJSONRequestBody(r)
	res, err := c.SlurmV0045PostReservationWithResponse(ctx, body)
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

// GetReservationInfo implements ClientInterface
func (c *SlurmClient) GetReservationInfo(ctx context.Context, name string) (*api.V0045ReservationInfo, error) {
	params := &api.SlurmV0045GetReservationParams{}
	res, err := c.SlurmV0045GetReservationWithResponse(ctx, name, params)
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

	if len(res.JSON200.Reservations) == 0 {
		return nil, apierrors.ErrNotFound
	}

	out := res.JSON200.Reservations[0]
	return &out, nil
}

// ListReservationInfo implements ClientInterface
func (c *SlurmClient) ListReservationInfo(ctx context.Context) (*api.V0045ReservationInfoObjectList, error) {
	params := &api.SlurmV0045GetReservationsParams{}
	res, err := c.SlurmV0045GetReservationsWithResponse(ctx, params)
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

	return &api.V0045ReservationInfoObjectList{Items: res.JSON200.Reservations}, nil
}
