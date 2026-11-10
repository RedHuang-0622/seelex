package sessiondapp

import (
	"context"
	"errors"
	"strings"
	"sync"

	contracthub "github.com/RedHuang-0622/seelex/contract/hub"
)

// HubSessionResetter turns teammate/session cleanup into a hub-owned
// cross-session operation. The host connection is bound after register; calls
// made before that point fail explicitly rather than touching sibling stores.
type HubSessionResetter struct {
	mainSessionID string

	mu   sync.RWMutex
	host *SessiondHost
}

func NewHubSessionResetter(mainSessionID string) *HubSessionResetter {
	return &HubSessionResetter{mainSessionID: strings.TrimSpace(mainSessionID)}
}

func (resetter *HubSessionResetter) Bind(host *SessiondHost) {
	if resetter == nil {
		return
	}
	resetter.mu.Lock()
	resetter.host = host
	resetter.mu.Unlock()
}

func (resetter *HubSessionResetter) ResetSession(ctx context.Context, roleSessionID string) error {
	if resetter == nil {
		return errors.New("teamwork: hub session resetter is not assembled")
	}
	target := strings.TrimSpace(roleSessionID)
	if target == "" {
		return nil
	}
	resetter.mu.RLock()
	host := resetter.host
	resetter.mu.RUnlock()
	if host == nil {
		return errors.New("teamwork: hub session resetter is not connected")
	}
	_, err := host.ReclaimSubsession(ctx, resetter.mainSessionID, target, "team_close")
	return err
}

// ReclaimSubsession is the sessiond side of host.subsession.reclaim.
func (h *SessiondHost) ReclaimSubsession(
	ctx context.Context,
	mainSessionID, targetSessionID, reason string,
) (contracthub.HostSubsessionReclaimResult, error) {
	if h == nil || h.client == nil {
		return contracthub.HostSubsessionReclaimResult{}, errors.New("sessiond host is not connected")
	}
	if err := ctx.Err(); err != nil {
		return contracthub.HostSubsessionReclaimResult{}, err
	}
	params := contracthub.HostSubsessionReclaimParams{
		MainSessionID: strings.TrimSpace(mainSessionID),
		SessionID:     strings.TrimSpace(targetSessionID),
		Reason:        strings.TrimSpace(reason),
	}
	if err := params.Validate(); err != nil {
		return contracthub.HostSubsessionReclaimResult{}, err
	}
	var result contracthub.HostSubsessionReclaimResult
	if err := h.client.Call(contracthub.MethodHostSubsessionReclaim, params, &result); err != nil {
		if isProtocolCode(err, contracthub.ErrCodeEpochStale) || isProtocolCode(err, contracthub.ErrCodeLeaseHeld) {
			h.markStale()
		}
		return contracthub.HostSubsessionReclaimResult{}, err
	}
	return result, nil
}
